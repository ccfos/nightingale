package dscache

import (
	"os"
	"sync"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/datasource"
	lokikit "github.com/ccfos/nightingale/v6/dskit/loki"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/dsauth"
)

func TestLokiN9eToDatasourceInfoMergesSettingsJson(t *testing.T) {
	ds := &datasource.DatasourceInfo{}
	item := models.Datasource{
		Name:        "prod-loki",
		ClusterName: "edge-a",
		SettingsJson: map[string]interface{}{
			"custom":    "kept",
			"loki.addr": "http://old.example",
		},
		HTTPJson: models.HTTP{
			Url:                 "http://loki.example",
			Timeout:             1234,
			DialTimeout:         567,
			MaxIdleConnsPerHost: 8,
			Headers:             map[string]string{"X-Scope-OrgID": "team-a"},
			TLS: models.TLS{
				SkipTlsVerify: true,
			},
		},
		AuthJson: models.Auth{
			BasicAuthUser:     "user",
			BasicAuthPassword: "pass",
		},
	}

	lokiN9eToDatasourceInfo(ds, item)

	if got := ds.Settings["custom"]; got != "kept" {
		t.Fatalf("expected custom setting to be preserved, got %#v", got)
	}
	if got := ds.Settings["loki.addr"]; got != "http://loki.example" {
		t.Fatalf("expected http url to override settings addr, got %#v", got)
	}
	if got := ds.Settings["loki.cluster_name"]; got != "edge-a" {
		t.Fatalf("expected cluster name from datasource cluster_name, got %#v", got)
	}
	basic, ok := ds.Settings["loki.basic"].(lokikit.LokiBasicAuth)
	if !ok {
		t.Fatalf("expected loki.basic type, got %#v", ds.Settings["loki.basic"])
	}
	if basic.LokiUser != "user" || basic.LokiPass != "pass" {
		t.Fatalf("unexpected basic auth: %#v", basic)
	}
}

func TestLokiN9eToDatasourceInfoDoesNotInventMaxQueryRows(t *testing.T) {
	ds := &datasource.DatasourceInfo{}

	lokiN9eToDatasourceInfo(ds, models.Datasource{})

	if _, exists := ds.Settings["loki.max_query_rows"]; exists {
		t.Fatalf("loki.max_query_rows should not be invented by dscache conversion")
	}
}

func TestPutDatasourcesEvictsClientWhenAuthPolicyRejectsUpdate(t *testing.T) {
	prevPolicy := dsauth.GetPolicy()
	t.Cleanup(func() {
		dsauth.SetPolicy(prevPolicy)
		DsCache.Delete("loki", 99001)
	})
	dsauth.SetPolicy(dsauth.Policy{})

	item := datasource.DatasourceInfo{
		Id:   99001,
		Name: "loki-policy-test",
		Type: "loki",
		Settings: map[string]interface{}{
			"loki.addr": "http://127.0.0.1:3100",
		},
		AuthJson: models.Auth{
			BasicAuth:         true,
			BasicAuthUser:     "user",
			BasicAuthPassword: "pass",
		},
	}

	PutDatasources([]datasource.DatasourceInfo{item}, false)

	deadline := time.Now().Add(2 * time.Second)
	for {
		if _, ok := DsCache.Get("loki", item.Id); ok {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("initial datasource was not cached")
		}
		time.Sleep(5 * time.Millisecond)
	}

	// Simulate an edge/alert node whose policy forbids ambient credentials
	// receiving an updated datasource switched to SigV4 default chain.
	dsauth.SetPolicy(dsauth.Policy{DisableAmbientCredentials: true})
	item.AuthJson = models.Auth{
		Config: dsauth.Config{
			Type:  dsauth.TypeSigV4,
			SigV4: &dsauth.SigV4Config{Region: "us-east-1"},
		},
	}

	PutDatasources([]datasource.DatasourceInfo{item}, false)

	if _, ok := DsCache.Get("loki", item.Id); ok {
		t.Fatal("stale cached client must be evicted when auth violates process policy")
	}
}

func TestCachePutEvictsStaleClientOnCloudAuthInitFailure(t *testing.T) {
	for _, env := range []string{"AZURE_CLIENT_ID", "AZURE_TENANT_ID", "AZURE_FEDERATED_TOKEN_FILE"} {
		if prev, ok := os.LookupEnv(env); ok {
			t.Cleanup(func() { _ = os.Setenv(env, prev) })
		} else {
			t.Cleanup(func() { _ = os.Unsetenv(env) })
		}
		_ = os.Unsetenv(env)
	}

	cache := &Cache{
		datas: make(map[string]map[int64]datasource.Datasource),
		mutex: new(sync.RWMutex),
	}

	initial, err := datasource.GetDatasourceByType("loki", map[string]interface{}{
		"loki.addr": "http://127.0.0.1:3100",
	})
	if err != nil {
		t.Fatal(err)
	}
	cache.Put("loki", 99002, initial)
	if _, ok := cache.Get("loki", 99002); !ok {
		t.Fatal("initial client should be cached")
	}

	updated, err := datasource.GetDatasourceByType("loki", map[string]interface{}{
		"loki.addr": "http://127.0.0.1:3100",
	})
	if err != nil {
		t.Fatal(err)
	}
	datasource.ApplyAuth(updated, dsauth.Config{
		Type: dsauth.TypeAzure,
		Azure: &dsauth.AzureConfig{
			Cloud:          dsauth.AzurePublic,
			CredentialType: dsauth.AzureCredentialWorkloadIdentity,
		},
	})
	cache.Put("loki", 99002, updated)
	if _, ok := cache.Get("loki", 99002); ok {
		t.Fatal("stale client must be evicted when cloud auth InitClient fails")
	}
}
