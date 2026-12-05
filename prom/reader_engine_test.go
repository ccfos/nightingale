package prom

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ccfos/nightingale/v6/conf"
	"github.com/ccfos/nightingale/v6/models"
	n9ectx "github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/stretchr/testify/require"
)

func promDatasource(id int64, clusterName string) *models.Datasource {
	return &models.Datasource{
		Id:          id,
		Name:        clusterName + "-prom",
		PluginType:  models.PROMETHEUS,
		ClusterName: clusterName,
		HTTPJson:    models.HTTP{Url: "http://center.example:9090"},
		SettingsJson: map[string]interface{}{
			"prometheus.internal_addr": "http://10.0.0.10:9090",
		},
	}
}

func TestPromClientMap_EdgeUsesInternalAddrOnlyForOwnEngine(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var dat []*models.Datasource
		if r.URL.Query().Get("typ") == models.PROMETHEUS {
			dat = []*models.Datasource{
				promDatasource(1, "edge-b"),
				promDatasource(2, "edge-a"),
				promDatasource(3, ""),
			}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"dat": dat, "err": ""})
	}))
	t.Cleanup(srv.Close)

	original := PromOptions
	PromOptions = &PromOptionsStruct{Data: map[int64]PromOption{}}
	t.Cleanup(func() { PromOptions = original })

	edgeCtx := n9ectx.NewContext(context.Background(), nil, false, conf.CenterApi{Addrs: []string{srv.URL}})
	pc := &PromClientMap{ctx: edgeCtx, engineName: "edge-b"}
	pc.Reset()
	pc.loadFromDatabase()

	want := map[int64]string{
		1: "http://10.0.0.10:9090",      // 本引擎集群的数据源走内网地址
		2: "http://center.example:9090", // 其他引擎集群的数据源走中心 URL
		3: "http://10.0.0.10:9090",      // 未关联集群保持原有行为
	}
	for id, url := range want {
		po, found := PromOptions.Get(id)
		require.True(t, found, "datasource %d", id)
		require.Equal(t, url, po.Url, "datasource %d", id)
	}
}

func TestPromClientMap_EdgeWithoutEngineNameKeepsInternalAddr(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var dat []*models.Datasource
		if r.URL.Query().Get("typ") == models.PROMETHEUS {
			dat = []*models.Datasource{promDatasource(2, "edge-a")}
		}
		_ = json.NewEncoder(w).Encode(map[string]interface{}{"dat": dat, "err": ""})
	}))
	t.Cleanup(srv.Close)

	original := PromOptions
	PromOptions = &PromOptionsStruct{Data: map[int64]PromOption{}}
	t.Cleanup(func() { PromOptions = original })

	edgeCtx := n9ectx.NewContext(context.Background(), nil, false, conf.CenterApi{Addrs: []string{srv.URL}})
	pc := &PromClientMap{ctx: edgeCtx}
	pc.Reset()
	pc.loadFromDatabase()

	po, found := PromOptions.Get(2)
	require.True(t, found)
	require.Equal(t, "http://10.0.0.10:9090", po.Url)
}
