package router

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/ccfos/nightingale/v6/center/cconf"
	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/aop"
	nctx "github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/prom"
	"github.com/ccfos/nightingale/v6/storage"
	"github.com/gin-gonic/gin"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
	"gorm.io/driver/sqlite"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"
)

func init() {
	gin.SetMode(gin.TestMode)
}

func newMockPromServer(t *testing.T, wantUser, wantPass, sentinelMetric string, failAll *atomic.Bool) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if failAll != nil && failAll.Load() {
			http.Error(w, "stale upstream reached", http.StatusServiceUnavailable)
			return
		}
		if wantUser != "" {
			u, p, ok := r.BasicAuth()
			if !ok || u != wantUser || p != wantPass {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Path {
		case "/api/v1/label/__name__/values":
			_, _ = fmt.Fprintf(w, `{"status":"success","data":["up",%q]}`, sentinelMetric)
		case "/api/v1/query":
			_ = r.ParseForm()
			q := r.FormValue("query")
			if q == "1+1" {
				_, _ = w.Write([]byte(`{"status":"success","data":{"resultType":"scalar","result":[1700000000,"2"]}}`))
				return
			}
			_, _ = fmt.Fprintf(w, `{"status":"success","data":{"resultType":"vector","result":[{"metric":{"__name__":%q},"value":[1700000000,"1"]}]}}`, sentinelMetric)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func newMultiReplicaTestCluster(t *testing.T, withRedis bool) (*gorm.DB, *Router, *Router) {
	t.Helper()
	dsn := fmt.Sprintf("file:%s?mode=memory&cache=shared", t.Name())
	db, err := gorm.Open(sqlite.Open(dsn), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = sqlDB.Close() })
	require.NoError(t, db.AutoMigrate(&models.Datasource{}))

	var mr *miniredis.Miniredis
	if withRedis {
		mr = miniredis.RunT(t)
	}

	ctx, cancel := context.WithCancel(context.Background())

	buildReplica := func() *Router {
		c := &nctx.Context{Ctx: ctx, DB: db, IsCenter: true}
		rt := &Router{
			Center:          cconf.Center{Plugins: []cconf.Plugin{{Type: models.PROMETHEUS}}},
			Ctx:             c,
			DatasourceCache: memsto.NewDatasourceCacheInMemory(c, nil),
			PromClients:     prom.NewPromClientMap(c, ""),
		}
		require.NoError(t, rt.DatasourceCache.SyncOnce())
		rt.PromClients.SyncOnce()
		if mr != nil {
			rds := redis.NewClient(&redis.Options{Addr: mr.Addr()})
			t.Cleanup(func() { _ = rds.Close() })
			rt.Redis = rds
			rt.pubsubBus = storage.NewPubsubBus(rds)
			rt.startDatasourceSyncSubscriber(ctx)
		}
		return rt
	}

	podA, podB := buildReplica(), buildReplica()
	// Register cancel last so LIFO cleanup cancels subscriber contexts first.
	t.Cleanup(cancel)
	return db, podA, podB
}

func cleanupDatasourceGlobals(t *testing.T, ids ...int64) {
	t.Helper()
	t.Cleanup(func() {
		transportsLock.Lock()
		for _, id := range ids {
			if tr, ok := transports[id].(*http.Transport); ok {
				tr.CloseIdleConnections()
			}
			delete(transports, id)
			delete(updatedAts, id)
		}
		transportsLock.Unlock()
		for _, id := range ids {
			prom.PromOptions.Del(id)
		}
	})
}

func seedTestTplMatchIndex(t *testing.T) {
	t.Helper()
	tplMatchIdxMu.Lock()
	prev := make(map[string]*tplMatchIndex, len(tplMatchIdx))
	for k, v := range tplMatchIdx {
		prev[k] = v
	}
	idx := &tplMatchIndex{
		builtAt:   time.Now(),
		sentinels: []string{"mysql_global_status_uptime", "redis_uptime_in_seconds"},
		entries: []*tplComponentEntry{
			{
				ComponentID: 1,
				Component:   "Redis",
				Dashboards:  []tplDashboard{{UUID: 101, Name: "Redis Overview", Sentinels: []string{"redis_uptime_in_seconds"}}},
			},
			{
				ComponentID: 2,
				Component:   "MySQL",
				Dashboards:  []tplDashboard{{UUID: 202, Name: "MySQL Overview", Sentinels: []string{"mysql_global_status_uptime"}}},
			},
		},
	}
	tplMatchIdx[""] = idx
	tplMatchIdx["zh_CN"] = idx
	tplMatchIdx["en"] = idx
	tplMatchIdxMu.Unlock()

	t.Cleanup(func() {
		tplMatchIdxMu.Lock()
		tplMatchIdx = prev
		tplMatchIdxMu.Unlock()
	})
}

func newReplicaTestEngine(rt *Router) *gin.Engine {
	r := gin.New()
	r.Use(aop.Recovery())
	injectAdmin := func(c *gin.Context) {
		c.Set("username", "root")
		c.Set("user", &models.User{Id: 1, Username: "root", RolesLst: []string{"Admin"}})
		c.Next()
	}
	r.POST("/api/n9e/datasource/upsert", injectAdmin, rt.datasourceUpsert)
	r.POST("/api/n9e/datasource/status/update", injectAdmin, rt.datasourceUpdataStatus)
	r.DELETE("/api/n9e/datasource/", injectAdmin, rt.datasourceDel)
	r.POST("/api/n9e/datasource/grafana/import", injectAdmin, rt.datasourceGrafanaImport)
	r.POST("/api/n9e/datasource/template-match", injectAdmin, rt.datasourceTemplateMatch)
	r.POST("/api/n9e/batch-query-instant", injectAdmin, rt.promBatchQueryInstant)
	r.Any("/api/n9e/proxy/:id/*url", injectAdmin, rt.dsProxy)
	return r
}

func performJSONRequest(t *testing.T, engine *gin.Engine, method, path string, body interface{}) *httptest.ResponseRecorder {
	t.Helper()
	var buf bytes.Buffer
	if body != nil {
		require.NoError(t, json.NewEncoder(&buf).Encode(body))
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req := httptest.NewRequestWithContext(ctx, method, path, &buf)
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func TestMultiReplicaDatasourceSync_UpsertCreateAndEditPropagateImmediately(t *testing.T) {
	seedTestTplMatchIndex(t)

	var failV1 atomic.Bool
	promV1 := newMockPromServer(t, "", "", "redis_uptime_in_seconds", &failV1)
	promV2 := newMockPromServer(t, "ops", "s3cret", "mysql_global_status_uptime", nil)

	_, podA, podB := newMultiReplicaTestCluster(t, true)
	engA := newReplicaTestEngine(podA)
	engB := newReplicaTestEngine(podB)

	// 1. Create a new Prometheus datasource on Pod A.
	createResp := performJSONRequest(t, engA, http.MethodPost, "/api/n9e/datasource/upsert", models.Datasource{
		Name:       "prod-prom",
		PluginType: models.PROMETHEUS,
		Category:   "timeseries",
		HTTPJson: models.HTTP{
			Url:         promV1.URL,
			Timeout:     5000,
			DialTimeout: 2000,
			Headers:     map[string]string{"X-Scope": "alpha", "X-Env": "prod"},
		},
	})
	require.Equal(t, http.StatusOK, createResp.Code)

	var upsertEnvelope struct {
		Data struct {
			ID           int64                  `json:"id"`
			Verification datasourceVerification `json:"verification"`
		} `json:"data"`
		Error string `json:"error"`
	}
	require.NoError(t, json.Unmarshal(createResp.Body.Bytes(), &upsertEnvelope))
	require.Empty(t, upsertEnvelope.Error)
	require.Equal(t, "verified", upsertEnvelope.Data.Verification.State)
	dsID := upsertEnvelope.Data.ID
	require.Positive(t, dsID)
	cleanupDatasourceGlobals(t, dsID)

	// 2. Immediately hit Pod B (no 9s / 1s background loop running) for both
	// health probe (/proxy/:id) and sentinel template-match.
	proxyW := performJSONRequest(t, engB, http.MethodGet, fmt.Sprintf("/api/n9e/proxy/%d/api/v1/label/__name__/values", dsID), nil)
	require.Equal(t, http.StatusOK, proxyW.Code, "proxy body: %s", proxyW.Body.String())
	require.Contains(t, proxyW.Body.String(), "redis_uptime_in_seconds")

	matchW := performJSONRequest(t, engB, http.MethodPost, "/api/n9e/datasource/template-match", gin.H{"id": dsID})
	require.Equal(t, http.StatusOK, matchW.Code, "template-match body: %s", matchW.Body.String())
	require.Contains(t, matchW.Body.String(), `"component":"Redis"`)

	createdSnap := podB.DatasourceCache.GetById(dsID)
	require.NotNil(t, createdSnap)
	initialUpdatedAt := createdSnap.UpdatedAt

	// 3. Edit the existing datasource on Pod A (fixing URL + BasicAuth), while
	// poisoning promV1 and passing a stale client-side updated_at in the same second.
	// Read-side nil checks cannot rescue this path because Pod B already holds a
	// non-nil cached entry for dsID; only Pub/Sub + monotonic UpdatedAt can refresh it.
	failV1.Store(true)
	editResp := performJSONRequest(t, engA, http.MethodPost, "/api/n9e/datasource/upsert", models.Datasource{
		Id:         dsID,
		Name:       "prod-prom",
		PluginType: models.PROMETHEUS,
		Category:   "timeseries",
		UpdatedAt:  initialUpdatedAt, // simulate frontend echoing old updated_at
		HTTPJson: models.HTTP{
			Url:         promV2.URL,
			Timeout:     6000,
			DialTimeout: 2000,
		},
		AuthJson: models.Auth{
			BasicAuth:         true,
			BasicAuthUser:     "ops",
			BasicAuthPassword: "s3cret",
		},
	})
	require.Equal(t, http.StatusOK, editResp.Code)
	require.Contains(t, editResp.Body.String(), `"state":"verified"`)

	// Wait for Pod B's pub/sub subscriber to apply the broadcast update.
	require.Eventually(t, func() bool {
		snap := podB.DatasourceCache.GetById(dsID)
		return snap != nil && snap.HTTPJson.Url == promV2.URL && snap.UpdatedAt > initialUpdatedAt
	}, 2*time.Second, 5*time.Millisecond, "Pod B DatasourceCache did not receive edited datasource via pub/sub")

	// Verify Pod B's dsProxy and PromClients (template-match) both talk to promV2 with new credentials.
	proxyW2 := performJSONRequest(t, engB, http.MethodGet, fmt.Sprintf("/api/n9e/proxy/%d/api/v1/label/__name__/values", dsID), nil)
	require.Equal(t, http.StatusOK, proxyW2.Code, "proxy after edit body: %s", proxyW2.Body.String())
	require.Contains(t, proxyW2.Body.String(), "mysql_global_status_uptime")

	matchW2 := performJSONRequest(t, engB, http.MethodPost, "/api/n9e/datasource/template-match", gin.H{"id": dsID})
	require.Equal(t, http.StatusOK, matchW2.Code, "template-match after edit body: %s", matchW2.Body.String())
	require.Contains(t, matchW2.Body.String(), `"component":"MySQL"`)
	require.NotContains(t, matchW2.Body.String(), `"component":"Redis"`)
}

func TestMultiReplicaDatasourceSync_ImportStatusAndDeletePropagate(t *testing.T) {
	promSrv := newMockPromServer(t, "", "", "redis_uptime_in_seconds", nil)
	_, podA, podB := newMultiReplicaTestCluster(t, true)
	engA := newReplicaTestEngine(podA)
	engB := newReplicaTestEngine(podB)

	// 1. Grafana batch import on Pod A propagates to Pod B.
	importW := performJSONRequest(t, engA, http.MethodPost, "/api/n9e/datasource/grafana/import", []models.Datasource{
		{
			Name:       "grafana-prom",
			PluginType: models.PROMETHEUS,
			Category:   "timeseries",
			HTTPJson:   models.HTTP{Url: promSrv.URL, Timeout: 5000, DialTimeout: 2000},
		},
	})
	require.Equal(t, http.StatusOK, importW.Code)
	require.Contains(t, importW.Body.String(), `"status":"imported"`)

	var stored models.Datasource
	require.NoError(t, podA.Ctx.DB.Where("name = ?", "grafana-prom").First(&stored).Error)
	dsID := stored.Id
	cleanupDatasourceGlobals(t, dsID)

	require.Eventually(t, func() bool {
		return podB.DatasourceCache.GetById(dsID) != nil && !podB.PromClients.IsNil(dsID)
	}, 2*time.Second, 5*time.Millisecond)

	// 2. Status update on Pod A (even with stale UpdatedAt) propagates to Pod B.
	beforeStatusTs := podB.DatasourceCache.GetById(dsID).UpdatedAt
	statusW := performJSONRequest(t, engA, http.MethodPost, "/api/n9e/datasource/status/update", models.Datasource{
		Id:        dsID,
		Status:    "disabled",
		UpdatedAt: beforeStatusTs,
	})
	require.Equal(t, http.StatusOK, statusW.Code)

	require.Eventually(t, func() bool {
		snap := podB.DatasourceCache.GetById(dsID)
		return snap != nil && snap.Status == "disabled" && snap.UpdatedAt > beforeStatusTs
	}, 2*time.Second, 5*time.Millisecond)

	// 3. Delete on Pod A evicts both DatasourceCache and PromClients on Pod B.
	delW := performJSONRequest(t, engA, http.MethodDelete, "/api/n9e/datasource/", []int64{dsID})
	require.Equal(t, http.StatusOK, delW.Code)

	require.Eventually(t, func() bool {
		return podB.DatasourceCache.GetById(dsID) == nil && podB.PromClients.IsNil(dsID)
	}, 2*time.Second, 5*time.Millisecond)

	// Advance past miss-cooldown check: even if miss fallback runs, deleted ID remains absent.
	podB.dsMissSyncMu.Lock()
	podB.dsLastMissSync = time.Time{}
	podB.dsMissSyncMu.Unlock()

	proxyGone := performJSONRequest(t, engB, http.MethodGet, fmt.Sprintf("/api/n9e/proxy/%d/api/v1/label/__name__/values", dsID), nil)
	require.Equal(t, http.StatusBadRequest, proxyGone.Code)
	require.Contains(t, proxyGone.Body.String(), "no such datasource")

	matchGone := performJSONRequest(t, engB, http.MethodPost, "/api/n9e/datasource/template-match", gin.H{"id": dsID})
	require.Equal(t, http.StatusNotFound, matchGone.Code)
}

func TestDatasourceMissFallback_ConcurrentMissesAndInvalidIDCooldown(t *testing.T) {
	seedTestTplMatchIndex(t)
	promSrv := newMockPromServer(t, "", "", "redis_uptime_in_seconds", nil)

	// Simulate Redis-less / delayed-pubsub environment: write directly to DB,
	// then hit Pod B concurrently across dsProxy, template-match, and batch-query-instant.
	db, _, podB := newMultiReplicaTestCluster(t, false)
	engB := newReplicaTestEngine(podB)

	ds := models.Datasource{
		Name:       "direct-db-prom",
		PluginType: models.PROMETHEUS,
		Category:   "timeseries",
		Status:     "enabled",
		HTTPJson:   models.HTTP{Url: promSrv.URL, Timeout: 5000, DialTimeout: 2000},
	}
	require.NoError(t, ds.Add(podB.Ctx))
	cleanupDatasourceGlobals(t, ds.Id)

	var queryCount atomic.Int64
	cbName := "count_ds_sync_queries"
	require.NoError(t, db.Callback().Query().Before("gorm:query").Register(cbName, func(_ *gorm.DB) {
		queryCount.Add(1)
	}))
	t.Cleanup(func() { _ = db.Callback().Query().Remove(cbName) })

	var wg sync.WaitGroup
	codes := make([]int, 3)
	wg.Add(3)
	go func() {
		defer wg.Done()
		w := performJSONRequest(t, engB, http.MethodGet, fmt.Sprintf("/api/n9e/proxy/%d/api/v1/label/__name__/values", ds.Id), nil)
		codes[0] = w.Code
	}()
	go func() {
		defer wg.Done()
		w := performJSONRequest(t, engB, http.MethodPost, "/api/n9e/datasource/template-match", gin.H{"id": ds.Id})
		codes[1] = w.Code
	}()
	go func() {
		defer wg.Done()
		w := performJSONRequest(t, engB, http.MethodPost, "/api/n9e/batch-query-instant", BatchInstantForm{
			DatasourceId: ds.Id,
			Queries:      []InstantFormItem{{Time: 1700000000, Query: "1+1"}},
		})
		codes[2] = w.Code
	}()
	wg.Wait()

	require.Equal(t, []int{http.StatusOK, http.StatusOK, http.StatusOK}, codes)

	// Within the cooldown window, a flood of unknown datasource IDs must NOT hit the DB.
	queriesAfterInitialMiss := queryCount.Load()
	require.Positive(t, queriesAfterInitialMiss)

	for i := 0; i < 25; i++ {
		badID := int64(900000 + i)
		w1 := performJSONRequest(t, engB, http.MethodGet, fmt.Sprintf("/api/n9e/proxy/%d/api/v1/label/__name__/values", badID), nil)
		require.Equal(t, http.StatusBadRequest, w1.Code)
		w2 := performJSONRequest(t, engB, http.MethodPost, "/api/n9e/datasource/template-match", gin.H{"id": badID})
		require.Equal(t, http.StatusNotFound, w2.Code)
	}
	require.Equal(t, queriesAfterInitialMiss, queryCount.Load(), "invalid ID flood during cooldown must not trigger DB queries")
}

func TestDatasourceSync_MonotonicUpdatedAtPreventsDeleteCreateStatCollision(t *testing.T) {
	promSrv := newMockPromServer(t, "", "", "redis_uptime_in_seconds", nil)
	_, podA, _ := newMultiReplicaTestCluster(t, false)
	engA := newReplicaTestEngine(podA)

	create := func(name string) int64 {
		w := performJSONRequest(t, engA, http.MethodPost, "/api/n9e/datasource/upsert", models.Datasource{
			Name:       name,
			PluginType: models.PROMETHEUS,
			Category:   "timeseries",
			HTTPJson:   models.HTTP{Url: promSrv.URL, Timeout: 5000, DialTimeout: 2000},
		})
		require.Equal(t, http.StatusOK, w.Code)
		var out struct {
			Data struct {
				ID int64 `json:"id"`
			} `json:"data"`
		}
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), &out))
		require.Positive(t, out.Data.ID)
		cleanupDatasourceGlobals(t, out.Data.ID)
		return out.Data.ID
	}

	id1 := create("ds-one")
	id2 := create("ds-two")

	// Rapid edits bump max(updated_at) ahead of wall clock.
	for i := 0; i < 2; i++ {
		w := performJSONRequest(t, engA, http.MethodPost, "/api/n9e/datasource/upsert", models.Datasource{
			Id:         id2,
			Name:       "ds-two",
			PluginType: models.PROMETHEUS,
			Category:   "timeseries",
			HTTPJson:   models.HTTP{Url: promSrv.URL, Timeout: int64(5000 + i), DialTimeout: 2000},
		})
		require.Equal(t, http.StatusOK, w.Code)
	}

	totalBefore, lastBefore := podA.DatasourceCache.GetStat()
	require.Equal(t, int64(2), totalBefore)

	// Delete the highest-watermark row (id2) and immediately create id3:
	// row count returns to 2, yet max(updated_at) must still exceed lastBefore
	// so stat-based polling (9s loop / edge nodes) detects the replacement.
	delW := performJSONRequest(t, engA, http.MethodDelete, "/api/n9e/datasource/", []int64{id2})
	require.Equal(t, http.StatusOK, delW.Code)
	id3 := create("ds-three")

	statAfter, err := models.DatasourceStatistics(podA.Ctx)
	require.NoError(t, err)
	require.Equal(t, int64(2), statAfter.Total)
	require.Greater(t, statAfter.LastUpdated, lastBefore)
	require.NotNil(t, podA.DatasourceCache.GetById(id1))
	require.Nil(t, podA.DatasourceCache.GetById(id2))
	require.NotNil(t, podA.DatasourceCache.GetById(id3))
}

func TestDatasourceSync_PubsubGenerationBypassesActiveMissCooldown(t *testing.T) {
	promSrv := newMockPromServer(t, "", "", "redis_uptime_in_seconds", nil)
	_, podA, podB := newMultiReplicaTestCluster(t, true)
	engA := newReplicaTestEngine(podA)
	engB := newReplicaTestEngine(podB)

	// Prime Pod B's negative-miss cooldown by querying an unknown ID right before
	// creating a real datasource on Pod A.
	missW := performJSONRequest(t, engB, http.MethodGet, "/api/n9e/proxy/999999/api/v1/label/__name__/values", nil)
	require.Equal(t, http.StatusBadRequest, missW.Code)

	createW := performJSONRequest(t, engA, http.MethodPost, "/api/n9e/datasource/upsert", models.Datasource{
		Name:       "cooldown-prom",
		PluginType: models.PROMETHEUS,
		Category:   "timeseries",
		HTTPJson:   models.HTTP{Url: promSrv.URL, Timeout: 5000, DialTimeout: 2000},
	})
	require.Equal(t, http.StatusOK, createW.Code)
	var out struct {
		Data struct {
			ID int64 `json:"id"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(createW.Body.Bytes(), &out))
	cleanupDatasourceGlobals(t, out.Data.ID)

	// Wait for pub/sub delivery and confirm Pod B serves the new datasource
	// inside the 500ms cooldown window without returning a false 400.
	require.Eventually(t, func() bool {
		return podB.dsPubsubGen.Load() > 0
	}, 2*time.Second, 2*time.Millisecond)

	probeW := performJSONRequest(t, engB, http.MethodGet, fmt.Sprintf("/api/n9e/proxy/%d/api/v1/label/__name__/values", out.Data.ID), nil)
	require.Equal(t, http.StatusOK, probeW.Code)
	require.Contains(t, probeW.Body.String(), "redis_uptime_in_seconds")
}
