package loki

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ccfos/nightingale/v6/datasource"
	"github.com/ccfos/nightingale/v6/pkg/dsauth"
)

// The cloud auth reaches the plugin through datasource.ApplyAuth (dscache and
// datasource upsert), not through settings.
func TestLokiCloudAuthViaApplyAuth(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"loki-tok","token_type":"bearer","expires_in":3600}`)
	}))
	defer tokenSrv.Close()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer loki-tok" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"status":"success","data":["app"]}`))
	}))
	defer server.Close()

	ds, err := datasource.GetDatasourceByType(LokiType, map[string]interface{}{
		"loki.addr":  server.URL,
		"loki.basic": map[string]interface{}{"loki.user": "u", "loki.password": "p"},
	})
	if err != nil {
		t.Fatal(err)
	}
	auth := dsauth.Config{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{ClientId: "c", ClientSecret: "s", TokenURL: tokenSrv.URL}}
	datasource.ApplyAuth(ds, auth)

	plain, _ := datasource.GetDatasourceByType(LokiType, map[string]interface{}{
		"loki.addr":  server.URL,
		"loki.basic": map[string]interface{}{"loki.user": "u", "loki.password": "p"},
	})
	if ds.Equal(plain) {
		t.Fatal("a changed auth must make Equal false so the client is rebuilt")
	}

	if err := ds.InitClient(); err != nil {
		t.Fatal(err)
	}
	if _, err := ds.(*Loki).LabelNames(context.Background(), "", 0, 0, "", 10); err != nil {
		t.Fatal(err)
	}
}

func TestLokiLabelNamesCacheKeyIncludesCloudAuth(t *testing.T) {
	newLoki := func(auth dsauth.Config) *Loki {
		t.Helper()
		ds, err := datasource.GetDatasourceByType(LokiType, map[string]interface{}{
			"loki.addr": "https://loki.example.com/loki",
		})
		if err != nil {
			t.Fatal(err)
		}
		datasource.ApplyAuth(ds, auth)
		return ds.(*Loki)
	}

	tenantA := newLoki(dsauth.Config{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{
		ClientId: "tenant-a", ClientSecret: "secret-a", TokenURL: "https://idp.example.com/token",
	}})
	tenantB := newLoki(dsauth.Config{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{
		ClientId: "tenant-b", ClientSecret: "secret-b", TokenURL: "https://idp.example.com/token",
	}})
	roleA := newLoki(dsauth.Config{Type: dsauth.TypeSigV4, SigV4: &dsauth.SigV4Config{
		Region: "us-east-1", RoleArn: "arn:aws:iam::111111111111:role/loki",
	}})
	roleB := newLoki(dsauth.Config{Type: dsauth.TypeSigV4, SigV4: &dsauth.SigV4Config{
		Region: "us-east-1", RoleArn: "arn:aws:iam::222222222222:role/loki",
	}})
	noneAuth := newLoki(dsauth.Config{})
	basicTab := newLoki(dsauth.Config{Type: dsauth.TypeBasic})

	key := func(l *Loki) string { return l.labelNamesCacheKey(`{app="api"}`, 1700000000, 1700003600) }
	if key(tenantA) == key(tenantB) {
		t.Fatal("distinct OAuth2 identities must not share labelNamesCacheKey")
	}
	if key(roleA) == key(roleB) {
		t.Fatal("distinct SigV4 roles must not share labelNamesCacheKey")
	}
	if key(tenantA) == key(noneAuth) {
		t.Fatal("cloud-auth and unauthenticated Loki datasources must not share labelNamesCacheKey")
	}
	if key(noneAuth) != key(basicTab) {
		t.Fatal("TypeNone and TypeBasic should produce the same labelNamesCacheKey")
	}
}
