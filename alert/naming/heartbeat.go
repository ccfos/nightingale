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

// activeWindowSec 存活窗口：clock 在这么多秒以内的实例视为存活
const activeWindowSec = 30

// slowHeartbeat 一轮心跳超过它就打告警日志：再慢下去，实例读到的彼此心跳会超出存活窗口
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

	// 没有关联数据源时上报 datasource_id=0，实例仍会出现在引擎列表里；
	// HostDatasource 那一行供 host 告警的哈希环使用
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

// reportHeartbeats 上报本实例在 datasourceIds 上的心跳，返回上报成功的数据源。
// 中心直接批量写库；edge 仍逐个数据源调中心的心跳接口。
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

// activeServersOf 返回各数据源与本引擎集群（host 告警）的存活实例，均已排序去重。
// 查询失败的数据源不出现在 dsServers 里，hostOk 为 false 表示引擎集群的查询失败，调用方都保留原哈希环。
// 中心一条 SQL 取回再分桶，edge 仍逐个调中心的接口。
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

// ensureSelf 把本实例并入存活列表，列表变化时返回 true。只对本轮已上报成功的哈希环调用：
// 本实例此时必然存活，但库慢到读回的心跳已超出存活窗口时，各实例的哈希环都不含自己，
// IsHit 全部为 false，这个数据源的规则会在所有实例上停掉。并入自己后，最坏情况是规则在多个实例上重复执行。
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
