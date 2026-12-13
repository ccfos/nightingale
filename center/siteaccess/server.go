package siteaccess

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	nctx "github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/gin-gonic/gin"
	"github.com/toolkits/pkg/logger"
	"gorm.io/gorm"
)

const (
	actorHeader     = "X-V17-Actor"
	timeHeader      = "X-V17-Time"
	nonceHeader     = "X-V17-Nonce"
	signatureHeader = "X-V17-Signature"
	loginCookie     = "__Host-v17_night_flow"
	sessionCookie   = "__Host-v17_night"
	sessionWindow   = 8 * time.Hour
)

type Actor struct {
	Issuer    string `json:"issuer"`
	Subject   string `json:"subject"`
	SiteID    string `json:"siteId"`
	TenantID  string `json:"tenantId"`
	PersonID  string `json:"personId"`
	GrantID   string `json:"grantId"`
	Version   uint64 `json:"version"`
	Channel   string `json:"channel"`
	RequestID string `json:"requestId,omitempty"`
}

type access struct {
	tenantName string
	actor      Actor
	grant      Grant
	user       *models.User
}

func (s *Service) Register(r *gin.Engine, assets http.FileSystem) {
	web := r.Group(prefix)
	web.GET("/health", s.health)
	web.GET("/", s.nativeEntry)
	web.GET("/login", s.login)
	web.GET("/callback", s.callback)
	// Retain the authenticated projection for existing site clients. The browser
	// gateway uses the native routes, and does not expose this projection.
	web.GET("/api/alerts", s.readAlerts("web"))
	web.GET("/api/alerts/:id", s.readAlerts("web"))
	web.GET("/api/targets", s.readTargets("web"))
	web.GET("/api/targets/:id", s.readTargets("web"))
	web.PUT("/api/targets/:id/note", s.updateNote)
	r.POST("/api/n9e/auth/logout", s.logout)
	r.NoRoute(s.nativeApp(assets))
	// The Web gateway deliberately does not forward the machine routes.
	if len(s.keys["mobile"]) > 0 {
		web.GET("/machine/mobile/alerts", s.readAlerts("mobile"))
		web.GET("/machine/mobile/alerts/:id", s.readAlerts("mobile"))
		web.GET("/machine/mobile/targets", s.readTargets("mobile"))
		web.GET("/machine/mobile/targets/:id", s.readTargets("mobile"))
	}
	if len(s.keys["notify"]) > 0 {
		web.POST("/machine/notify/eligibility", s.eligibility)
	}
}

