package router

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/stretchr/testify/require"
)

func TestNotifyChannelProviderLists_RequireNotificationRulePermission(t *testing.T) {
	rt := identityRouter(t, &models.User{}, &models.RoleOperation{}, &models.NotifyChannelConfig{})
	require.NoError(t, rt.Ctx.DB.Create(&[]models.User{
		{Id: 1, Username: "guest", Roles: "Guest"}, {Id: 2, Username: "editor", Roles: "Editor"},
	}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.RoleOperation{RoleName: "Editor", Operation: "/notification-rules"}).Error)
	rt.UserCache = &memsto.UserCacheType{}
	rt.HTTP.A2A.Disable = true
	rt.HTTP.ProxyAuth.Enable = true
	rt.HTTP.ProxyAuth.HeaderUserNameKey = "X-Remote-User"
	engine := mountedRouterEngine(t, rt)
	get := func(path, username string) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/api/n9e"+path, nil)
		req.Header.Set("X-Remote-User", username)
		req.Header.Set("X-Language", "en_US")
		w := httptest.NewRecorder()
		engine.ServeHTTP(w, req)
		return w
	}

	for _, path := range []string{
		"/flashduty-channel-list/7",
		"/pagerduty-service-list/7",
		"/pagerduty-integration-key/7/service/integration",
		"/jira-project-list/7",
		"/jira-issue-type-list/7?project=OPS",
		"/jira-issue-type-check/7?project=OPS&issue_type=1",
		"/jira-priority-list/7",
	} {
		t.Run(path, func(t *testing.T) {
			require.Equal(t, http.StatusUnauthorized, get(path, "").Code)
			require.Equal(t, http.StatusForbidden, get(path, "guest").Code)

			// Channel 7 does not exist, so the handler itself answers.
			w := get(path, "editor")
			require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
			require.Contains(t, w.Body.String(), "not found")
		})
	}
}
