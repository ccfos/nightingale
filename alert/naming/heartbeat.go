package naming

import (
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/alert/aconf"
	"github.com/ccfos/nightingale/v6/alert/astats"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/poster"

	"github.com/toolkits/pkg/logger"
)

type Naming struct {
	ctx             *ctx.Context
	heartbeatConfig aconf.HeartbeatConfig
	astats          *astats.Stats
}

func NewNaming(ctx *ctx.Context, heartbeat aconf.HeartbeatConfig, alertStats *astats.Stats) *Naming {
	naming := &Naming{
		ctx:             ctx,
		heartbeatConfig: heartbeat,
		astats:          alertStats,
	}
	naming.Heartbeats()
	return naming
}

// local servers
var localss map[int64]string
var localHostServers map[string]string

func (n *Naming) Heartbeats() error {
	localss = make(map[int64]string)
	localHostServers = make(map[string]string)
	if err := n.heartbeat(); err != nil {
		fmt.Println("failed to heartbeat:", err)
		return err
	}

	go n.loopHeartbeat()
	go n.loopDeleteInactiveInstances()
	return nil
}

func (n *Naming) loopDeleteInactiveInstances() {
	if !n.ctx.IsCenter {
		return
	}

	interval := time.Duration(10) * time.Minute
	for {
		time.Sleep(interval)
		n.DeleteInactiveInstances()
	}
}

func (n *Naming) DeleteInactiveInstances() {
	err := models.DB(n.ctx).Where("clock < ?", time.Now().Unix()-600).Delete(new(models.AlertingEngines)).Error
	if err != nil {
		logger.Errorf("delete inactive instances err:%v", err)
	}
}

func (n *Naming) loopHeartbeat() {
	interval := time.Duration(n.heartbeatConfig.Interval) * time.Millisecond
	for {
		time.Sleep(interval)
		if err := n.heartbeat(); err != nil {
			logger.Warning(err)
		}
	}
}

// activeWindowSec is how recent, in seconds, a heartbeat must be for its instance to count as alive.
const activeWindowSec = 30

// A round slower than slowHeartbeat is logged: much slower and the heartbeats instances read back
// of each other fall outside the active window.
const slowHeartbeat = activeWindowSec * time.Second / 3

func (n *Naming) heartbeat() error {
	start := time.Now()
	defer func() {
		cost := time.Since(start)
		n.astats.GaugeHeartbeatDuration.Set(cost.Seconds())
		if cost > slowHeartbeat {
			logger.Warningf("heartbeat took %s, approaching the %ds active window, check the latency of table alerting_engines", cost, activeWindowSec)
		}
	}()

	// 在页面上维护实例和集群的对应关系
	datasourceIds, err := models.GetDatasourceIdsByEngineName(n.ctx, n.heartbeatConfig.EngineName)
	if err != nil {
		return err
	}

	// With no datasource, report datasource_id=0 so the instance still shows in the engine list.
	// The HostDatasource row feeds the hash ring of host rules.
	reportIds := make([]int64, 0, len(datasourceIds)+2)
	reportIds = append(reportIds, datasourceIds...)
	if len(reportIds) == 0 {
		reportIds = append(reportIds, 0)
	}
	reportIds = append(reportIds, HostDatasource)
	reported := n.reportHeartbeats(reportIds)

	if len(datasourceIds) == 0 {
		DatasourceHashRing.Clear(n.heartbeatConfig.EngineName)
		for dsId := range localss {
			delete(localss, dsId)
		}
	}

	dsServers, hostServers, hostOk := n.activeServersOf(datasourceIds)

	var selfAdded []string
	newDatasource := make(map[int64]struct{})
	for _, dsId := range datasourceIds {
		newDatasource[dsId] = struct{}{}
		servers, ok := dsServers[dsId]
		if !ok {
			continue
		}

		key := fmt.Sprintf("%d", dsId)
		if _, ok := reported[dsId]; ok && n.ensureSelf(&servers) {
			selfAdded = append(selfAdded, key)
		}

		newss := strings.Join(servers, " ")
		oldss, exists := localss[dsId]
		if exists && oldss == newss {
			continue
		}

		RebuildConsistentHashRing(key, servers)
		localss[dsId] = newss
	}

	for dsId := range localss {
		if _, exists := newDatasource[dsId]; !exists {
			delete(localss, dsId)
			DatasourceHashRing.Del(fmt.Sprintf("%d", dsId))
		}
	}

	// host 告警使用的是 hash ring
	if _, ok := reported[HostDatasource]; ok && hostOk && n.ensureSelf(&hostServers) {
		selfAdded = append(selfAdded, n.heartbeatConfig.EngineName)
	}
	n.warnSelfAdded(selfAdded)
	if !hostOk {
		return nil
	}

	newss := strings.Join(hostServers, " ")
	oldss, exists := localHostServers[n.heartbeatConfig.EngineName]
	if exists && oldss == newss {
		return nil
	}

	RebuildConsistentHashRing(n.heartbeatConfig.EngineName, hostServers)
	localHostServers[n.heartbeatConfig.EngineName] = newss

	return nil
}