func (s *Service) verifyActor(r *http.Request, channel string, now time.Time) (Actor, error) {
	var actor Actor
	if r.TLS == nil || len(r.TLS.VerifiedChains) == 0 {
		return actor, errForbidden
	}
	encoded := singleHeader(r.Header, actorHeader)
	timestamp := singleHeader(r.Header, timeHeader)
	nonce := singleHeader(r.Header, nonceHeader)
	signature := singleHeader(r.Header, signatureHeader)
	unix, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil || unix < now.Unix()-30 || unix > now.Unix()+30 || len(encoded) > 4096 {
		return actor, errForbidden
	}
	key := s.keys[channel]
	wireNonce, err := base64.RawURLEncoding.DecodeString(nonce)
	if err != nil || len(wireNonce) < 16 || len(wireNonce) > 64 || len(key) == 0 {
		return actor, errForbidden
	}
	var body []byte
	if r.Body != nil {
		limit := 32 << 10
		if channel == "web" {
			limit = 1 << 20
		}
		body, err = io.ReadAll(io.LimitReader(r.Body, int64(limit)+1))
		_ = r.Body.Close()
		if err != nil || len(body) > limit {
			return actor, errForbidden
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
	}
	provided, err := base64.RawURLEncoding.DecodeString(signature)
	if err != nil {
		return actor, errForbidden
	}
	message := strings.Join([]string{r.Method, r.URL.EscapedPath(), r.URL.RawQuery, digest(string(body)), encoded, timestamp, nonce}, "\n")
	signer := hmac.New(sha256.New, key)
	_, _ = signer.Write([]byte(message))
	if !hmac.Equal(provided, signer.Sum(nil)) {
		return actor, errForbidden
	}
	decoded, err := base64.RawURLEncoding.DecodeString(encoded)
	if err != nil || json.Unmarshal(decoded, &actor) != nil || actor.SiteID != s.cfg.SiteID ||
		actor.TenantID != s.cfg.TenantID || actor.Issuer != s.cfg.Issuer || actor.Subject == "" ||
		actor.PersonID == "" || actor.GrantID == "" || actor.Version == 0 || actor.Channel != channel ||
		len(actor.RequestID) > 96 {
		return Actor{}, errForbidden
	}
	fresh, err := s.cache.SetNX(r.Context(), "v17-replay:"+s.cfg.SiteID+":"+channel+":"+nonce, 1, 65*time.Second).Result()
	if err != nil || !fresh {
		return Actor{}, errForbidden
	}
	return actor, nil
}

func singleHeader(headers http.Header, name string) string {
	values := headers.Values(name)
	if len(values) != 1 {
		return ""
	}
	return values[0]
}

func (s *Service) authorize(ctx context.Context, db *gorm.DB, actor Actor, now time.Time, lock bool) (access, error) {
	snapshot, err := s.projection(db.WithContext(ctx), now, lock)
	if err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return access{}, errForbidden
		}
		return access{}, err
	}

	var person *Person
	for i := range snapshot.People {
		item := &snapshot.People[i]
		if item.ID == actor.PersonID && item.Issuer == actor.Issuer && item.Subject == actor.Subject && item.Active &&
			(actor.Channel != "web" || item.Kind == "engineer") {
			person = item
			break
		}
	}
	if person == nil {
		return access{}, errForbidden
	}
	var grant *Grant
	for i := range snapshot.Grants {
		item := &snapshot.Grants[i]
		if item.ID == actor.GrantID && item.PersonID == actor.PersonID && item.Channel == actor.Channel && item.Version == actor.Version &&
			item.Active && !now.Before(item.StartsAt) && now.Before(item.EndsAt) && len(item.GroupIDs) > 0 {
			grant = item
			break
		}
	}
	if grant == nil {
		return access{}, errForbidden
	}
	var link models.SiteAccessUser
	if err := db.WithContext(ctx).First(&link, "person_id = ?", person.ID).Error; err != nil {
		if errors.Is(err, gorm.ErrRecordNotFound) {
			return access{}, errForbidden
		}
		return access{}, err
	}
	if link.Issuer != person.Issuer || link.Subject != person.Subject {
		return access{}, errForbidden
	}
	user, err := models.UserGetById(nctx.NewContext(ctx, db, true), link.LocalID)
	if err != nil {
		return access{}, err
	}
	if user == nil || user.IsDisabled() || user.IsAdmin() || (!link.Generated && protectedLocal(user, s.cfg.LANEmergencyUsers)) ||
		(person.Kind == "engineer" && !link.Generated) {
		return access{}, errForbidden
	}
	return access{actor: actor, grant: *grant, user: user, tenantName: snapshot.TenantName}, nil
}

func (s *Service) login(c *gin.Context) {
	actor, err := s.verifyActor(c.Request, "web", time.Now())
	if err != nil {
		c.Status(http.StatusForbidden)
		return
	}
	if _, err := s.authorize(c.Request.Context(), s.db, actor, time.Now(), false); err != nil {
		report(c, err)
		return
	}
	browser, _ := c.Cookie(loginCookie)
	if len(browser) != 43 {
		browser = randomToken()
	}
	// The browser cookie binds the provider transaction; a separate signature
	// binds this transaction to the same gateway actor and current grant.
	destination, err := s.oidc.AuthorizeSilentBrowser(c.Request.Context(), s.cache, prefix+"/", browser+":"+actorBinding(actor))
	if err != nil {
		report(c, err)
		return
	}
	setCookie(c, loginCookie, browser, 300)
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusFound, destination)
}

