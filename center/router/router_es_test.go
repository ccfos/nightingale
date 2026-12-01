package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/ccfos/nightingale/v6/datasource"
	"github.com/ccfos/nightingale/v6/datasource/es"
	"github.com/ccfos/nightingale/v6/datasource/opensearch"
	"github.com/ccfos/nightingale/v6/dscache"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/aop"
	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

func putRound6Datasource(t *testing.T, cate string, id int64, ds datasource.Datasource) {
	t.Helper()
	_, exists := dscache.DsCache.Get(cate, id)
	require.False(t, exists, "test datasource ID must be unused")
	dscache.DsCache.Put(cate, id, ds)
	t.Cleanup(func() {
		dscache.DsCache.Delete(cate, id)
	})
}

func r8cRequest(t *testing.T, handler gin.HandlerFunc, body interface{}, path string) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(body)
	require.NoError(t, err)
	gin.SetMode(gin.TestMode)
	e := gin.New()
	e.Use(aop.Recovery())
	e.Use(func(c *gin.Context) {
		c.Set("user", &models.User{Id: 7, Username: "editor", Roles: "Admin", RolesLst: []string{models.AdminRole}})
		c.Set("username", "editor")
	})
	e.Any("/:id", handler)
	w := httptest.NewRecorder()
	r := httptest.NewRequest("POST", path, bytes.NewReader(data))
	r.Header.Set("Content-Type", "application/json")
	r.Header.Set("X-Language", "en_US")
	e.ServeHTTP(w, r)
	return w
}

