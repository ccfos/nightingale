package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"testing"

	dskittypes "github.com/ccfos/nightingale/v6/dskit/types"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/aop"
	"github.com/gin-gonic/gin"
	"github.com/rakyll/statik/fs"
	"github.com/stretchr/testify/require"
)

func TestReportPageAndScriptUsePublicEmbeddedRoutes(t *testing.T) {
	rt, _ := sessionRouter(t)
	assets, err := fs.New()
	require.NoError(t, err)
	r := gin.New()
	r.Use(rt.ReportAuthMiddleware())
	rt.configNoRoute(r, &assets)
	get := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		require.Equal(t, http.StatusOK, w.Code)
		return w
	}
	page := get("/dashboards/share/1")
	require.Contains(t, page.Header().Get("Content-Type"), "text/html")
	script := regexp.MustCompile(`<script[^>]+src="(/[^"]+\.js)"`).FindStringSubmatch(page.Body.String())
	require.Len(t, script, 2)
	require.Contains(t, get(script[1]).Header().Get("Content-Type"), "javascript")
}

func TestReportAccessCannotUseManagementOrAgentRoutes(t *testing.T) {
	rt, _ := sessionRouter(t)
	user := &models.User{Username: "managed_renderer", Roles: models.AdminRole, Password: "!", CreateBy: models.ReportServiceOwner}
	require.NoError(t, rt.Ctx.DB.Create(user).Error)
	token, _, err := rt.IssueManagedAccessToken(t.Context(), user)
	require.NoError(t, err)

	router := gin.New()
	router.Use(aop.Recovery(), rt.ReportAuthMiddleware())
	router.GET("/api/n9e/board/:bid", rt.auth(), func(c *gin.Context) {
		require.True(t, IsReportRequest(c))
		require.True(t, dskittypes.ReadOnlyEnforced(c.Request.Context()))
		require.Equal(t, user.Id, c.GetInt64("userid"))
		require.Empty(t, c.GetHeader("Authorization"))
		c.Status(http.StatusNoContent)
	})
	for _, path := range []string{"/api/n9e/self/token", "/api/n9e-plus/config", "/api/n9e-plus/event-enrich-data-preview", "/mcp"} {
		router.POST(path, func(c *gin.Context) { t.Error("report token reached a protected route") })
	}
	request := func(method, path, bearer string) int {
		w := httptest.NewRecorder()
		r := httptest.NewRequest(method, path, nil)
		r.Header.Set("Authorization", "Bearer "+bearer)
		router.ServeHTTP(w, r)
		return w.Code
	}
	require.Equal(t, http.StatusNoContent, request(http.MethodGet, "/api/n9e/board/20", token))
	for _, path := range []string{"/api/n9e/self/token", "/api/n9e-plus/config", "/api/n9e-plus/event-enrich-data-preview", "/mcp"} {
		require.Equal(t, http.StatusForbidden, request(http.MethodPost, path, token))
	}
	old, err := rt.createTokens(rt.HTTP.JWTAuth.SigningKey, "1-managed_renderer")
	require.NoError(t, err)
	require.NoError(t, rt.createAuth(t.Context(), "1-managed_renderer", old))
	require.Equal(t, http.StatusUnauthorized, request(http.MethodGet, "/api/n9e/board/20", old.AccessToken))
}

func TestRetirementRevokesAnExistingSessionEvenWhenDisabledFlagIsClear(t *testing.T) {
	rt, _ := sessionRouter(t)
	user := &models.User{Username: "legacy_report", Roles: models.AdminRole}
	require.NoError(t, rt.Ctx.DB.Create(user).Error)
	identity := fmt.Sprintf("%d-%s", user.Id, user.Username)
	session, err := rt.createTokens(rt.HTTP.JWTAuth.SigningKey, identity)
	require.NoError(t, err)
	require.NoError(t, rt.createAuth(t.Context(), identity, session))

	r := gin.New()
	r.Use(aop.Recovery())
	r.GET("/api/n9e/board/1", rt.auth(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	r.POST("/api/n9e/auth/refresh", rt.refreshPost)
	access := func() int {
		w := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, "/api/n9e/board/1", nil)
		req.Header.Set("Authorization", "Bearer "+session.AccessToken)
		r.ServeHTTP(w, req)
		return w.Code
	}
	require.Equal(t, http.StatusNoContent, access())
	require.NoError(t, rt.Ctx.DB.Model(user).UpdateColumn("belong", models.RetiredReportOwner).Error)
	require.Error(t, user.UpdateDisabled(rt.Ctx, models.UserEnabled, "operator"))
	require.Equal(t, http.StatusUnauthorized, access())

	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodPost, "/api/n9e/auth/refresh",
		strings.NewReader(fmt.Sprintf(`{"refresh_token":%q}`, session.RefreshToken))))
	require.Equal(t, http.StatusUnauthorized, w.Code)
	_, err = rt.fetchAuth(t.Context(), session.AccessUuid)
	require.Error(t, err)
}
