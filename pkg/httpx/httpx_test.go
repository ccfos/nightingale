package httpx

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/BurntSushi/toml"
	"github.com/gin-gonic/gin"
)

func TestDiagnosticEndpoints(t *testing.T) {
	const config = "[HTTP]\nExposeMetrics = true\n"
	tests := []struct {
		name string
		toml string
		want int
	}{
		{name: "enabled by default", toml: config, want: http.StatusOK},
		{name: "disabled", toml: config + "DisableDiagnosticEndpoints = true\n", want: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var cfg struct{ HTTP Config }
			if _, err := toml.Decode(tt.toml, &cfg); err != nil {
				t.Fatal(err)
			}
			router := GinEngine(gin.TestMode, cfg.HTTP, func() map[string]struct{} { return nil }, func() bool { return false })
			router.NoRoute(func(c *gin.Context) {
				c.String(http.StatusOK, "frontend")
			})

			for _, path := range []string{"/ping", "/pid", "/ppid", "/addr", "/api/n9e/version", "/metrics"} {
				want := tt.want
				if path == "/metrics" {
					want = http.StatusOK
				}
				res := httptest.NewRecorder()
				router.ServeHTTP(res, httptest.NewRequest(http.MethodGet, path, nil))
				if res.Code != want {
					t.Errorf("GET %s status = %d, want %d", path, res.Code, want)
				}
				if res.Body.String() == "frontend" {
					t.Errorf("GET %s fell through to the frontend", path)
				}
			}
		})
	}
}

func TestMetricsBasicAuth(t *testing.T) {
	const expose = "[HTTP]\nExposeMetrics = true\n"
	const auth = "[HTTP.MetricsBasicAuth]\nprometheus = 'scrape-password'\n"
	const otherAuth = "[HTTP.APIForAgent.BasicAuth]\nagent = 'agent-password'\n" +
		"[HTTP.APIForService.BasicAuth]\nservice = 'service-password'\n"

	tests := []struct {
		name, config, path, user, password string
		status                             int
	}{
		{name: "disabled", config: "[HTTP]\nExposeMetrics = false\n" + auth, path: "/metrics", user: "prometheus", password: "scrape-password", status: http.StatusNotFound},
		{name: "anonymous by default", config: expose + otherAuth, path: "/metrics", status: http.StatusOK},
		{name: "empty auth table", config: expose + "[HTTP.MetricsBasicAuth]\n", path: "/metrics", status: http.StatusOK},
		{name: "missing credentials", config: expose + auth, path: "/metrics", status: http.StatusUnauthorized},
		{name: "wrong password", config: expose + auth, path: "/metrics", user: "prometheus", password: "wrong-password", status: http.StatusUnauthorized},
		{name: "agent credentials", config: expose + auth + otherAuth, path: "/metrics", user: "agent", password: "agent-password", status: http.StatusUnauthorized},
		{name: "service credentials", config: expose + auth + otherAuth, path: "/metrics", user: "service", password: "service-password", status: http.StatusUnauthorized},
		{name: "correct credentials", config: expose + auth, path: "/metrics", user: "prometheus", password: "scrape-password", status: http.StatusOK},
		{name: "ping stays public", config: expose + auth, path: "/ping", status: http.StatusOK},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var cfg struct{ HTTP Config }
			if _, err := toml.Decode(tt.config, &cfg); err != nil {
				t.Fatal(err)
			}
			router := GinEngine(gin.TestMode, cfg.HTTP, func() map[string]struct{} { return nil }, func() bool { return false })
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			if tt.user != "" {
				req.SetBasicAuth(tt.user, tt.password)
			}
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)

			if res.Code != tt.status {
				t.Fatalf("GET %s status = %d, want %d", tt.path, res.Code, tt.status)
			}
			if tt.status == http.StatusUnauthorized && !strings.HasPrefix(res.Header().Get("WWW-Authenticate"), "Basic ") {
				t.Error("missing Basic Auth challenge")
			}
			if tt.path == "/metrics" && tt.status == http.StatusOK && !strings.Contains(res.Body.String(), "# HELP go_goroutines") {
				t.Error("missing Prometheus metrics in the response")
			}
		})
	}
}
