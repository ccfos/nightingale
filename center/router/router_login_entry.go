package router

import (
	"crypto/rand"
	"encoding/base64"
	"errors"
	"html/template"
	"net"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/logx"
	"github.com/gin-gonic/gin"
)

const (
	lanAdminCookie    = "__Host-n9e_lan_admin"
	lanOIDCLaunchKey  = "n9e_lan_oidc_launch:"
	lanAdminReturnKey = "n9e_lan_admin_return:"
	lanAdminReturnTTL = 5 * time.Minute
)

var brandedLANLoginPage = template.Must(template.New("branded-lan-login").Parse(`<!doctype html>
<html lang="{{.Language}}">
<meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>致腾慧运维</title>
<style>
body{margin:0;min-height:100vh;display:grid;place-items:center;background:linear-gradient(135deg,#153347,#152737,#1d2849);color:#edf5ff;font:16px/1.5 system-ui,sans-serif}
main{max-width:36rem;padding:32px;text-align:center}h1{font-size:1.6rem;margin:0 0 12px}p{margin:0 0 24px}a{display:inline-block;margin:4px;padding:9px 16px;border:1px solid #a793df;border-radius:8px;color:#f0e9ff}a:first-of-type{background:#6452a4}a:focus-visible{outline:2px solid white;outline-offset:3px}
</style>
<main>
<h1>{{.Heading}}</h1>
<p>{{.Description}}</p>
<a id="login-destination" href="{{.Destination}}">{{.Continue}}</a>
<a href="{{.LocalLogin}}">{{.Admin}}</a>
</main>
</html>`))

type brandedLANLoginCopy struct {
	Language    string
	Heading     string
	Description string
	Continue    string
	Admin       string
	Destination string
	LocalLogin  string
}

type managedOIDCLogin struct {
	callbackOrigin string
	lanAdminOrigin string
}

func httpLoginOrigin(u *url.URL) string {
	if u == nil || u.Hostname() == "" || u.User != nil || (u.Scheme != "https" && u.Scheme != "http") {
		return ""
	}
	host := strings.ToLower(u.Host)
	if u.Scheme == "https" && u.Port() == "443" || u.Scheme == "http" && u.Port() == "80" {
		host = strings.TrimSuffix(host, ":"+u.Port())
	}
	return u.Scheme + "://" + host
}

func (rt *Router) managedOIDCLogin() (managedOIDCLogin, bool) {
	if !rt.Center.SiteAccess.Enable || !rt.Center.SiteAccess.LANBrandedLogin || rt.SiteAccess == nil ||
		rt.Sso == nil || rt.Sso.OIDC == nil {
		return managedOIDCLogin{}, false
	}
	oidc := rt.Sso.OIDC
	oidc.RLock()
	enabled, callbackAddr := oidc.Enable, oidc.CallbackAddr
	oidc.RUnlock()
	callback, err := url.Parse(callbackAddr)
	if err != nil || !enabled {
		return managedOIDCLogin{}, false
	}
	login := managedOIDCLogin{callbackOrigin: httpLoginOrigin(callback)}
	if login.callbackOrigin == "" {
		return login, false
	}
	lan, err := url.Parse(rt.Center.SiteAccess.LANAdminOrigin)
	if err == nil && lan.Path == "" && lan.RawQuery == "" && !lan.ForceQuery && lan.Fragment == "" {
		if lan.Scheme == "https" || (lan.Scheme == "http" && net.ParseIP(lan.Hostname()).IsPrivate()) {
			login.lanAdminOrigin = httpLoginOrigin(lan)
		}
	}
	return login, true
}

func loginRequestOrigin(r *http.Request) string {
	// Use the direct Host and the connection scheme asserted by the local proxy.
	origin, _ := url.Parse(sshTerminalRequestOrigin(r))
	return httpLoginOrigin(origin)
}

func loginEntryPath(key, value, redirect string) string {
	params := url.Values{key: {value}}
	if redirect != "/" {
		params.Set("redirect", redirect)
	}
	return "/login?" + params.Encode()
}

func recoveryToken() string {
	var raw [32]byte
	_, _ = rand.Read(raw[:])
	return base64.RawURLEncoding.EncodeToString(raw[:])
}

func loginEntryHeaders(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
}

func (rt *Router) serveBrandedLANLogin(c *gin.Context) bool {
	if c.Request.Method != http.MethodGet || strings.TrimSuffix(c.Request.URL.Path, "/") != "/login" {
		return false
	}
	login, enabled := rt.managedOIDCLogin()
	if !enabled {
		return false
	}
	if c.Request.URL.Query().Has("admin") {
		return rt.returnToLANAdmin(c, login)
	}

	redirect := localLoginRedirect(c.Query("redirect"))
	switch {
	case c.Request.URL.Query().Has("launch"):
		if loginRequestOrigin(c.Request) != login.callbackOrigin {
			return false
		}
		loginEntryHeaders(c)
		ticket := c.Query("launch")
		if rt.Redis != nil && len(ticket) == 43 && login.lanAdminOrigin != "" && strings.HasPrefix(login.callbackOrigin, "https://") {
			if saved, err := rt.Redis.GetDel(c.Request.Context(), lanOIDCLaunchKey+ticket).Result(); err == nil {
				redirect = localLoginRedirect(saved)
				if err := rt.startLANOIDC(c, redirect); err == nil {
					return true
				}
				c.Redirect(http.StatusFound, login.lanAdminOrigin+loginEntryPath("admin", "", redirect))
				return true
			}
		}
		c.Redirect(http.StatusFound, "/login")
		return true
	case strings.EqualFold(c.Query("sso"), "oidc"):
		loginEntryHeaders(c)
		destination, err := rt.managedAuthorizationURL(c, login, redirect, true)
		if err == nil {
			c.Redirect(http.StatusFound, destination)
			return true
		}
		logx.Warningf(c.Request.Context(), "managed site login unavailable: %v", err)
	case c.Query("sso") != "":
		return false
	}

	rt.renderBrandedLANLogin(c, login, redirect)
	return true
}

