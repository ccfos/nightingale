package router

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/dsauth"

	"github.com/gin-gonic/gin"
	"github.com/glebarez/sqlite"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
)

func newOAuth2Servers(t *testing.T, upstreamStatus int) (tokenURL, upstreamURL string) {
	t.Helper()
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprint(w, `{"access_token":"tok","token_type":"bearer","expires_in":3600}`)
	}))
	t.Cleanup(tokenSrv.Close)
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer tok" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.WriteHeader(upstreamStatus)
		fmt.Fprint(w, `{"status":"success","data":{"resultType":"scalar","result":[0,"2"]}}`)
	}))
	t.Cleanup(upstream.Close)
	return tokenSrv.URL, upstream.URL
}

func testGinContext() *gin.Context {
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest(http.MethodPost, "/", nil)
	return c
}

func TestDatasourceCheckUsesCloudAuth(t *testing.T) {
	tokenURL, upstream := newOAuth2Servers(t, http.StatusOK)
	ds := models.Datasource{
		PluginType: models.PROMETHEUS,
		HTTPJson:   models.HTTP{Url: upstream},
		AuthJson: models.Auth{Config: dsauth.Config{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{
			ClientId: "c", ClientSecret: "s", TokenURL: tokenURL}}},
	}
	require.NoError(t, DatasourceCheck(testGinContext(), ds))
}

func TestDatasourceCheckExplainsAccessDenied(t *testing.T) {
	tokenURL, upstream := newOAuth2Servers(t, http.StatusForbidden)
	ds := models.Datasource{
		PluginType: models.PROMETHEUS,
		HTTPJson:   models.HTTP{Url: upstream},
		AuthJson: models.Auth{Config: dsauth.Config{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{
			ClientId: "c", ClientSecret: "s", TokenURL: tokenURL}}},
	}
	err := DatasourceCheck(testGinContext(), ds)
	require.Error(t, err)
	require.True(t, strings.HasPrefix(err.Error(), "["+dsauth.CodeAccessDenied+"]"), err.Error())
	require.NotContains(t, err.Error(), "credentials were accepted")
}

func TestDatasourceCheckExplainsSigV4SignatureRejected(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		fmt.Fprint(w, `{"message":"The request signature we calculated does not match the signature you provided."}`)
	}))
	t.Cleanup(upstream.Close)

	ds := models.Datasource{
		PluginType: models.PROMETHEUS,
		HTTPJson:   models.HTTP{Url: upstream.URL},
		AuthJson: models.Auth{Config: dsauth.Config{
			Type: dsauth.TypeSigV4,
			SigV4: &dsauth.SigV4Config{
				Region:         "us-east-1",
				Service:        "aps",
				CredentialType: dsauth.AWSCredentialKeys,
				AccessKey:      "AKIAEXAMPLE",
				SecretKey:      "wrong-secret",
			},
		}},
	}
	err := DatasourceCheck(testGinContext(), ds)
	require.Error(t, err)
	require.True(t, strings.HasPrefix(err.Error(), "["+dsauth.CodeAccessDenied+"]"), err.Error())
	require.Contains(t, err.Error(), "check the credentials/signature")
	require.NotContains(t, err.Error(), "credentials were accepted")
}

func TestDatasourceCheckExplainsTokenFailure(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
	}))
	t.Cleanup(tokenSrv.Close)
	ds := models.Datasource{
		PluginType: models.PROMETHEUS,
		HTTPJson:   models.HTTP{Url: "http://127.0.0.1:1"},
		AuthJson: models.Auth{Config: dsauth.Config{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{
			ClientId: "c", ClientSecret: "s", TokenURL: tokenSrv.URL}}},
	}
	err := DatasourceCheck(testGinContext(), ds)
	require.Error(t, err)
	require.True(t, strings.HasPrefix(err.Error(), "["+dsauth.CodeTokenFailed+"]"), err.Error())
}

func TestDatasourceCheckClassifiesTokenTimeout(t *testing.T) {
	tokenSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body)
		<-r.Context().Done()
	}))
	t.Cleanup(tokenSrv.Close)

	c := testGinContext()
	reqCtx, cancel := context.WithTimeout(context.Background(), 80*time.Millisecond)
	defer cancel()
	c.Request = c.Request.WithContext(reqCtx)

	ds := models.Datasource{
		PluginType: models.PROMETHEUS,
		HTTPJson:   models.HTTP{Url: "http://127.0.0.1:1"},
		AuthJson: models.Auth{Config: dsauth.Config{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{
			ClientId: "c", ClientSecret: "s", TokenURL: tokenSrv.URL}}},
	}
	err := DatasourceCheck(c, ds)
	require.Error(t, err)
	require.True(t, strings.HasPrefix(err.Error(), "["+dsauth.CodeTokenFailed+"]"), err.Error())
}

