package naming

import (
	"testing"
	"time"

	"github.com/glebarez/sqlite"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/stretchr/testify/require"
	"gorm.io/gorm"
	gormlogger "gorm.io/gorm/logger"

	"github.com/ccfos/nightingale/v6/alert/aconf"
	"github.com/ccfos/nightingale/v6/alert/astats"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
)

const (
	hbTestEngine = "hb-test-engine"
	hbTestSelf   = "10.0.0.1:17000"
	hbTestPeer   = "10.0.0.2:17000"
	hbTestDead   = "10.0.0.3:17000"
)

func newHeartbeatTestNaming(t *testing.T) (*Naming, *gorm.DB) {
	t.Helper()

	db, err := gorm.Open(sqlite.Open(":memory:"), &gorm.Config{Logger: gormlogger.Default.LogMode(gormlogger.Silent)})
	require.NoError(t, err)
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sqlDB.SetMaxOpenConns(1)
	require.NoError(t, db.AutoMigrate(&models.AlertingEngines{}, &models.Datasource{}))

	for _, ds := range []models.Datasource{
		{Id: 1, Name: "ds-1", ClusterName: hbTestEngine},
		{Id: 2, Name: "ds-2", ClusterName: hbTestEngine},
		{Id: 3, Name: "ds-other", ClusterName: "other-engine"},
	} {
		require.NoError(t, db.Create(&ds).Error)
	}

	localss = make(map[int64]string)
	localHostServers = make(map[string]string)
	t.Cleanup(func() {
		for _, key := range []string{"1", "2", hbTestEngine} {
			DatasourceHashRing.Del(key)
		}
	})

	n := &Naming{
		ctx:             &ctx.Context{DB: db, IsCenter: true},
		heartbeatConfig: aconf.HeartbeatConfig{Endpoint: hbTestSelf, EngineName: hbTestEngine},
		astats: &astats.Stats{
			CounterHeartbeatErrorTotal: prometheus.NewCounterVec(prometheus.CounterOpts{Name: "hb_test_error"}, []string{}),
			GaugeHeartbeatDuration:     prometheus.NewGauge(prometheus.GaugeOpts{Name: "hb_test_duration"}),
		},
	}
	return n, db
}

func addEngineRows(t *testing.T, db *gorm.DB, instance, cluster string, clock int64, dsIds ...int64) {
	t.Helper()
	for _, dsId := range dsIds {
		require.NoError(t, db.Create(&models.AlertingEngines{
			Instance: instance, EngineCluster: cluster, DatasourceId: dsId, Clock: clock,
		}).Error)
	}
}

func engineRowClock(t *testing.T, db *gorm.DB, instance string, dsId int64) []int64 {
	t.Helper()
	var clocks []int64
	require.NoError(t, db.Model(&models.AlertingEngines{}).
		Where("instance = ? and datasource_id = ?", instance, dsId).Pluck("clock", &clocks).Error)
	return clocks
}

// TestHeartbeatBatchReportAndRings checks that batched heartbeats behave like per-datasource ones: the
// first round inserts the rows of self and later rounds only refresh clock, the row of a datasource now
// owned by another engine cluster is not refreshed, and expired peers stay out of the rings.
func TestHeartbeatBatchReportAndRings(t *testing.T) {
	n, db := newHeartbeatTestNaming(t)
	now := time.Now().Unix()
	stale := now - 3600

	addEngineRows(t, db, hbTestPeer, hbTestEngine, now, 1, 2, HostDatasource)
	addEngineRows(t, db, hbTestDead, hbTestEngine, stale, 1, 2, HostDatasource)
	// Datasource 3 belongs to another engine cluster: the old row of self on it must not be refreshed.
	addEngineRows(t, db, hbTestSelf, hbTestEngine, stale, 3)

	require.NoError(t, n.heartbeat())
	require.NoError(t, n.heartbeat())

	for _, dsId := range []int64{1, 2, HostDatasource} {
		clocks := engineRowClock(t, db, hbTestSelf, dsId)
		require.Len(t, clocks, 1, "datasource %d should have exactly one row of self", dsId)
		require.GreaterOrEqual(t, clocks[0], now)
	}
	require.Equal(t, []int64{stale}, engineRowClock(t, db, hbTestSelf, 3))

	want := []string{hbTestSelf, hbTestPeer}
	require.Equal(t, want, DatasourceHashRing.Members("1"))
	require.Equal(t, want, DatasourceHashRing.Members("2"))
	require.Equal(t, want, DatasourceHashRing.Members(hbTestEngine))
}

// TestHeartbeatKeepsSelfWhenReadBackStale simulates a database so slow that heartbeats read back outside
// the active window: self, having reported in this round, must stay in its rings, otherwise no instance
// finds itself in a ring and the rules stop everywhere.
func TestHeartbeatKeepsSelfWhenReadBackStale(t *testing.T) {
	n, db := newHeartbeatTestNaming(t)
	now := time.Now().Unix()

	addEngineRows(t, db, hbTestPeer, hbTestEngine, now, 1, 2, HostDatasource)
	addEngineRows(t, db, hbTestSelf, hbTestEngine, now, 1, 2, HostDatasource)

	// Age the clock of self past the window right after the heartbeat UPDATE, as if a minute passed
	// between the write and the read.
	require.NoError(t, db.Callback().Update().After("gorm:update").Register("hb_test:age_self", func(tx *gorm.DB) {
		tx.Session(&gorm.Session{NewDB: true}).Exec("UPDATE alerting_engines SET clock = clock - 60 WHERE instance = ?", hbTestSelf)
	}))

	require.NoError(t, n.heartbeat())

	clocks := engineRowClock(t, db, hbTestSelf, 1)
	require.Len(t, clocks, 1)
	require.Less(t, clocks[0], time.Now().Unix()-activeWindowSec, "self heartbeat should read back stale in this test")

	want := []string{hbTestSelf, hbTestPeer}
	require.Equal(t, want, DatasourceHashRing.Members("1"))
	require.Equal(t, want, DatasourceHashRing.Members("2"))
	require.Equal(t, want, DatasourceHashRing.Members(hbTestEngine))
}