// reportHeartbeats reports the heartbeat of this instance on datasourceIds and returns the ones
// reported successfully. The center writes them in one batch; an edge calls the center per datasource.
func (n *Naming) reportHeartbeats(datasourceIds []int64) map[int64]struct{} {
	reported := make(map[int64]struct{}, len(datasourceIds))

	if n.ctx.IsCenter {
		err := models.AlertingEngineHeartbeatBatch(n.ctx, n.heartbeatConfig.Endpoint, n.heartbeatConfig.EngineName, datasourceIds)
		if err != nil {
			logger.Warningf("heartbeat with cluster %s datasources %v err:%v", n.heartbeatConfig.EngineName, datasourceIds, err)
			n.astats.CounterHeartbeatErrorTotal.WithLabelValues().Inc()
			return reported
		}
		for _, dsId := range datasourceIds {
			reported[dsId] = struct{}{}
		}
		return reported
	}

	for _, dsId := range datasourceIds {
		err := models.AlertingEngineHeartbeatWithCluster(n.ctx, n.heartbeatConfig.Endpoint, n.heartbeatConfig.EngineName, dsId)
		if err != nil {
			logger.Warningf("heartbeat with cluster %d err:%v", dsId, err)
			n.astats.CounterHeartbeatErrorTotal.WithLabelValues().Inc()
			continue
		}
		reported[dsId] = struct{}{}
	}
	return reported
}

// activeServersOf returns the alive instances of each datasource and of this engine cluster (for host
// rules), sorted and deduplicated. A datasource whose query failed is absent from dsServers, and hostOk
// is false when the engine cluster query failed; the caller keeps the existing ring in both cases.
// The center reads them all with one query; an edge calls the center per datasource.
func (n *Naming) activeServersOf(datasourceIds []int64) (dsServers map[int64][]string, hostServers []string, hostOk bool) {
	dsServers = make(map[int64][]string, len(datasourceIds))

	if !n.ctx.IsCenter {
		for _, dsId := range datasourceIds {
			servers, err := n.ActiveServers(dsId)
			if err != nil {
				logger.Warningf("heartbeat %d get active server err:%v", dsId, err)
				n.astats.CounterHeartbeatErrorTotal.WithLabelValues().Inc()
				continue
			}
			dsServers[dsId] = sortedUnique(servers)
		}

		servers, err := n.ActiveServersByEngineName()
		if err != nil {
			logger.Warningf("heartbeat %d get active server err:%v", HostDatasource, err)
			n.astats.CounterHeartbeatErrorTotal.WithLabelValues().Inc()
			return dsServers, nil, false
		}
		return dsServers, sortedUnique(servers), true
	}

	rows, err := models.AlertingEngineGetsAliveOfCluster(n.ctx, time.Now().Unix()-activeWindowSec, n.heartbeatConfig.EngineName, datasourceIds)
	if err != nil {
		logger.Warningf("heartbeat get active servers of cluster %s err:%v", n.heartbeatConfig.EngineName, err)
		n.astats.CounterHeartbeatErrorTotal.WithLabelValues().Inc()
		return dsServers, nil, false
	}

	for _, dsId := range datasourceIds {
		dsServers[dsId] = nil
	}
	for _, row := range rows {
		if servers, ok := dsServers[row.DatasourceId]; ok {
			dsServers[row.DatasourceId] = append(servers, row.Instance)
		}
		if row.EngineCluster == n.heartbeatConfig.EngineName {
			hostServers = append(hostServers, row.Instance)
		}
	}
	for dsId, servers := range dsServers {
		dsServers[dsId] = sortedUnique(servers)
	}
	return dsServers, sortedUnique(hostServers), true
}

// ensureSelf adds this instance to servers and reports whether it was missing. Call it only for the
// rings this instance reported to in this round: the instance is alive, but when the database is so
// slow that heartbeats read back outside the active window, no instance finds itself in the ring, IsHit
// is false everywhere and the rules of that ring stop on every instance. Keeping self in the ring trades
// that for rules possibly running on more than one instance.
func (n *Naming) ensureSelf(servers *[]string) bool {
	self := n.heartbeatConfig.Endpoint
	i, found := slices.BinarySearch(*servers, self)
	if found {
		return false
	}
	*servers = slices.Insert(*servers, i, self)
	return true
}

func (n *Naming) warnSelfAdded(rings []string) {
	if len(rings) == 0 {
		return
	}
	logger.Warningf("heartbeat of %s read back from table alerting_engines is older than %ds, keep it in hash rings %v; check the latency of the table",
		n.heartbeatConfig.Endpoint, activeWindowSec, rings)
}

func sortedUnique(servers []string) []string {
	sort.Strings(servers)
	return slices.Compact(servers)
}

func (n *Naming) ActiveServers(datasourceId int64) ([]string, error) {
	if datasourceId == -1 {
		return nil, fmt.Errorf("cluster is empty")
	}

	if !n.ctx.IsCenter {
		lst, err := poster.GetByUrls[[]string](n.ctx, "/v1/n9e/servers-active?dsid="+fmt.Sprintf("%d", datasourceId))
		return lst, err
	}

	// 30秒内有心跳，就认为是活的
	return models.AlertingEngineGetsInstances(n.ctx, "datasource_id = ? and clock > ?", datasourceId, time.Now().Unix()-30)
}

func (n *Naming) ActiveServersByEngineName() ([]string, error) {
	if !n.ctx.IsCenter {
		lst, err := poster.GetByUrls[[]string](n.ctx, "/v1/n9e/servers-active?engine_name="+n.heartbeatConfig.EngineName)
		return lst, err
	}

	// 30秒内有心跳，就认为是活的
	return models.AlertingEngineGetsInstances(n.ctx, "engine_cluster = ? and clock > ?", n.heartbeatConfig.EngineName, time.Now().Unix()-30)
}
