package siteaccess

import (
	"context"
	"errors"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

type nativeKey struct{}

type NativeIdentity struct {
	actor    Actor
	UserID   int64
	Username string
	Groups   []int64
}

func ManagedIdentity(ctx context.Context) (NativeIdentity, bool) {
	identity, ok := ctx.Value(nativeKey{}).(NativeIdentity)
	return identity, ok
}

func (s *Service) BindNative(handler http.Handler) {
	s.native.Store(&handler)
}

var appPage = regexp.MustCompile(`^/(alert-cur-events(/[1-9][0-9]*)?|alert-rules(/(add|edit)/[1-9][0-9]*)?|targets(/list)?)$`)
var appAsset = regexp.MustCompile(`^/(assets|image|font|js|locales)/[A-Za-z0-9_@./-]+\.(js|mjs|css|woff2|ttf|svg|png|jpe?g|gif|webp|ico|json)$`)
var rulesByGroup = regexp.MustCompile(`^/api/n9e/busi-group/[1-9][0-9]*/alert-rules$`)
var ruleEditorMetadata = regexp.MustCompile(`^/api/n9e/proxy/[1-9][0-9]*/api/v1/(metadata|label/__name__/values)$`)
var eventByID = regexp.MustCompile(`^/api/n9e/alert-cur-event/[1-9][0-9]*$`)
var ruleByID = regexp.MustCompile(`^/api/n9e/alert-rule/[1-9][0-9]*(/pure)?$`)
var ruleEdit = regexp.MustCompile(`^/api/n9e/busi-group/[1-9][0-9]*/alert-rule/[1-9][0-9]*$`)
var groupPerm = regexp.MustCompile(`^/api/n9e/busi-group/[1-9][0-9]*/perm/(ro|rw)$`)

func pageRoute(route string) bool {
	switch route {
	case "/", "/landing", "/403", "/out-of-service":
		return true
	default:
		return appPage.MatchString(route)
	}
}

func nativeAPIRoute(method, route string) bool {
	switch method {
	case http.MethodGet:
		switch route {
		case "/api/n9e/site-info", "/api/n9e/install-date", "/api/n9e/self/profile",
			"/api/n9e/self/perms", "/api/n9e/versions", "/api/n9e/datasource/brief",
			"/api/n9e/busi-groups", "/api/n9e/targets", "/api/n9e/targets/stats",
			"/api/n9e/alert-cur-events/list", "/api/n9e/busi-groups/alert-rules",
			"/api/n9e/alert-rules/callbacks", "/api/n9e/timezones", "/api/n9e/notify-channels", "/api/n9e/user-groups", "/api/n9e/notify-rules":
			return true
		}
		return ruleEditorMetadata.MatchString(route) || eventByID.MatchString(route) || rulesByGroup.MatchString(route) || ruleByID.MatchString(route) || groupPerm.MatchString(route)
	case http.MethodPost:
		return rulesByGroup.MatchString(route) || route == "/api/n9e/datasource/query"
	case http.MethodPut:
		return ruleEdit.MatchString(route) || route == "/api/n9e/busi-group/alert-rule/validate" || route == "/api/n9e/targets/note"
	case http.MethodDelete:
		return rulesByGroup.MatchString(route)
	default:
		return false
	}
}

func NativeOperation(operation string) bool {
	switch operation {
	case "/targets", "/targets/put", "/alert-cur-events", "/alert-rules",
		"/alert-rules/add", "/alert-rules/put", "/alert-rules/del":
		return true
	default:
		return false
	}
}

func (s *Service) nativeApp(assets http.FileSystem) gin.HandlerFunc {
	return func(c *gin.Context) {
		req := c.Request
		route, method := req.URL.Path, req.Method
		page := method == http.MethodGet && pageRoute(route)
		asset := method == http.MethodGet && appAsset.MatchString(route)
		if req.URL.RawPath != "" || path.Clean(route) != route || strings.Contains(route, "\\") ||
			(!page && !asset && !nativeAPIRoute(method, route)) {
			c.Status(http.StatusNotFound)
			return
		}
		if method != http.MethodGet && c.GetHeader("Origin") != s.cfg.RemoteOrigin {
			c.Status(http.StatusForbidden)
			return
		}
		auth, err := s.requestAccess(c, "web")
		if err != nil {
			report(c, err)
			return
		}
		if page {
			serveNativeIndex(c, assets)
			return
		}
		if asset {
			serveUIFile(c, assets, strings.TrimPrefix(route, "/"), http.StatusNotFound)
			return
		}
		handler := s.native.Load()
		if handler == nil {
			c.Status(http.StatusServiceUnavailable)
			return
		}
		identity := NativeIdentity{actor: auth.actor, UserID: auth.user.Id, Username: auth.user.Username, Groups: auth.grant.GroupIDs}
		ctx := context.WithValue(req.Context(), nativeKey{}, identity)
		(*handler).ServeHTTP(c.Writer, req.WithContext(ctx))
	}
}

func serveNativeIndex(c *gin.Context, assets http.FileSystem) {
	if assets == nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	file, err := assets.Open("/index.html")
	if err != nil {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	defer file.Close()
	page, err := io.ReadAll(io.LimitReader(file, 1<<20))
	if err != nil || !strings.Contains(string(page), "</head>") {
		c.Status(http.StatusServiceUnavailable)
		return
	}
	content := strings.Replace(string(page), "</head>", `<meta name="nightingale-managed-session" content="1"></head>`, 1)
	c.Header("Cache-Control", "no-store")
	c.Header("Referrer-Policy", "no-referrer")
	c.Data(http.StatusOK, "text/html; charset=utf-8", []byte(content))
}

func (s *Service) nativeEntry(c *gin.Context) {
	_, err := s.requestAccess(c, "web")
	if errors.Is(err, errLogin) {
		c.Redirect(http.StatusSeeOther, prefix+"/login")
		return
	}
	if err != nil {
		report(c, err)
		return
	}
	c.Redirect(http.StatusSeeOther, "/landing")
}

// UpdateNativeNotes keeps the site audit and group revalidation for the existing
// Nightingale target-note form.
func (s *Service) UpdateNativeNotes(ctx context.Context, idents []string, note string) error {
	identity, ok := ManagedIdentity(ctx)
	if !ok {
		return errForbidden
	}
	if len(note) > 1024 {
		return errInput
	}
	return s.db.WithContext(ctx).Transaction(func(tx *gorm.DB) error {
		auth, err := s.authorize(ctx, tx, identity.actor, time.Now(), true)
		if err != nil {
			return err
		}
		groups, err := auth.groups(ctx, tx, opNote, true)
		if err != nil {
			return err
		}
		for _, ident := range idents {
			var row targetRow
			err := targets(tx, groups).Clauses(clause.Locking{Strength: "UPDATE"}).
				Select("id, ident, note, update_at").Where("ident = ?", ident).Take(&row).Error
			if err != nil {
				return err
			}
			input := noteRequest{Note: &note, Version: row.summary("web").Version}
			if _, err := applyTargetNote(tx, identity.actor, row.ID, input, groups); err != nil {
				return err
			}
		}
		return nil
	})
}
