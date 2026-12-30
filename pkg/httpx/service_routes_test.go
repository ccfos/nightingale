package httpx_test

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ccfos/nightingale/v6/pkg/httpx"

	"github.com/flashcatcloud/ibex/src/server/config"
	ibexrouter "github.com/flashcatcloud/ibex/src/server/router"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// Mounts the real ibex routes, so the test also fails if ibex moves them to another prefix.
func TestGuardServiceRoutes_IbexFollowsServiceSwitch(t *testing.T) {
	previous := config.C.BasicAuth
	config.C.BasicAuth = gin.Accounts{"service": "local-password"}
	t.Cleanup(func() { config.C.BasicAuth = previous })

	for _, tc := range []struct {
		name   string
		enable bool
		status int
	}{
		{name: "disabled", enable: false, status: http.StatusNotFound},
		{name: "enabled still requires credentials", enable: true, status: http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var cfg httpx.Config
			cfg.APIForService.Enable = tc.enable
			r := gin.New()
			r.GET("/before", func(c *gin.Context) { c.Status(http.StatusOK) })
			r.Use(httpx.GuardServiceRoutes(cfg, "/ibex/v1/"))
			ibexrouter.ConfigRouter(r)
			r.GET("/after", func(c *gin.Context) { c.Status(http.StatusOK) })

			checked := 0
			for _, route := range r.Routes() {
				if !strings.HasPrefix(route.Path, "/ibex/") {
					continue
				}
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(route.Method, route.Path, nil))
				require.Equal(t, tc.status, w.Code, "%s %s", route.Method, route.Path)
				checked++
			}
			require.NotZero(t, checked)

			if !tc.enable {
				req := httptest.NewRequest(http.MethodGet, "/ibex/v1/tasks", nil)
				req.SetBasicAuth("service", "local-password")
				w := httptest.NewRecorder()
				r.ServeHTTP(w, req)
				require.Equal(t, http.StatusNotFound, w.Code)
			}

			for _, path := range []string{"/before", "/after"} {
				w := httptest.NewRecorder()
				r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
				require.Equal(t, http.StatusOK, w.Code, path)
			}
		})
	}
}