func TestDatasourceAuthPolicyGet(t *testing.T) {
	defer dsauth.SetPolicy(dsauth.Policy{})
	dsauth.SetPolicy(dsauth.Policy{DisableAmbientCredentials: true})

	w := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(w)
	c.Request = httptest.NewRequest(http.MethodGet, "/", nil)
	(&Router{}).datasourceAuthPolicyGet(c)

	body := w.Body.String()
	require.Contains(t, body, `"allow_ambient_credentials":false`)
	require.Contains(t, body, `"allow_assume_role":true`)
	require.Contains(t, body, `"sigv4_allowed_services":["aps","es","aoss"]`)
	require.Contains(t, body, `https://prometheus.monitor.azure.com/.default`)
}

func TestCloseIdleConnectionsAcceptsWrappedTransport(t *testing.T) {
	rt, err := dsauth.Wrap(&http.Transport{}, dsauth.Config{Type: dsauth.TypeOAuth2, OAuth2: &dsauth.OAuth2Config{
		ClientId: "c", ClientSecret: "s", TokenURL: "https://idp.example/token"}})
	require.NoError(t, err)
	transportPut(-1, 1, rt)
	_, has := transportGet(-1, 2) // updated_at changed → old transport closed, must not panic
	require.False(t, has)
}

func TestDatasourceCheckExplainsAzureWorkloadIdentityMissing(t *testing.T) {
	for _, env := range []string{"AZURE_CLIENT_ID", "AZURE_TENANT_ID", "AZURE_FEDERATED_TOKEN_FILE"} {
		if prev, ok := os.LookupEnv(env); ok {
			t.Cleanup(func() { _ = os.Setenv(env, prev) })
		} else {
			t.Cleanup(func() { _ = os.Unsetenv(env) })
		}
		_ = os.Unsetenv(env)
	}

	ds := models.Datasource{
		PluginType: models.PROMETHEUS,
		HTTPJson:   models.HTTP{Url: "https://prom.example.com"},
		AuthJson: models.Auth{Config: dsauth.Config{
			Type:  dsauth.TypeAzure,
			Azure: &dsauth.AzureConfig{Cloud: dsauth.AzurePublic, CredentialType: dsauth.AzureCredentialWorkloadIdentity},
		}},
	}
	err := DatasourceCheck(testGinContext(), ds)
	require.Error(t, err)
	require.True(t, strings.HasPrefix(err.Error(), "["+dsauth.CodeNoCredentials+"]"), err.Error())
}

func TestDatasourceGetsByServiceOmitsUnencryptableWithoutLeakingPlaintext(t *testing.T) {
	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{})
	require.NoError(t, err)
	require.NoError(t, db.AutoMigrate(&models.Datasource{}))

	c := ctx.NewContext(t.Context(), db, true)
	ds := &models.Datasource{
		Name:       "amp",
		PluginType: models.PROMETHEUS,
		HTTPJson:   models.HTTP{Url: "https://aps.example.com"},
		AuthJson: models.Auth{Config: dsauth.Config{
			Type: dsauth.TypeSigV4,
			SigV4: &dsauth.SigV4Config{
				Region: "us-east-1", CredentialType: dsauth.AWSCredentialKeys, AccessKey: "AKID", SecretKey: "top-secret-aws-key",
			},
		}},
	}
	require.NoError(t, ds.Add(c))

	rt := &Router{Ctx: c}
	rt.Center.RSA.OpenRSA = true
	rt.HTTP.RSA.RSAPublicKey = []byte("invalid-public-key")

	w := httptest.NewRecorder()
	gc, _ := gin.CreateTestContext(w)
	gc.Request = httptest.NewRequest(http.MethodGet, "/v1/n9e/datasources", nil)
	rt.datasourceGetsByService(gc)

	body := w.Body.String()
	require.NotContains(t, body, "top-secret-aws-key")
	require.NotContains(t, body, `"amp"`)
}
