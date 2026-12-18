package models

import (
	"fmt"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/poster"
)

type AlertingEngines struct {
	Id            int64  `json:"id" gorm:"primaryKey"`
	Instance      string `json:"instance"`
	EngineCluster string `json:"cluster" gorm:"engine_cluster"`
	DatasourceId  int64  `json:"datasource_id"`
	Clock         int64  `json:"clock"`
}

func (e *AlertingEngines) TableName() string {
	return "alerting_engines"
}

// UpdateCluster 页面上用户会给各个n9e-server分配要关联的目标集群是什么
func (e *AlertingEngines) UpdateDatasourceId(ctx *ctx.Context, id int64) error {
	count, err := Count(DB(ctx).Model(&AlertingEngines{}).Where("id<>? and instance=? and datasource_id=?", e.Id, e.Instance, id))
	if err != nil {
		return err
	}

	if count > 0 {
		return fmt.Errorf("instance %s and datasource_id %d already exists", e.Instance, id)
	}

	e.DatasourceId = id
	return DB(ctx).Model(e).Select("datasource_id").Updates(e).Error
}

func AlertingEngineAdd(ctx *ctx.Context, instance string, datasourceId int64) error {
	count, err := Count(DB(ctx).Model(&AlertingEngines{}).Where("instance=? and datasource_id=?", instance, datasourceId))
	if err != nil {
		return err
	}

	if count > 0 {
		return fmt.Errorf("instance %s and datasource_id %d already exists", instance, datasourceId)
	}

	err = DB(ctx).Create(&AlertingEngines{
		Instance:     instance,
		DatasourceId: datasourceId,
		Clock:        time.Now().Unix(),
	}).Error

	return err
}

func AlertingEngineDel(ctx *ctx.Context, ids []int64) error {
	if len(ids) == 0 {
		return nil
	}
	return DB(ctx).Where("id in ?", ids).Delete(new(AlertingEngines)).Error
}

func AlertingEngineGetDatasourceIds(ctx *ctx.Context, instance string) ([]int64, error) {
	var objs []AlertingEngines
	err := DB(ctx).Where("instance=?", instance).Find(&objs).Error
	if err != nil {
		return []int64{}, err
	}

	if len(objs) == 0 {
		return []int64{}, nil
	}
	var ids []int64
	for i := 0; i < len(objs); i++ {
		ids = append(ids, objs[i].DatasourceId)
	}

	return ids, nil
}

// AlertingEngineGets 拉取列表数据，用户要在页面上看到所有 n9e-server 实例列表，然后为其分配 cluster
func AlertingEngineGets(ctx *ctx.Context, where string, args ...interface{}) ([]*AlertingEngines, error) {
	var objs []*AlertingEngines
	var err error
	session := DB(ctx).Order("instance")
	if where == "" {
		err = session.Find(&objs).Error
	} else {
		err = session.Where(where, args...).Find(&objs).Error
	}
	return objs, err
}

func AlertingEngineGet(ctx *ctx.Context, where string, args ...interface{}) (*AlertingEngines, error) {
	lst, err := AlertingEngineGets(ctx, where, args...)
	if err != nil {
		return nil, err
	}

	if len(lst) == 0 {
		return nil, nil
	}

	return lst[0], nil
}

func AlertingEngineGetsClusters(ctx *ctx.Context, where string, args ...interface{}) ([]string, error) {
	var arr []string
	var err error
	session := DB(ctx).Model(new(AlertingEngines)).Where("engine_cluster != ''").Order("engine_cluster").Distinct("engine_cluster")
	if where == "" {
		err = session.Pluck("engine_cluster", &arr).Error
	} else {
		err = session.Where(where, args...).Pluck("engine_cluster", &arr).Error
	}
	return arr, err
}

func AlertingEngineGetsInstances(ctx *ctx.Context, where string, args ...interface{}) ([]string, error) {
	var arr []string
	var err error
	session := DB(ctx).Model(new(AlertingEngines)).Order("instance")
	if where == "" {
		err = session.Pluck("instance", &arr).Error
	} else {
		err = session.Where(where, args...).Pluck("instance", &arr).Error
	}
	return arr, err
}

// AlertingEngineGetsAlive 返回 clock > aliveSince 的全部心跳行（含 datasource_id 与
// engine_cluster），供调用方在内存里按 datasource / cluster 分桶。
//
// 存在的意义是替掉「每个 datasource 查一次库」：按 cate 匹配的告警规则可能命中几十个
// 数据源，逐个查就是几十条串行 SQL，而这张表本身只有「引擎实例 × 数据源」这么几行，
// 一次取回再分桶更划算。
func AlertingEngineGetsAlive(ctx *ctx.Context, aliveSince int64) ([]AlertingEngines, error) {
	var arr []AlertingEngines
	err := DB(ctx).Model(new(AlertingEngines)).Where("clock > ?", aliveSince).Order("instance").Find(&arr).Error
	return arr, err
}