func r8cData(t *testing.T, w *httptest.ResponseRecorder, out interface{}) {
	t.Helper()
	require.Equal(t, 200, w.Code, w.Body.String())
	var reply struct {
		Dat json.RawMessage `json:"dat"`
		Err string          `json:"err"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &reply))
	require.Empty(t, reply.Err, w.Body.String())
	if out != nil {
		require.NoError(t, json.Unmarshal(reply.Dat, out))
	}
}

type stubDatasourceBase struct {
	tags []string // uncomparable slice field to verify Unwrap never compares interface values directly
}

func (stubDatasourceBase) Init(map[string]interface{}) (datasource.Datasource, error) {
	return nil, nil
}
func (stubDatasourceBase) InitClient() error                      { return nil }
func (stubDatasourceBase) Validate(context.Context) error         { return nil }
func (stubDatasourceBase) Equal(datasource.Datasource) bool       { return false }
func (stubDatasourceBase) MakeLogQuery(context.Context, interface{}, []string, int64, int64) (interface{}, error) {
	return nil, nil
}
func (stubDatasourceBase) MakeTSQuery(context.Context, interface{}, []string, int64, int64) (interface{}, error) {
	return nil, nil
}
func (stubDatasourceBase) QueryData(context.Context, interface{}) ([]models.DataResp, error) {
	return nil, nil
}
func (stubDatasourceBase) QueryLog(context.Context, interface{}) ([]interface{}, int64, error) {
	return nil, 0, nil
}
func (stubDatasourceBase) QueryMapData(context.Context, interface{}) ([]map[string]string, error) {
	return nil, nil
}

type esCapabilityDecorator struct {
	stubDatasourceBase
	indices []string
	fields  []string
	values  []string
	version string
}

func (d *esCapabilityDecorator) QueryIndices() ([]string, error) {
	return d.indices, nil
}
func (d *esCapabilityDecorator) QueryFields([]string) ([]string, error) {
	return d.fields, nil
}
func (d *esCapabilityDecorator) QueryFieldValue([]string, string, string) ([]string, error) {
	return d.values, nil
}
func (d *esCapabilityDecorator) ESVersion() string {
	return d.version
}

type esUnwrapDecorator struct {
	stubDatasourceBase
	inner datasource.Datasource
}

func (d esUnwrapDecorator) Unwrap() datasource.Datasource {
	return d.inner
}

type cyclicUnwrapDecorator struct {
	stubDatasourceBase
}

func (d cyclicUnwrapDecorator) Unwrap() datasource.Datasource {
	return d
}

func TestRouterESMetadataSupportsDecoratorsAndRejectsNonESWithoutPanic(t *testing.T) {
	rt := &Router{}

	t.Run("capability decorator", func(t *testing.T) {
		const id = int64(88101)
		putRound6Datasource(t, "elasticsearch", id, &esCapabilityDecorator{
			indices: []string{"cap-logs"},
			fields:  []string{"cap-field"},
			values:  []string{"cap-val"},
			version: "8.11.0",
		})
		body := map[string]interface{}{"cate": "elasticsearch", "datasource_id": id, "index": "cap-logs", "query": map[string]string{"field": "host"}}

		var indices []string
		r8cData(t, r8cRequest(t, rt.QueryIndices, body, "/1"), &indices)
		require.Equal(t, []string{"cap-logs"}, indices)

		var fields []string
		r8cData(t, r8cRequest(t, rt.QueryFields, body, "/1"), &fields)
		require.Equal(t, []string{"cap-field"}, fields)

		var values []string
		r8cData(t, r8cRequest(t, rt.QueryESVariable, body, "/1"), &values)
		require.Equal(t, []string{"cap-val"}, values)

		var info map[string]interface{}
		r8cData(t, r8cRequest(t, rt.ESClusterInfo, map[string]interface{}{"cate": "elasticsearch", "datasource_id": id}, "/1"), &info)
		require.Equal(t, "8.11.0", info["version"])
		require.Equal(t, true, info["is_sql_supported"])
	})

	t.Run("nested unwrap decorator", func(t *testing.T) {
		s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "application/json")
			switch {
			case strings.Contains(r.URL.Path, "_settings"):
				fmt.Fprint(w, `{"unwrap-logs":{"settings":{}}}`)
			case strings.Contains(r.URL.Path, "/field/"):
				fmt.Fprint(w, `{"unwrap-logs":{"mappings":{"env":{"full_name":"env","mapping":{"env":{"type":"keyword"}}}}}}`)
			case strings.Contains(r.URL.Path, "_search"):
				fmt.Fprint(w, `{"hits":{"total":{"value":0},"hits":[]},"aggregations":{"distinct":{"buckets":[{"key":"staging","doc_count":1}]}}}`)
			default:
				t.Errorf("unexpected path %s", r.URL.Path)
			}
		}))
		t.Cleanup(s.Close)

		baseES := &es.Elasticsearch{Nodes: []string{s.URL}, Timeout: 1000, Version: "7.10.2"}
		require.NoError(t, baseES.InitClient())
		t.Cleanup(func() {
			if baseES.Client != nil {
				baseES.Client.Stop()
			}
		})

		const id = int64(88102)
		wrapped := esUnwrapDecorator{inner: esUnwrapDecorator{inner: baseES}}
		putRound6Datasource(t, "elasticsearch", id, wrapped)
		body := map[string]interface{}{"cate": "elasticsearch", "datasource_id": id, "index": "unwrap-logs", "query": map[string]string{"field": "env"}}

		var indices []string
		r8cData(t, r8cRequest(t, rt.QueryIndices, body, "/1"), &indices)
		require.Equal(t, []string{"unwrap-logs"}, indices)

		var fields []string
		r8cData(t, r8cRequest(t, rt.QueryFields, body, "/1"), &fields)
		require.Equal(t, []string{"env"}, fields)

		var values []string
		r8cData(t, r8cRequest(t, rt.QueryESVariable, body, "/1"), &values)
		require.Equal(t, []string{"staging"}, values)

		var info map[string]interface{}
		r8cData(t, r8cRequest(t, rt.ESClusterInfo, map[string]interface{}{"cate": "elasticsearch", "datasource_id": id}, "/1"), &info)
		require.Equal(t, "7.10.2", info["version"])
		require.Equal(t, true, info["is_sql_supported"])
	})

	t.Run("non-es and cyclic uncomparable unwrap return error without panic", func(t *testing.T) {
		cases := []struct {
			name string
			id   int64
			ds   datasource.Datasource
		}{
			{name: "plain non-es", id: 88103, ds: stubDatasourceBase{tags: []string{"x"}}},
			{name: "cyclic unwrap", id: 88104, ds: cyclicUnwrapDecorator{stubDatasourceBase: stubDatasourceBase{tags: []string{"y"}}}},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				putRound6Datasource(t, "elasticsearch", tc.id, tc.ds)
				body := map[string]interface{}{"cate": "elasticsearch", "datasource_id": tc.id, "index": "logs", "query": map[string]string{"field": "env"}}
				w := r8cRequest(t, rt.QueryIndices, body, "/1")
				require.Equal(t, 200, w.Code)
				require.Contains(t, w.Body.String(), "cluster not elasticsearch")

				w = r8cRequest(t, rt.QueryFields, body, "/1")
				require.Equal(t, 200, w.Code)
				require.Contains(t, w.Body.String(), "cluster not elasticsearch")

				w = r8cRequest(t, rt.QueryESVariable, body, "/1")
				require.Equal(t, 200, w.Code)
				require.Contains(t, w.Body.String(), "cluster not elasticsearch")

				w = r8cRequest(t, rt.ESClusterInfo, map[string]interface{}{"cate": "elasticsearch", "datasource_id": tc.id}, "/1")
				require.Equal(t, 200, w.Code)
				require.Contains(t, w.Body.String(), "cluster not elasticsearch")
			})
		}
	})

	t.Run("rejects opensearch and normalizes elasticsearch aliases", func(t *testing.T) {
		var osHits int
		osSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			osHits++
			w.WriteHeader(http.StatusOK)
		}))
		t.Cleanup(osSrv.Close)

		osDS := &opensearch.OpenSearch{Nodes: []string{osSrv.URL}, Timeout: 1000, Version: "2.11.0"}
		putRound6Datasource(t, "opensearch", 88105, osDS)
		putRound6Datasource(t, "elasticsearch", 88106, osDS)

		for _, cate := range []string{"opensearch", " opensearch ", "opensearch.logging"} {
			body := map[string]interface{}{"cate": cate, "datasource_id": 88105, "index": "logs", "query": map[string]string{"field": "env"}}
			w := r8cRequest(t, rt.QueryIndices, body, "/1")
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Body.String(), "cluster not exists")
			w = r8cRequest(t, rt.QueryFields, body, "/1")
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Body.String(), "cluster not exists")
			w = r8cRequest(t, rt.QueryESVariable, body, "/1")
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Body.String(), "cluster not exists")
			w = r8cRequest(t, rt.ESClusterInfo, map[string]interface{}{"cate": cate, "datasource_id": 88105}, "/1")
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Body.String(), "cluster not exists")
		}

		// Even if an OpenSearch instance is placed in the elasticsearch slot or wrapped, it is rejected.
		osBody := map[string]interface{}{"cate": "elasticsearch", "datasource_id": 88106, "index": "logs", "query": map[string]string{"field": "env"}}
		for _, fn := range []func() *httptest.ResponseRecorder{
			func() *httptest.ResponseRecorder { return r8cRequest(t, rt.QueryIndices, osBody, "/1") },
			func() *httptest.ResponseRecorder { return r8cRequest(t, rt.QueryFields, osBody, "/1") },
			func() *httptest.ResponseRecorder { return r8cRequest(t, rt.QueryESVariable, osBody, "/1") },
			func() *httptest.ResponseRecorder { return r8cRequest(t, rt.ESClusterInfo, osBody, "/1") },
		} {
			w := fn()
			require.Equal(t, 200, w.Code)
			require.Contains(t, w.Body.String(), "cluster not elasticsearch")
		}
		require.Equal(t, 0, osHits)

		// Normalized elasticsearch aliases succeed.
		const esID = int64(88107)
		putRound6Datasource(t, "elasticsearch", esID, &esCapabilityDecorator{
			indices: []string{"alias-logs"},
			fields:  []string{"alias-field"},
			values:  []string{"alias-val"},
			version: "8.12.0",
		})
		for _, cate := range []string{" elasticsearch ", "elasticsearch.logging", " elasticsearch.logging "} {
			body := map[string]interface{}{"cate": cate, "datasource_id": esID, "index": "alias-logs", "query": map[string]string{"field": "env"}}
			var indices []string
			r8cData(t, r8cRequest(t, rt.QueryIndices, body, "/1"), &indices)
			require.Equal(t, []string{"alias-logs"}, indices)

			var fields []string
			r8cData(t, r8cRequest(t, rt.QueryFields, body, "/1"), &fields)
			require.Equal(t, []string{"alias-field"}, fields)

			var values []string
			r8cData(t, r8cRequest(t, rt.QueryESVariable, body, "/1"), &values)
			require.Equal(t, []string{"alias-val"}, values)

			var info map[string]interface{}
			r8cData(t, r8cRequest(t, rt.ESClusterInfo, map[string]interface{}{"cate": cate, "datasource_id": esID}, "/1"), &info)
			require.Equal(t, "8.12.0", info["version"])
		}
	})
}
