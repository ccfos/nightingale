package router

import (
	"net/http"
	"testing"
)

func TestLANReadonlyRouteAllowlist(t *testing.T) {
	for _, test := range []struct {
		method, path string
		want         bool
	}{
		{http.MethodGet, "/api/n9e/site-access/health", true},
		{http.MethodGet, "/api/n9e/targets", true},
		{http.MethodGet, "/api/n9e/alert-cur-events/list", true},
		{http.MethodHead, "/api/n9e/targets", false},
		{http.MethodPut, "/api/n9e/targets", false},
		{http.MethodPut, "/api/n9e/targets/note", false},
		{http.MethodGet, "/api/n9e/targets/device-detail", false},
		{http.MethodGet, "/api/n9e/self/token", false},
		{http.MethodGet, "/api/n9e/proxy/:id/*url", false},
		{http.MethodPost, "/api/n9e/auth/refresh", false},
	} {
		if got := safeLANRead(test.method, test.path); got != test.want {
			t.Errorf("%s %s: got %t, want %t", test.method, test.path, got, test.want)
		}
	}
}