// AlertingEngineGetsAliveOfCluster returns the rows with clock > aliveSince of the engine cluster cluster,
// plus those of datasourceIds whatever their engine cluster. The two sets use the same filters as
// ActiveServersByEngineName and ActiveServers.
func AlertingEngineGetsAliveOfCluster(ctx *ctx.Context, aliveSince int64, cluster string, datasourceIds []int64) ([]AlertingEngines, error) {
	session := DB(ctx).Model(new(AlertingEngines)).Select("instance", "engine_cluster", "datasource_id")
	if len(datasourceIds) == 0 {
		session = session.Where("clock > ? and engine_cluster = ?", aliveSince, cluster)
	} else {
		session = session.Where("clock > ? and (engine_cluster = ? or datasource_id in ?)", aliveSince, cluster, datasourceIds)
	}

	var arr []AlertingEngines
	err := session.Find(&arr).Error
	return arr, err
}

// AlertingEngineHeartbeatBatch refreshes the heartbeat of instance on all datasourceIds and inserts the
// missing rows. Center only; an edge reports through AlertingEngineHeartbeatWithCluster.
//
// The number of statements does not grow with the number of datasources: on a slow alerting_engines
// table, one statement or two per datasource push a round with many datasources past the active window.
//
// The UPDATE must filter on datasource_id: by instance and engine_cluster alone it would keep alive the
// rows of a datasource moved to another engine cluster, which would then put this instance into its
// ring, and the rules hashed to this instance would run nowhere.
func AlertingEngineHeartbeatBatch(ctx *ctx.Context, instance, cluster string, datasourceIds []int64) error {
	if len(datasourceIds) == 0 {
		return nil
	}

	var existing []int64
	err := DB(ctx).Model(new(AlertingEngines)).
		Where("instance = ? and engine_cluster = ? and datasource_id in ?", instance, cluster, datasourceIds).
		Distinct("datasource_id").Pluck("datasource_id", &existing).Error
	if err != nil {
		return err
	}

	now := time.Now().Unix()
	if len(existing) > 0 {
		err = DB(ctx).Model(new(AlertingEngines)).
			Where("instance = ? and engine_cluster = ? and datasource_id in ?", instance, cluster, existing).
			Update("clock", now).Error
		if err != nil {
			return err
		}
	}

	seen := make(map[int64]struct{}, len(datasourceIds))
	for _, id := range existing {
		seen[id] = struct{}{}
	}

	var missing []AlertingEngines
	for _, id := range datasourceIds {
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		missing = append(missing, AlertingEngines{
			Instance:      instance,
			EngineCluster: cluster,
			DatasourceId:  id,
			Clock:         now,
		})
	}

	if len(missing) == 0 {
		return nil
	}
	return DB(ctx).Create(&missing).Error
}

type HeartbeatInfo struct {
	Instance      string `json:"instance"`
	EngineCluster string `json:"engine_cluster"`
	DatasourceId  int64  `json:"datasource_id"`
}

func AlertingEngineHeartbeatWithCluster(ctx *ctx.Context, instance, cluster string, datasourceId int64) error {
	if !ctx.IsCenter {
		info := HeartbeatInfo{
			Instance:      instance,
			EngineCluster: cluster,
			DatasourceId:  datasourceId,
		}
		err := poster.PostByUrls(ctx, "/v1/n9e/server-heartbeat", info)
		return err
	}

	var total int64
	err := DB(ctx).Model(new(AlertingEngines)).Where("instance=? and engine_cluster = ? and datasource_id=?", instance, cluster, datasourceId).Count(&total).Error
	if err != nil {
		return err
	}

	if total == 0 {
		// insert
		err = DB(ctx).Create(&AlertingEngines{
			Instance:      instance,
			DatasourceId:  datasourceId,
			EngineCluster: cluster,
			Clock:         time.Now().Unix(),
		}).Error
	} else {
		// updates
		fields := map[string]interface{}{"clock": time.Now().Unix()}
		err = DB(ctx).Model(new(AlertingEngines)).Where("instance=? and engine_cluster = ? and datasource_id=?", instance, cluster, datasourceId).Updates(fields).Error
	}

	return err
}
