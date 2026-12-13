package router

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/ccfos/nightingale/v6/center/cconf"
	"github.com/ccfos/nightingale/v6/center/siteaccess"
	"github.com/ccfos/nightingale/v6/center/sso"
	"github.com/ccfos/nightingale/v6/pkg/oidcx"
	"github.com/coreos/go-oidc"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"golang.org/x/oauth2"
)

func TestBrandedLANLoginHandoff(t *testing.T) {
	gin.SetMode(gin.TestMode)
	store := miniredis.RunT(t)
	cache := redis.NewClient(&redis.Options{Addr: store.Addr()})
	t.Cleanup(func() { _ = cache.Close() })
	const lan = "http://192.168.1.20:30301"
	const public = "https://site.example.test"
	const deepLink = "/targets?group=2"
	const loginURL = "/login?redirect=%2Ftargets%3Fgroup%3D2"
	const issuer = "https://auth.example.test/realms/site"
	idp := &oidcx.SsoClient{
		Enable: true, CallbackAddr: public + "/callback", Provider: &oidc.Provider{},
		Config: oauth2.Config{ClientID: "site", RedirectURL: public + "/callback", Endpoint: oauth2.Endpoint{AuthURL: issuer + "/authorize"}},
	}
	routes := gin.New()
	rt := &Router{
		Center:     cconf.Center{SiteAccess: cconf.SiteAccessConfig{Enable: true, LANBrandedLogin: true, LANAdminOrigin: lan}},
		SiteAccess: &siteaccess.Service{}, Sso: &sso.SsoClient{OIDC: idp}, Redis: cache,
	}
	routes.GET("/api/n9e/auth/redirect", rt.loginRedirect)
	routes.NoRoute(func(c *gin.Context) {
		if !rt.serveBrandedLANLogin(c) {
			c.String(http.StatusOK, "native page")
		}
	})

	visit := func(addr string, fetchSite string, cookies ...*http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, addr, nil)
		if fetchSite != "" {
			req.Header.Set("Sec-Fetch-Site", fetchSite)
		}
		for _, cookie := range cookies {
			req.AddCookie(cookie)
		}
		routes.ServeHTTP(rec, req)
		return rec
	}
	for _, path := range []string{"/login?admin", "/login?sso=cas", "/dashboard"} {
		res := visit(lan+path, "")
		if res.Body.String() != "native page" || len(res.Result().Cookies()) != 0 {
			t.Fatalf("native entry changed for %s", path)
		}
	}

	rec := visit(lan+loginURL, "")
	if rec.Code != http.StatusOK || rec.Header().Get("Cache-Control") != "no-store" ||
		!strings.Contains(rec.Body.String(), "/login?admin=&amp;redirect=%2Ftargets%3Fgroup%3D2") ||
		!strings.Contains(rec.Body.String(), "/login?redirect=%2Ftargets%3Fgroup%3D2&amp;sso=oidc") ||
		strings.Contains(rec.Body.String(), "<script>") || len(store.Keys()) != 0 || len(rec.Result().Cookies()) != 0 {
		t.Fatal("the login method choice started an OIDC flow or lost the original path")
	}

	start := func(entry string) (string, []*http.Cookie) {
		t.Helper()
		launch := visit(entry, "same-origin")
		launchURL := launch.Header().Get("Location")
		if launch.Code != http.StatusFound || !strings.HasPrefix(launchURL, public+"/login?launch=") || len(launch.Result().Cookies()) != 0 {
			t.Fatal("LAN login must start the browser flow at the HTTPS origin")
		}
		auth := visit(launchURL, "cross-site")
		if auth.Code != http.StatusFound {
			t.Fatalf("authorization did not start: HTTP %d", auth.Code)
		}
		if repeated := visit(launchURL, "cross-site"); repeated.Header().Get("Location") != "/login" {
			t.Fatal("OIDC launch was reusable")
		}
		return auth.Header().Get("Location"), auth.Result().Cookies()
	}

	address, cookies := start(lan + loginURL + "&sso=oidc")
	idpURL, err := url.Parse(address)
	if err != nil {
		t.Fatal(err)
	}
	query := idpURL.Query()
	if idpURL.Host != "auth.example.test" || query.Get("prompt") != "login" || query.Get("code_challenge_method") != "S256" ||
		query.Get("nonce") == "" || query.Get("redirect_uri") != idp.CallbackAddr {
		t.Fatal("handoff did not use interactive browser authorization")
	}
	gotCookies := make(map[string]*http.Cookie)
	for _, cookie := range cookies {
		if !cookie.Secure || !cookie.HttpOnly || cookie.Domain != "" || cookie.SameSite != http.SameSiteLaxMode {
			t.Fatal("unexpected OIDC or administrator return cookie")
		}
		gotCookies[cookie.Name] = cookie
	}
	if gotCookies["n9e_oidc_browser"] == nil || gotCookies[lanAdminCookie] == nil {
		t.Fatal("browser cookies must be issued on HTTPS")
	}
	record, err := store.Get("n9e_oidc_" + query.Get("state"))
	if err != nil {
		t.Fatal(err)
	}
	var flow struct{ Redirect, Browser string }
	if err := json.Unmarshal([]byte(record), &flow); err != nil || flow.Redirect != deepLink ||
		flow.Browser != gotCookies["n9e_oidc_browser"].Value {
		t.Fatal("OIDC flow lost the original in-site path or browser binding")
	}

	admin := gotCookies[lanAdminCookie]
	for _, direct := range []struct{ path, fetchSite string }{{"/login?admin", "none"}, {"/login?admin=", "same-site"}} {
		if rec := visit(public+direct.path, direct.fetchSite, admin); rec.Body.String() != "native page" {
			t.Fatal("a normal public administrator visit switched to LAN")
		}
	}
	fallback := visit(public+"/login?admin", "same-site", admin)
	if fallback.Header().Get("Location") != lan+"/login?admin=&redirect=%2Ftargets%3Fgroup%3D2" || fallback.Code != http.StatusFound {
		t.Fatal("Keycloak administrator shortcut did not return to its original LAN site and page")
	}
	if rec := visit(public+"/login?admin", "same-site", admin); rec.Body.String() != "native page" {
		t.Fatal("LAN administrator shortcut was reusable")
	}

	_, pending := start(lan + loginURL + "&sso=oidc")
	store.FastForward(6 * time.Minute)
	if rec := visit(public+"/login?admin", "same-site", pending...); rec.Body.String() != "native page" {
		t.Fatal("expired LAN administrator shortcut was reused")
	}

	api := visit(lan+"/api/n9e/auth/redirect?redirect=%2Ftargets", "same-origin")
	var response struct{ Dat string }
	if err := json.Unmarshal(api.Body.Bytes(), &response); err != nil ||
		!strings.HasPrefix(response.Dat, public+"/login?launch=") || len(api.Result().Cookies()) != 0 {
		t.Fatal("direct OIDC API started a flow on an origin that cannot return its cookie")
	}

	canonical := visit(public+loginURL+"&sso=oidc", "")
	if !strings.HasPrefix(canonical.Header().Get("Location"), issuer+"/authorize?") ||
		len(canonical.Result().Cookies()) != 1 || canonical.Result().Cookies()[0].Name != "n9e_oidc_browser" {
		t.Fatal("direct public login should start OIDC without a LAN recovery marker")
	}
	rt.Center.SiteAccess.LANBrandedLogin = false
	if visit(lan+"/login", "").Body.String() != "native page" {
		t.Fatal("branded login was enabled without opt-in")
	}
}
