package oidcx

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/golang-jwt/jwt"
	"github.com/redis/go-redis/v9"
)

func TestBrowserFlowBindsStatePKCEAndNonce(t *testing.T) {
	t.Run("direct", func(t *testing.T) { testBrowserFlowBindsStatePKCEAndNonce(t, false) })
	t.Run("backchannel", func(t *testing.T) { testBrowserFlowBindsStatePKCEAndNonce(t, true) })
}

func testBrowserFlowBindsStatePKCEAndNonce(t *testing.T, useBackchannel bool) {
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	address := ""
	mux := http.NewServeMux()
	server := httptest.NewServer(mux)
	defer server.Close()
	address = server.URL
	backchannel := ""
	if useBackchannel {
		address = "https://issuer.example.invalid"
		backchannel = server.URL
	}
	mux.HandleFunc("/.well-known/openid-configuration", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"issuer":%q,"authorization_endpoint":%q,"token_endpoint":%q,"jwks_uri":%q}`, address, address+"/auth", address+"/token", address+"/jwks")
	})
	mux.HandleFunc("/jwks", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		size := base64.RawURLEncoding.EncodeToString(privateKey.PublicKey.N.Bytes())
		exponent := base64.RawURLEncoding.EncodeToString(big.NewInt(int64(privateKey.PublicKey.E)).Bytes())
		fmt.Fprintf(w, `{"keys":[{"kty":"RSA","alg":"RS256","use":"sig","n":%q,"e":%q}]}`, size, exponent)
	})
	var mu sync.Mutex
	expectations := map[string]url.Values{}
	exchanges := 0
	mux.HandleFunc("/token", func(w http.ResponseWriter, r *http.Request) {
		_ = r.ParseForm()
		mu.Lock()
		expectation := expectations[r.Form.Get("code")]
		exchanges++
		mu.Unlock()
		verifier := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if base64.RawURLEncoding.EncodeToString(verifier[:]) != expectation.Get("code_challenge") {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		nonce := expectation.Get("nonce")
		if r.Form.Get("code") == "wrong-nonce" {
			nonce = "unrelated"
		}
		raw, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.MapClaims{
			"iss": address, "aud": "night", "sub": "employee", "nonce": nonce, "exp": time.Now().Add(time.Minute).Unix(),
		}).SignedString(privateKey)
		if err != nil {
			t.Error(err)
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"id_token": raw, "access_token": "opaque"})
	})

	client, err := New(Config{Enable: true, SsoAddr: address, BackchannelURL: backchannel, ClientId: "night", RedirectURL: "https://site.example.invalid/oidc"})
	if err != nil {
		t.Fatal(err)
	}
	cache := redis.NewClient(&redis.Options{Addr: miniredis.RunT(t).Addr()})
	defer cache.Close()
	ctx := context.Background()
	for _, code := range []string{"valid", "wrong-nonce"} {
		target, err := client.AuthorizeBrowser(ctx, cache, "/local", "browser-1")
		if err != nil {
			t.Fatal(err)
		}
		auth, err := url.Parse(target)
		if err != nil {
			t.Fatal(err)
		}
		values := auth.Query()
		if values.Get("code_challenge_method") != "S256" || values.Get("nonce") == "" || values.Has("prompt") {
			t.Fatal("OIDC transaction has no PKCE challenge or nonce")
		}
		state := values.Get("state")
		mu.Lock()
		expectations[code] = values
		prior := exchanges
		mu.Unlock()
		if _, err := client.CallbackBrowser(ctx, cache, code, state, "browser-2"); err == nil {
			t.Fatal("another browser consumed the transaction")
		}

		out, err := client.CallbackBrowser(ctx, cache, code, state, "browser-1")
		if code == "valid" && (err != nil || out.Subject != "employee" || out.Issuer != address || out.Redirect != "/local") {
			t.Fatalf("valid identity not returned: %v", err)
		}
		if code == "wrong-nonce" && err == nil {
			t.Fatal("foreign nonce accepted")
		}
		if _, err := client.CallbackBrowser(ctx, cache, code, state, "browser-1"); err == nil {
			t.Fatal("authorization state is replayable")
		}
		mu.Lock()
		if exchanges != prior+1 {
			t.Fatalf("invalid callback reached token endpoint: %d", exchanges)
		}
		mu.Unlock()
	}
	target, err := client.AuthorizeSilentBrowser(ctx, cache, "/site/v17/", "site-browser")
	if err != nil {
		t.Fatal(err)
	}
	auth, err := url.Parse(target)
	if err != nil {
		t.Fatal(err)
	}
	values := auth.Query()
	if values.Get("prompt") != "none" || values.Get("nonce") == "" || values.Get("code_challenge_method") != "S256" {
		t.Fatal("site sign-in needs a silent, bound OIDC request")
	}
	state := values.Get("state")
	if client.DiscardBrowser(ctx, cache, state, "wrong-browser") == nil {
		t.Fatal("a different browser discarded the transaction")
	}
	if err := client.DiscardBrowser(ctx, cache, state, "site-browser"); err != nil {
		t.Fatal(err)
	}
	if _, err := client.CallbackBrowser(ctx, cache, "valid", state, "site-browser"); err == nil {
		t.Fatal("discarded state was accepted by the success callback")
	}

}
