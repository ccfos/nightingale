package router

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/alicebob/miniredis/v2"
	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/prometheus/common/model"
	"github.com/redis/go-redis/v9"
	"github.com/stretchr/testify/require"
)

func TestTargetsAbnormalReportingMatchesScopedStats(t *testing.T) {
	r, rt, device := detailFixture(t)
	cache := miniredis.RunT(t)
	client := redis.NewClient(&redis.Options{Addr: cache.Addr()})
	t.Cleanup(func() { _ = client.Close() })
	rt.Redis = client
	now := time.Now().Unix()
	rt.TargetCache = &memsto.TargetCacheType{}
	rt.TargetCache.Set(map[string]*models.Target{
		"native-agent": {Ident: "native-agent", GroupIds: []int64{1}, BeatTime: now - 360},
		"hidden-agent": {Ident: "hidden-agent", GroupIds: []int64{2}, BeatTime: now - 360},
		"recent-agent": {Ident: "recent-agent", GroupIds: []int64{1}, BeatTime: now},
		device.Ident:   {Ident: device.Ident, GroupIds: []int64{1}, BeatTime: now},
	}, 4, now)
	require.NoError(t, rt.Ctx.DB.Create(&models.Target{Ident: "recent-agent"}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.TargetBusiGroup{TargetIdent: "recent-agent", GroupId: 1}).Error)
	rt.CollectionStatus.Query = func(_ context.Context, _ int64, _ string, at time.Time) (model.Value, error) {
		return model.Matrix{{
			Metric: model.Metric{
				model.MetricNameLabel:     "snmp_up",
				"collection_device_id":    model.LabelValue(device.ID),
				"collection_collector_id": model.LabelValue(device.CollectorID),
				"collection_revision":     model.LabelValue(device.DesiredRevision),
				"collection_mode":         "managed",
			},
			Values: []model.SamplePair{{Timestamp: model.TimeFromUnix(at.Unix()), Value: 0}},
		}}, nil
	}
	r.GET("/api/n9e/targets", rt.auth(), rt.user(), rt.targetGets)
	r.GET("/api/n9e/targets/stats", rt.auth(), rt.user(), rt.targetStats)

	read := func(path, user string, target interface{}) {
		t.Helper()
		w := collectionCall(r, "GET", path, nil, user)
		require.Equal(t, 200, w.Code, w.Body.String())
		require.NoError(t, json.Unmarshal(w.Body.Bytes(), target))
	}
	var stats struct {
		Dat struct {
			Count int
			Dead  int `json:"dead_count"`
		}
	}
	read("/api/n9e/targets/stats", "collection-reader", &stats)
	require.Equal(t, 3, stats.Dat.Count)
	require.Equal(t, 2, stats.Dat.Dead)

	var list struct {
		Dat struct {
			List  []models.Target
			Total int
		}
	}
	read("/api/n9e/targets?reporting=abnormal", "collection-reader", &list)
	require.Equal(t, stats.Dat.Dead, list.Dat.Total)
	idents := make([]string, 0, len(list.Dat.List))
	for _, target := range list.Dat.List {
		idents = append(idents, target.Ident)
	}
	require.ElementsMatch(t, []string{"native-agent", device.Ident}, idents)

	read("/api/n9e/targets?reporting=abnormal&query=recent-agent", "collection-reader", &list)
	require.Zero(t, list.Dat.Total)
	require.Empty(t, list.Dat.List)
	read("/api/n9e/targets?reporting=abnormal", "collection-outsider", &list)
	require.Zero(t, list.Dat.Total)
	require.Empty(t, list.Dat.List)

	rt.TargetCache = nil
	require.Equal(t, 503, collectionCall(r, "GET", "/api/n9e/targets?reporting=abnormal", nil, "collection-reader").Code)

	require.False(t, nativeReportingAbnormal(now-179, now))
	require.True(t, nativeReportingAbnormal(now-180, now))
	require.True(t, collectionReportingAbnormal("interrupted"))
	require.False(t, collectionReportingAbnormal("query_error"))
	require.False(t, collectionReportingAbnormal("partial"))
}