func (s *Service) callback(c *gin.Context) {
	actor, err := s.verifyActor(c.Request, "web", time.Now())
	if err != nil {
		logger.Warningf("site login callback rejected: unverified gateway request")
		c.Status(http.StatusForbidden)
		return
	}
	if _, err := s.authorize(c.Request.Context(), s.db, actor, time.Now(), false); err != nil {
		report(c, err)
		return
	}
	browser, _ := c.Cookie(loginCookie)
	if len(browser) != 43 {
		logger.Warningf("site login callback rejected: missing browser transaction")
		c.Status(http.StatusForbidden)
		return
	}
	query, err := url.ParseQuery(c.Request.URL.RawQuery)
	if err != nil || len(query["state"]) != 1 || len(query["code"])+len(query["error"]) != 1 {
		c.Status(http.StatusForbidden)
		return
	}
	binding := browser + ":" + actorBinding(actor)
	if len(query["error"]) == 1 {
		if s.oidc.DiscardBrowser(c.Request.Context(), s.cache, query.Get("state"), binding) != nil {
			c.Status(http.StatusForbidden)
			return
		}
		setCookie(c, loginCookie, "", -1)
		switch query.Get("error") {
		case "login_required", "interaction_required", "consent_required", "account_selection_required":
			c.String(http.StatusUnauthorized, "当前统一身份会话需要重新认证。请回中控重新登录。如果中控仍显示已登录，请先退出，再点击「统一身份登录」。")
		default:
			c.String(http.StatusUnauthorized, "无法完成统一身份验证，请从中控重新进入。")
		}
		return
	}
	identity, err := s.oidc.CallbackBrowser(c.Request.Context(), s.cache,
		query.Get("code"), query.Get("state"), binding)
	if err != nil {
		// CallbackBrowser produces sanitized protocol errors, never codes or tokens.
		logger.Warningf("site OIDC callback rejected: %v", err)
		c.Status(http.StatusForbidden)
		return
	}
	if identity.Issuer != actor.Issuer || identity.Subject != actor.Subject {
		logger.Warningf("site OIDC callback rejected: gateway and site subjects differ")
		c.Status(http.StatusForbidden)
		return
	}
	auth, err := s.authorize(c.Request.Context(), s.db, actor, time.Now(), false)
	if err != nil {
		report(c, err)
		return
	}
	token := randomToken()
	expires := time.Until(auth.grant.EndsAt)
	if expires <= 0 {
		c.Status(http.StatusForbidden)
		return
	}
	if expires > sessionWindow {
		expires = sessionWindow
	}
	if err := s.cache.Set(c.Request.Context(), sessionKey(s.cfg.SiteID, token), actorBinding(actor), expires).Err(); err != nil {
		report(c, err)
		return
	}
	setCookie(c, loginCookie, "", -1)
	setCookie(c, sessionCookie, token, int(expires.Seconds()))
	c.Header("Cache-Control", "no-store")
	c.Redirect(http.StatusSeeOther, "/landing")
}

func setCookie(c *gin.Context, name, value string, age int) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: name, Value: value, Path: "/", MaxAge: age,
		Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode,
	})
}

func actorBinding(actor Actor) string {
	actor.RequestID = ""
	value, _ := json.Marshal(actor)
	return digest(string(value))
}

func sessionKey(site, token string) string { return "v17-session:" + site + ":" + digest(token) }

func (s *Service) requestAccess(c *gin.Context, channel string) (access, error) {
	actor, err := s.verifyActor(c.Request, channel, time.Now())
	if err != nil {
		return access{}, err
	}
	if channel == "web" {
		if err := s.checkSession(c, actor); err != nil {
			return access{}, err
		}
	}
	return s.authorize(c.Request.Context(), s.db, actor, time.Now(), false)
}

var errLogin = errors.New("site login required")

func (s *Service) checkSession(c *gin.Context, actor Actor) error {
	token, _ := c.Cookie(sessionCookie)
	if len(token) != 43 {
		return errLogin
	}
	if found, err := s.cache.Get(c.Request.Context(), sessionKey(s.cfg.SiteID, token)).Result(); err != nil ||
		found != actorBinding(actor) {
		return errLogin
	}
	return nil
}

func (s *Service) logout(c *gin.Context) {
	if c.GetHeader("Origin") != s.cfg.RemoteOrigin {
		c.Status(http.StatusForbidden)
		return
	}
	if _, err := s.verifyActor(c.Request, "web", time.Now()); err != nil {
		report(c, err)
		return
	}
	if token, _ := c.Cookie(sessionCookie); len(token) == 43 {
		if err := s.cache.Del(c.Request.Context(), sessionKey(s.cfg.SiteID, token)).Err(); err != nil {
			report(c, err)
			return
		}
	}
	setCookie(c, sessionCookie, "", -1)
	c.JSON(http.StatusOK, gin.H{"dat": prefix + "/session-ended", "err": ""})
}

func report(c *gin.Context, err error) {
	status := http.StatusServiceUnavailable
	switch {
	case errors.Is(err, errForbidden):
		status = http.StatusForbidden
	case errors.Is(err, errLogin):
		status = http.StatusUnauthorized
	case errors.Is(err, gorm.ErrRecordNotFound):
		status = http.StatusNotFound
	case errors.Is(err, errConflict):
		status = http.StatusConflict
	case errors.Is(err, errInput):
		status = http.StatusBadRequest
	}
	c.Header("Cache-Control", "no-store")
	c.JSON(status, gin.H{"error": http.StatusText(status)})
}

func (s *Service) health(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	if c.Request.TLS == nil || len(c.Request.TLS.VerifiedChains) == 0 {
		c.Status(http.StatusForbidden)
		return
	}
	if _, err := s.projection(s.db.WithContext(c.Request.Context()), time.Now(), false); err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	c.Status(http.StatusNoContent)
}
