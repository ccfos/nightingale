package dscache

import (
	"testing"

	"github.com/ccfos/nightingale/v6/datasource"
	lokikit "github.com/ccfos/nightingale/v6/dskit/loki"
	"github.com/ccfos/nightingale/v6/models"

	"github.com/stretchr/testify/require"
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

func TestFilterDatasourcesOfEngineKeepsRequiredOtherEngineDatasources(t *testing.T) {
	items := []models.Datasource{
		{Id: 1, ClusterName: "edge-b"},
		{Id: 2, ClusterName: "edge-a"},
		{Id: 3, ClusterName: ""},
		{Id: 4, ClusterName: "edge-c"},
	}

	got := filterDatasourcesOfEngine(items, "edge-b", map[int64]struct{}{2: {}})

	var ids []int64
	for _, it := range got {
		ids = append(ids, it.Id)
	}
	require.Equal(t, []int64{1, 2, 3}, ids)
}

func TestFilterDatasourcesOfEngineWithoutRequiredDatasources(t *testing.T) {
	items := []models.Datasource{
		{Id: 1, ClusterName: "edge-b"},
		{Id: 2, ClusterName: "edge-a"},
	}

	got := filterDatasourcesOfEngine(items, "edge-b", RequiredDatasourceIds())

	require.Len(t, got, 1)
	require.Equal(t, int64(1), got[0].Id)
}

func TestRequiredDatasourceIdsUsesRegisteredFunc(t *testing.T) {
	original := requiredDatasourceIdsFunc.Load()
	t.Cleanup(func() {
		if fn, ok := original.(func() map[int64]struct{}); ok {
			SetRequiredDatasourceIdsFunc(fn)
		} else {
			SetRequiredDatasourceIdsFunc(nil)
		}
	})

	SetRequiredDatasourceIdsFunc(func() map[int64]struct{} { return map[int64]struct{}{7: {}} })
	require.Equal(t, map[int64]struct{}{7: {}}, RequiredDatasourceIds())

	SetRequiredDatasourceIdsFunc(nil)
	require.Nil(t, RequiredDatasourceIds())
}