func (rt *Router) renderBrandedLANLogin(c *gin.Context, login managedOIDCLogin, redirect string) {
	onCallbackOrigin := loginRequestOrigin(c.Request) == login.callbackOrigin
	language := strings.ToLower(strings.TrimSpace(c.GetHeader("Accept-Language")))
	copy := brandedLANLoginCopy{
		Language: "en", Heading: "Sign in to 致腾慧运维", Continue: "Sign in with an operations account",
		Admin: "Local administrator login", Description: "Choose how to sign in.",
	}
	if !onCallbackOrigin {
		copy.Description = "Operations accounts sign in at the configured authentication site. Local administrators stay at this address."
	}
	if strings.HasPrefix(language, "zh") || language == "" {
		copy.Language, copy.Heading = "zh-CN", "登录致腾慧运维"
		copy.Continue, copy.Admin, copy.Description = "统一账号登录", "本地管理员登录", "请选择登录方式。"
		if !onCallbackOrigin {
			copy.Description = "统一账号将在配置的站点地址完成登录。本地管理员会留在当前地址。"
		}
	}
	copy.Destination = loginEntryPath("sso", "oidc", redirect)
	copy.LocalLogin = loginEntryPath("admin", "", redirect)
	loginEntryHeaders(c)
	c.Header("Content-Type", "text/html; charset=utf-8")
	c.Header("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	c.Status(http.StatusOK)
	if err := brandedLANLoginPage.Execute(c.Writer, copy); err != nil {
		logx.Warningf(c.Request.Context(), "failed to render login methods: %v", err)
	}
}

func (rt *Router) managedAuthorizationURL(c *gin.Context, login managedOIDCLogin, redirect string, interactive bool) (string, error) {
	origin := loginRequestOrigin(c.Request)
	if origin == login.callbackOrigin {
		rt.clearLANAdminReturn(c)
		return rt.browserAuthorizationURL(c, redirect, interactive)
	}
	if !strings.HasPrefix(login.callbackOrigin, "https://") {
		return "", errors.New("OIDC must start at its configured callback origin")
	}
	if origin != login.lanAdminOrigin || login.lanAdminOrigin == "" {
		return login.callbackOrigin + loginEntryPath("sso", "oidc", redirect), nil
	}
	if rt.Redis == nil {
		return "", errors.New("OIDC launch store unavailable")
	}
	ticket := recoveryToken()
	if err := rt.Redis.Set(c.Request.Context(), lanOIDCLaunchKey+ticket, redirect, time.Minute).Err(); err != nil {
		return "", err
	}
	return login.callbackOrigin + loginEntryPath("launch", ticket, "/"), nil
}

func (rt *Router) startLANOIDC(c *gin.Context, redirect string) error {
	token := recoveryToken()
	if err := rt.Redis.Set(c.Request.Context(), lanAdminReturnKey+token, redirect, lanAdminReturnTTL).Err(); err != nil {
		return err
	}
	destination, err := rt.browserAuthorizationURL(c, redirect, true)
	if err != nil {
		_ = rt.Redis.Del(c.Request.Context(), lanAdminReturnKey+token).Err()
		return err
	}
	rt.clearLANAdminReturn(c)
	c.SetSameSite(http.SameSiteLaxMode)
	c.SetCookie(lanAdminCookie, token, int(lanAdminReturnTTL/time.Second), "/", "", true, true)
	c.Redirect(http.StatusFound, destination)
	return nil
}

func (rt *Router) clearLANAdminReturn(c *gin.Context) {
	if token, err := c.Cookie(lanAdminCookie); err == nil {
		if rt.Redis != nil && len(token) == 43 {
			_ = rt.Redis.Del(c.Request.Context(), lanAdminReturnKey+token).Err()
		}
		c.SetSameSite(http.SameSiteLaxMode)
		c.SetCookie(lanAdminCookie, "", -1, "/", "", true, true)
	}
}

func (rt *Router) returnToLANAdmin(c *gin.Context, login managedOIDCLogin) bool {
	// The IdP's administrator link uses the bare query and has no referrer.
	// Local links use admin=, and direct browser address entries use Fetch-Site "none".
	fetchSite := c.GetHeader("Sec-Fetch-Site")
	if login.lanAdminOrigin == "" || login.lanAdminOrigin == login.callbackOrigin ||
		loginRequestOrigin(c.Request) != login.callbackOrigin || c.Request.URL.RawQuery != "admin" ||
		fetchSite == "none" || fetchSite == "same-origin" || rt.Redis == nil {
		return false
	}
	token, _ := c.Cookie(lanAdminCookie)
	if len(token) != 43 {
		return false
	}
	redirect, err := rt.Redis.GetDel(c.Request.Context(), lanAdminReturnKey+token).Result()
	rt.clearLANAdminReturn(c)
	if err != nil {
		return false
	}
	loginEntryHeaders(c)
	c.Redirect(http.StatusFound, login.lanAdminOrigin+loginEntryPath("admin", "", localLoginRedirect(redirect)))
	return true
}
