package victorialogs

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ccfos/nightingale/v6/datasource"
	"github.com/ccfos/nightingale/v6/pkg/dsauth"
)

func TestVictoriaLogsCloudAuthViaApplyAuthAndValidate(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"vl-tok","token_type":"bearer","expires_in":3600}`)
	}))
	defer tokenSrv.Close()

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer vl-tok" {
			t.Errorf("Authorization = %q", got)
		}
		_, _ = w.Write([]byte(`{"values":[]}`))
	}))
	defer srv.Close()

	ds, err := datasource.GetDatasourceByType(VictoriaLogsType, map[string]interface{}{
		"victorialogs.addr":  srv.URL,
		"victorialogs.basic": map[string]interface{}{"victorialogs.user": "leftover-only-user"},
	})
	if err != nil {
		t.Fatal(err)
	}
	datasource.ApplyAuth(ds, dsauth.Config{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{
		ClientId: "c", ClientSecret: "s", TokenURL: tokenSrv.URL,
	}})

	if err := ds.Validate(context.Background()); err != nil {
		t.Fatalf("Validate should ignore leftover Basic credentials when cloud auth is active: %v", err)
	}
	if err := ds.InitClient(); err != nil {
		t.Fatal(err)
	}
	if _, err := ds.(*VictoriaLogs).FieldNames(context.Background(), "", 0, 0, 10, ""); err != nil {
		t.Fatal(err)
	}
}
