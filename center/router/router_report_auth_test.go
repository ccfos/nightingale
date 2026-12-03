package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	dskittypes "github.com/ccfos/nightingale/v6/dskit/types"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/aop"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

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
	for _, path := range []string{"/api/n9e/self/token", "/api/n9e-plus/config", "/mcp"} {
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
	for _, path := range []string{"/api/n9e/self/token", "/api/n9e-plus/config", "/mcp"} {
		require.Equal(t, http.StatusForbidden, request(http.MethodPost, path, token))
	}
	old, err := rt.createTokens(rt.HTTP.JWTAuth.SigningKey, "1-managed_renderer")
	require.NoError(t, err)
	require.NoError(t, rt.createAuth(t.Context(), "1-managed_renderer", old))
	require.Equal(t, http.StatusUnauthorized, request(http.MethodGet, "/api/n9e/board/20", old.AccessToken))
}
