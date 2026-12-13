//go:build linux

package main

import (
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
)

func TestSiteGatewayRoutesOnlyTrustedPreviewHTTPS(t *testing.T) {
	const canonicalHost = "n9e-dev1.zhiteng.win"
	site := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != canonicalHost || r.Header.Get("X-Forwarded-Proto") != "https" ||
			(r.URL.Path != "/landing" && (r.URL.Path != "/access/start" || r.URL.RawQuery != "launch=fake")) {
			t.Errorf("unexpected maintenance request: %s %s", r.Host, r.URL)
		}
		w.WriteHeader(http.StatusSeeOther)
	}))
	defer site.Close()
	normal := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/login" || r.Header.Get("Cookie") != "native-test=1" {
			t.Errorf("unexpected ordinary request: %s %q", r.URL, r.Header.Get("Cookie"))
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	defer normal.Close()

	ca := filepath.Join(t.TempDir(), "site-ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: site.Certificate().Raw}), 0600); err != nil {
		t.Fatal(err)
	}
	var ready atomic.Bool
	ready.Store(true)
	proxy := handler(manifest{Role: "development", SiteGatewayAddress: site.Listener.Addr().String(),
		SiteGatewayCAFile: ca, SiteGatewayHost: canonicalHost}, normal.URL, &ready)
	for _, sample := range []struct {
		path, host, source, proto string
		code                      int
	}{
		{"/access/start?launch=fake", canonicalHost, "127.0.0.1:8000", "https", http.StatusSeeOther},
		{"/access/start?launch=fake", "unrelated.invalid", "127.0.0.1:8000", "https", http.StatusNotFound},
		{"/access/start?launch=fake", canonicalHost, "192.168.50.3:8000", "https", http.StatusNotFound},
		{"/access/start?launch=fake", canonicalHost, "127.0.0.1:8000", "http", http.StatusNotFound},
		{"/login", canonicalHost, "127.0.0.1:8000", "https", http.StatusNoContent},
		{"/landing", canonicalHost, "127.0.0.1:8000", "https", http.StatusSeeOther},
	} {
		req := httptest.NewRequest(http.MethodGet, sample.path, nil)
		req.Host, req.RemoteAddr = sample.host, sample.source
		req.Header.Set("X-Forwarded-Proto", sample.proto)
		req.Header.Add("Cookie", "native-test=1")
		if sample.path == "/landing" {
			// Routing still remains on the managed gateway after its access cookie expires.
			req.Header.Add("Cookie", "__Host-v17_remote=1")
		} else {
			req.Header.Add("Cookie", "__Host-v17_night=test")
		}
		res := httptest.NewRecorder()
		proxy.ServeHTTP(res, req)
		if res.Code != sample.code {
			t.Errorf("%s from %s (%s): got %d; want %d", sample.path, sample.source, sample.host, res.Code, sample.code)
		}
	}
}
