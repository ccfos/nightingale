package conf

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/ccfos/nightingale/v6/pkg/httpx"
	"github.com/ccfos/nightingale/v6/pkg/secu"
	"github.com/gin-gonic/gin"
)

func TestMetricsBasicAuthConfig(t *testing.T) {
	const cryptoKey = "0123456789abcdef"
	const password = "scrape-password"
	const invalidCiphertext = "{{cipher}}!"
	encrypted, err := secu.DealWithEncrypt(password, cryptoKey)
	if err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name       string
		expose     bool
		username   string
		configPass string
		wantError  string
		wantStatus int
	}{
		{name: "encrypted password", expose: true, username: "prometheus", configPass: encrypted, wantStatus: http.StatusOK},
		{name: "empty username", expose: true, configPass: password, wantError: "HTTP.MetricsBasicAuth contains an empty username"},
		{name: "invalid ciphertext", expose: true, username: "prometheus", configPass: invalidCiphertext, wantError: "failed to decrypt HTTP.MetricsBasicAuth password"},
		{name: "metrics disabled", configPass: invalidCiphertext, wantStatus: http.StatusNotFound},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			content := fmt.Sprintf(`[HTTP]
ExposeMetrics = %t

[HTTP.MetricsBasicAuth]
%q = %q

[Alert.Heartbeat]
IP = "127.0.0.1"
`, tt.expose, tt.username, tt.configPass)
			if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
			config, err := InitConfig(dir, cryptoKey)
			if tt.wantError != "" {
				if err == nil || !strings.Contains(err.Error(), tt.wantError) {
					t.Fatalf("InitConfig error = %v, want %q", err, tt.wantError)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}

			router := httpx.GinEngine(gin.TestMode, config.HTTP, func() map[string]struct{} { return nil }, func() bool { return false })
			req := httptest.NewRequest(http.MethodGet, "/metrics", nil)
			req.SetBasicAuth(tt.username, password)
			res := httptest.NewRecorder()
			router.ServeHTTP(res, req)
			if res.Code != tt.wantStatus {
				t.Fatalf("GET /metrics status = %d, want %d", res.Code, tt.wantStatus)
			}
		})
	}
}
