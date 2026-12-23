package eval

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"text/template"
	"time"

	"github.com/ccfos/nightingale/v6/alert/astats"
	"github.com/ccfos/nightingale/v6/alert/common"
	"github.com/ccfos/nightingale/v6/alert/process"
	"github.com/ccfos/nightingale/v6/dscache"
	dskittypes "github.com/ccfos/nightingale/v6/dskit/types"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/cronx"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/evallog"
	"github.com/ccfos/nightingale/v6/pkg/hash"
	"github.com/ccfos/nightingale/v6/pkg/parser"
	"github.com/ccfos/nightingale/v6/pkg/poster"
	promsdk "github.com/ccfos/nightingale/v6/pkg/prom"
	promql2 "github.com/ccfos/nightingale/v6/pkg/promql"
	"github.com/ccfos/nightingale/v6/pkg/tplx"
	"github.com/ccfos/nightingale/v6/pkg/unit"
	"github.com/ccfos/nightingale/v6/prom"
	"github.com/prometheus/common/model"

	"github.com/robfig/cron/v3"
	"github.com/toolkits/pkg/logger"
	"github.com/toolkits/pkg/str"
)

type AlertRuleWorker struct {
	DatasourceId int64
	Quit         chan struct{}
	Inhibit      bool

	Rule *models.AlertRule

	Processor *process.Processor

	PromClients *prom.PromClientMap
	Ctx         *ctx.Context

	Scheduler *cron.Cron

	HostAndDeviceIdentCache sync.Map

	LastSeriesStore map[uint64]models.DataResp

	// EvalRec 当前评估周期的执行记录，每轮 Eval 开始时重建；
	// evallog 未启用时为 nil，所有写入方法对 nil 安全
	EvalRec *evallog.EvalRecord

	DeviceIdentHook func(arw *AlertRuleWorker, paramQuery models.ParamQuery) ([]string, error)
}

const (
	GET_RULE_CONFIG = "get_rule_config"
	GET_Processor   = "get_Processor"
	CHECK_QUERY     = "check_query_config"
	GET_CLIENT      = "get_client"
	QUERY_DATA      = "query_data"
	EXEC_TEMPLATE   = "exec_template"
)

const (
	JoinMark = "@@"
)

type JoinType string

const (
	Left  JoinType = "left"
	Right JoinType = "right"
	Inner JoinType = "inner"
)

func NewAlertRuleWorker(rule *models.AlertRule, datasourceId int64, Processor *process.Processor, promClients *prom.PromClientMap, ctx *ctx.Context) *AlertRuleWorker {
	arw := &AlertRuleWorker{
		DatasourceId: datasourceId,
		Quit:         make(chan struct{}),
		Rule:         rule,
		Processor:    Processor,

		PromClients:             promClients,
		Ctx:                     ctx,
		HostAndDeviceIdentCache: sync.Map{},
		DeviceIdentHook: func(arw *AlertRuleWorker, paramQuery models.ParamQuery) ([]string, error) {
			return nil, nil
		},
		LastSeriesStore: make(map[uint64]models.DataResp),
	}

	interval := rule.PromEvalInterval
	if interval <= 0 {
		interval = 10
	}

	if rule.CronPattern == "" {
		rule.CronPattern = fmt.Sprintf("@every %ds", interval)
	}

	arw.Scheduler = cron.New(cron.WithSeconds(), cron.WithChain(
		cron.SkipIfStillRunning(cron.DefaultLogger),
		cronx.Recover(fmt.Sprintf("alert_eval_%d datasource_%d", rule.Id, datasourceId)),
	))

	// Validate first: AddFunc can panic (not just fail) on some malformed patterns.
	cronPattern := rule.CronPattern
	if err := models.ValidateCronPattern(cronPattern); err != nil {
		logger.Errorf("alert_eval_%d datasource_%d %v, fallback to @every 60s", arw.Rule.Id, arw.DatasourceId, err)

		// Keep the rule evaluating instead of leaving a zero Entry (nil Schedule) behind.
		cronPattern = "@every 60s"
	}

	entryID, err := arw.Scheduler.AddFunc(cronPattern, func() {
		arw.Eval()
	})
	if err != nil {
		logger.Errorf("alert_eval_%d datasource_%d add cron pattern:%q error: %v", arw.Rule.Id, arw.DatasourceId, cronPattern, err)
	}

	Processor.ScheduleEntry = arw.Scheduler.Entry(entryID)

	Processor.PromEvalInterval = getPromEvalInterval(Processor.ScheduleEntry.Schedule)
	return arw
}

func getPromEvalInterval(schedule cron.Schedule) int {
	if schedule == nil {
		return 0
	}

	now := time.Now()
	next1 := schedule.Next(now)
	next2 := schedule.Next(next1)
	return int(next2.Sub(next1).Seconds())
}

func (arw *AlertRuleWorker) Key() string {
	return common.RuleKey(arw.DatasourceId, arw.Rule.Id)
}

func (arw *AlertRuleWorker) Hash() string {
	return str.MD5(fmt.Sprintf("%d_%s_%s_%d",
		arw.Rule.Id,
		arw.Rule.CronPattern,
		arw.Rule.RuleConfig,
		arw.DatasourceId,
	))
}

func (arw *AlertRuleWorker) Prepare() {
	arw.Processor.RecoverAlertCurEventFromDb()
}

func (arw *AlertRuleWorker) Start() {
	arw.Scheduler.Start()
}

func (arw *AlertRuleWorker) Eval() {
	begin := time.Now()
	var message string

	// 评估执行记录：本周期查询现场 + 判定结果 + 事件漏斗，落盘供事后排障
	rec := evallog.NewRecord(arw.Rule.Id, arw.DatasourceId, begin.UnixMilli())
	arw.EvalRec = rec
	if arw.Processor != nil {
		arw.Processor.EvalRec = rec
	}

	defer func() {
		rec.Finish(time.Since(begin).Milliseconds())
		if rec != nil && !evallog.Push(rec) {
			// evallog 启用时本轮的现场日志已被降级为 debug，记录又没能入队（队列满等），
			// 就会两头落空。这里把现场摘要回退打到 info，保证任何情况下都留得下排障依据。
			LogEvalRecordFallback(rec)
		}
		// 记录已交给异步写入协程，本周期之外（如外部事件推送路径）再往里追加轨迹，
		// 既写不进已落盘的记录，又与序列化构成竞态，因此这里断开引用
		arw.EvalRec = nil
		if arw.Processor != nil {
			arw.Processor.EvalRec = nil
		}
		if len(message) == 0 {
			logger.Infof("alert_eval_%d datasource_%d finished, duration:%v", arw.Rule.Id, arw.DatasourceId, time.Since(begin))
		} else {
			logger.Warningf("alert_eval_%d datasource_%d finished, duration:%v, message:%s", arw.Rule.Id, arw.DatasourceId, time.Since(begin), message)
		}
	}()

	if arw.Processor.PromEvalInterval == 0 {
		arw.Processor.PromEvalInterval = getPromEvalInterval(arw.Processor.ScheduleEntry.Schedule)
	}

	cachedRule := arw.Rule
	if cachedRule == nil {
		message = "rule not found"
		return
	}
	arw.Processor.Stats.CounterRuleEval.WithLabelValues().Inc()
	arw.HostAndDeviceIdentCache = sync.Map{}

	typ := cachedRule.GetRuleType()
	var (
		anomalyPoints []models.AnomalyPoint
		recoverPoints []models.AnomalyPoint
		err           error
	)

	switch typ {
	case models.PROMETHEUS:
		anomalyPoints, err = arw.GetPromAnomalyPoint(cachedRule.RuleConfig)
	case models.HOST:
		anomalyPoints, err = arw.GetHostAnomalyPoint(cachedRule.RuleConfig)
	case models.LOKI:
		anomalyPoints, err = arw.GetPromAnomalyPoint(cachedRule.RuleConfig)
	default:
		anomalyPoints, recoverPoints, err = arw.GetAnomalyPoint(cachedRule, arw.Processor.DatasourceId())
	}

	if err != nil {
		rec.SetError(err)
		message = fmt.Sprintf("failed to get anomaly points: %v", err)
		return
	}

	if arw.Processor == nil {
		message = "processor is nil"
		return
	}

	EvalLogAnomalies(rec, anomalyPoints, false)
	EvalLogAnomalies(rec, recoverPoints, true)

	// 恢复不做抑制合并：每个 recover point 各自独立恢复。
	// RecoverSingle 内部以 p.fires 是否存在为闸门，从未 fire 的档位自动 no-op，
	// 因此 fire/recover 天然对称（fire 几条就 recover 几条），也不会误删其他档位的已 fire 状态。
	now := time.Now().Unix()
	for _, point := range recoverPoints {
		str := fmt.Sprintf("%v", point.Value)
		arw.Processor.RecoverSingle(true, process.Hash(cachedRule.Id, arw.Processor.DatasourceId(), point), now, &str)
	}

	arw.Processor.Handle(anomalyPoints, "inner", arw.Inhibit)
}

func (arw *AlertRuleWorker) Stop() {
	logger.Infof("alert_eval_%d datasource_%d stopped", arw.Rule.Id, arw.DatasourceId)
	close(arw.Quit)
	c := arw.Scheduler.Stop()
	<-c.Done()

}

func (arw *AlertRuleWorker) GetPromAnomalyPoint(ruleConfig string) ([]models.AnomalyPoint, error) {
	var lst []models.AnomalyPoint
	start := time.Now()
	defer func() {
		arw.Processor.Stats.GaugeRuleEvalDuration.WithLabelValues(fmt.Sprintf("%v", arw.Rule.Id), fmt.Sprintf("%v", arw.Processor.DatasourceId())).Set(float64(time.Since(start).Milliseconds()))
	}()

	var rule *models.PromRuleConfig
	if err := json.Unmarshal([]byte(ruleConfig), &rule); err != nil {
		logger.Errorf("alert_eval_%d datasource_%d rule_config:%s, error:%v", arw.Rule.Id, arw.DatasourceId, ruleConfig, err)
		arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), GET_RULE_CONFIG, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
		arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
			fmt.Sprintf("%v", arw.Rule.Id),
			fmt.Sprintf("%v", arw.Processor.DatasourceId()),
			"",
		).Set(0)
		return lst, err
	}

	if rule == nil {
		logger.Errorf("alert_eval_%d datasource_%d rule_config:%s, error:rule is nil", arw.Rule.Id, arw.DatasourceId, ruleConfig)
		arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), GET_RULE_CONFIG, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
		arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
			fmt.Sprintf("%v", arw.Rule.Id),
			fmt.Sprintf("%v", arw.Processor.DatasourceId()),
			"",
		).Set(0)
		return lst, errors.New("rule is nil")
	}

	arw.Inhibit = rule.Inhibit
	for i, query := range rule.Queries {
		readerClient := arw.PromClients.GetCli(arw.DatasourceId)

		if readerClient == nil {
			logger.Warningf("alert_eval_%d datasource_%d error reader client is nil", arw.Rule.Id, arw.DatasourceId)
			arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), GET_CLIENT, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
			arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
				fmt.Sprintf("%v", arw.Rule.Id),
				fmt.Sprintf("%v", arw.Processor.DatasourceId()),
				fmt.Sprintf("%v", i),
			).Set(-2)
			continue
		}

		if query.VarEnabled && strings.Contains(query.PromQl, "$") {
			var (
				anomalyPoints []models.AnomalyPoint
				varWarns      []string
				varErr        error
			)
			varQueryStart := time.Now()
			if hasLabelLossAggregator(query) || notExactMatch(query) {
				// 若有聚合函数或非精确匹配则需要先填充变量然后查询，这个方式效率较低
				anomalyPoints, varWarns, varErr = arw.varFillingBeforeQuery(query, readerClient)
				arw.Processor.Stats.CounterVarFillingQuery.WithLabelValues(
					fmt.Sprintf("%v", arw.Rule.Id),
					fmt.Sprintf("%v", arw.Processor.DatasourceId()),
					fmt.Sprintf("%v", i),
					"BeforeQuery",
				).Inc()
			} else {
				// 先查询再过滤变量，效率较高，但无法处理有聚合函数的情况
				anomalyPoints, varErr = arw.VarFillingAfterQuery(query, readerClient)
				arw.Processor.Stats.CounterVarFillingQuery.WithLabelValues(
					fmt.Sprintf("%v", arw.Rule.Id),
					fmt.Sprintf("%v", arw.Processor.DatasourceId()),
					fmt.Sprintf("%v", i),
					"AfterQuery",
				).Inc()
			}

			if varErr != nil {
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), QUERY_DATA, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
				if arw.EvalRec != nil {
					arw.EvalRec.AddQuery(evallog.QueryRecord{
						Ref:        fmt.Sprintf("%d", i),
						Query:      query.PromQl,
						DurationMs: time.Since(varQueryStart).Milliseconds(),
						Error:      varErr.Error(),
						VarQuery:   true,
					})
				}
				return lst, varErr
			}

			if arw.EvalRec != nil {
				// 变量填充会展开成 N 个子查询，记录聚合现场：原始 promql + 命中的异常点采样
				samples, total := EvalLogSamplesFromPoints(anomalyPoints)
				arw.EvalRec.AddQuery(evallog.QueryRecord{
					Ref:         fmt.Sprintf("%d", i),
					Query:       query.PromQl,
					DurationMs:  time.Since(varQueryStart).Milliseconds(),
					SeriesTotal: total,
					Series:      samples,
					Warnings:    varWarns,
					VarQuery:    true,
				})
			}

			lst = append(lst, anomalyPoints...)
		} else {
			// 无变量
			promql := strings.TrimSpace(query.PromQl)
			if promql == "" {
				logger.Warningf("alert_eval_%d datasource_%d promql is blank", arw.Rule.Id, arw.DatasourceId)
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), CHECK_QUERY, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
				continue
			}

			if arw.PromClients.IsNil(arw.DatasourceId) {
				logger.Warningf("alert_eval_%d datasource_%d error reader client is nil", arw.Rule.Id, arw.DatasourceId)
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), GET_CLIENT, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
				continue
			}

			var warnings promsdk.Warnings
			arw.Processor.Stats.CounterQueryDataTotal.WithLabelValues(fmt.Sprintf("%d", arw.DatasourceId), fmt.Sprintf("%d", arw.Rule.Id)).Inc()
			queryStart := time.Now()
			value, warnings, err := readerClient.Query(context.Background(), promql, time.Now())
			if err != nil {
				logger.Errorf("alert_eval_%d datasource_%d promql:%s, error:%v", arw.Rule.Id, arw.DatasourceId, promql, err)
				arw.Processor.Stats.CounterQueryDataErrorTotal.WithLabelValues(fmt.Sprintf("%d", arw.DatasourceId)).Inc()
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), QUERY_DATA, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
				arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
					fmt.Sprintf("%v", arw.Rule.Id),
					fmt.Sprintf("%v", arw.Processor.DatasourceId()),
					fmt.Sprintf("%v", i),
				).Set(-1)
				if arw.EvalRec != nil {
					arw.EvalRec.AddQuery(evallog.QueryRecord{
						Ref:        fmt.Sprintf("%d", i),
						Query:      promql,
						DurationMs: time.Since(queryStart).Milliseconds(),
						Error:      err.Error(),
					})
				}
				return lst, err
			}

			if len(warnings) > 0 {
				logger.Errorf("alert_eval_%d datasource_%d promql:%s, warnings:%v", arw.Rule.Id, arw.DatasourceId, promql, warnings)
				arw.Processor.Stats.CounterQueryDataErrorTotal.WithLabelValues(fmt.Sprintf("%d", arw.DatasourceId)).Inc()
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), QUERY_DATA, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
			}

			if arw.EvalRec != nil {
				samples, total := EvalLogSamplesFromValue(value)
				arw.EvalRec.AddQuery(evallog.QueryRecord{
					Ref:         fmt.Sprintf("%d", i),
					Query:       promql,
					DurationMs:  time.Since(queryStart).Milliseconds(),
					Warnings:    warnings,
					SeriesTotal: total,
					Series:      samples,
				})
			}

			// 完整现场已由 evallog 结构化落盘时降为 debug；evallog 关闭时保持 info 供日志 grep 兜底
			if arw.EvalRec != nil {
				logger.Debugf("alert_eval_%d datasource_%d query:%+v, value:%v", arw.Rule.Id, arw.DatasourceId, query, value)
			} else {
				logger.Infof("alert_eval_%d datasource_%d query:%+v, value:%v", arw.Rule.Id, arw.DatasourceId, query, value)
			}
			points := models.ConvertAnomalyPoints(value)
			arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
				fmt.Sprintf("%v", arw.Rule.Id),
				fmt.Sprintf("%v", arw.Processor.DatasourceId()),
				fmt.Sprintf("%v", i),
			).Set(float64(len(points)))

			for i := 0; i < len(points); i++ {
				points[i].Severity = query.Severity
				points[i].Query = promql
				points[i].ValuesUnit = map[string]unit.FormattedValue{
					"v": unit.ValueFormatter(query.Unit, 2, points[i].Value),
				}
			}

			lst = append(lst, points...)
		}

		arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
			fmt.Sprintf("%v", arw.Rule.Id),
			fmt.Sprintf("%v", arw.Processor.DatasourceId()),
			fmt.Sprintf("%v", i),
		).Set(float64(len(lst)))
	}

	return lst, nil
}

type sample struct {
	Metric    model.Metric      `json:"metric"`
	Value     model.SampleValue `json:"value"`
	Timestamp model.Time
}

// VarFillingAfterQuery 填充变量，先查询再填充变量
// 公式: mem_used_percent{host="$host"} > $val 其中 $host 为参数变量，$val 为值变量
// 实现步骤:
// 依次遍历参数配置节点，保证同一参数变量的子筛选可以覆盖上一层筛选
// 每个节点先查询无参数的 query, 即 mem_used_percent{} > curVal, 得到满足值变量的所有结果
// 结果中有满足本节点参数变量的值，加入异常点列表
// 参数变量的值不满足的组合，需要覆盖上层筛选中产生的异常点
func (arw *AlertRuleWorker) VarFillingAfterQuery(query models.PromQuery, readerClient promsdk.API) ([]models.AnomalyPoint, error) {
	varToLabel := ExtractVarMapping(query.PromQl)
	fullQuery := removeVal(query.PromQl)
	// 存储所有的异常点，key 为参数变量的组合，可以实现子筛选对上一层筛选的覆盖
	anomalyPointsMap := make(map[string]models.AnomalyPoint)
	// 统一变量配置格式
	VarConfigForCalc := &models.ChildVarConfig{
		ParamVal:        make([]map[string]models.ParamQuery, 1),
		ChildVarConfigs: query.VarConfig.ChildVarConfigs,
	}
	VarConfigForCalc.ParamVal[0] = make(map[string]models.ParamQuery)
	for _, p := range query.VarConfig.ParamVal {
		VarConfigForCalc.ParamVal[0][p.Name] = models.ParamQuery{
			ParamType: p.ParamType,
			Query:     p.Query,
		}
	}
	// 使用一个统一的参数变量顺序
	var ParamKeys []string
	for val, valQuery := range VarConfigForCalc.ParamVal[0] {
		if valQuery.ParamType == "threshold" {
			continue
		}
		ParamKeys = append(ParamKeys, val)
	}
	sort.Slice(ParamKeys, func(i, j int) bool {
		return ParamKeys[i] < ParamKeys[j]
	})
	// 遍历变量配置链表
	curNode := VarConfigForCalc
	for curNode != nil {
		for _, param := range curNode.ParamVal {
			// curQuery 当前节点的无参数 query，用于时序库查询
			curQuery := fullQuery
			// realQuery 当前节点产生异常点的 query，用于告警展示
			realQuery := query.PromQl
			// 取出阈值变量
			valMap := make(map[string]string)
			for val, valQuery := range param {
				if valQuery.ParamType == "threshold" {
					valMap[val] = getString(valQuery.Query)
				}
			}
			// 替换值变量
			for key, val := range valMap {
				curQuery = strings.Replace(curQuery, fmt.Sprintf("$%s", key), val, -1)
				realQuery = strings.Replace(realQuery, fmt.Sprintf("$%s", key), val, -1)
			}
			// 得到满足值变量的所有结果
			arw.Processor.Stats.CounterQueryDataTotal.WithLabelValues(fmt.Sprintf("%d", arw.DatasourceId), fmt.Sprintf("%d", arw.Rule.Id)).Inc()
			value, _, err := readerClient.Query(context.Background(), curQuery, time.Now())
			if err != nil {
				logger.Errorf("alert_eval_%d datasource_%d promql:%s, error:%v", arw.Rule.Id, arw.DatasourceId, curQuery, err)
				arw.Processor.Stats.CounterQueryDataErrorTotal.WithLabelValues(fmt.Sprintf("%d", arw.DatasourceId)).Inc()
				// 查询失败不能当成"无数据"，否则会误发恢复，或让子筛选覆盖不到上层的异常点
				return nil, fmt.Errorf("promql:%s query error: %w", curQuery, err)
			}
			seqVals := getSamples(value)
			// 得到参数变量的所有组合
			paramPermutation, err := arw.getParamPermutation(param, ParamKeys, varToLabel, query.PromQl, readerClient)
			if err != nil {
				logger.Errorf("alert_eval_%d datasource_%d paramPermutation error:%v", arw.Rule.Id, arw.DatasourceId, err)
				if errors.Is(err, errParamValueFetch) {
					return nil, err
				}
				continue
			}
			// 判断哪些参数值符合条件
			for i := range seqVals {
				curRealQuery := realQuery
				var cur []string
				for _, paramKey := range ParamKeys {
					val := string(seqVals[i].Metric[model.LabelName(varToLabel[paramKey])])
					cur = append(cur, val)
					curRealQuery = fillVar(curRealQuery, paramKey, val)
				}

				if _, ok := paramPermutation[strings.Join(cur, JoinMark)]; ok {
					anomalyPointsMap[strings.Join(cur, JoinMark)] = models.AnomalyPoint{
						Key:       seqVals[i].Metric.String(),
						Timestamp: seqVals[i].Timestamp.Unix(),
						Value:     float64(seqVals[i].Value),
						Labels:    seqVals[i].Metric,
						Severity:  query.Severity,
						Query:     curRealQuery,
					}
					// 生成异常点后，删除该参数组合
					delete(paramPermutation, strings.Join(cur, JoinMark))
				}
			}

			// 剩余的参数组合为本层筛选不产生异常点的组合，需要覆盖上层筛选中产生的异常点
			for k, _ := range paramPermutation {
				delete(anomalyPointsMap, k)
			}
		}
		curNode = curNode.ChildVarConfigs
	}

	anomalyPoints := make([]models.AnomalyPoint, 0)
	for _, point := range anomalyPointsMap {
		anomalyPoints = append(anomalyPoints, point)
	}
	return anomalyPoints, nil
}

// getSamples 获取查询结果的所有样本，并转化为统一的格式
func getSamples(value model.Value) []sample {
	var seqVals []sample
	switch value.Type() {
	case model.ValVector:
		items, ok := value.(model.Vector)
		if !ok {
			break
		}
		for i := range items {
			seqVals = append(seqVals, sample{
				Metric:    items[i].Metric,
				Value:     items[i].Value,
				Timestamp: items[i].Timestamp,
			})
		}
	case model.ValMatrix:
		items, ok := value.(model.Matrix)
		if !ok {
			break
		}
		for i := range items {
			last := items[i].Values[len(items[i].Values)-1]
			seqVals = append(seqVals, sample{
				Metric:    items[i].Metric,
				Value:     last.Value,
				Timestamp: last.Timestamp,
			})
		}
	default:
	}
	return seqVals
}

// removeVal 去除 promql 中的参数变量
// mem{test1=\"$test1\",test2=\"test2\"} > $val1 and mem{test3=\"test3\",test4=\"$test4\"} > $val2
// ==> mem{test2=\"test2\"} > $val1 and mem{test3=\"test3\"} > $val2
func removeVal(promql string) string {
	sb := strings.Builder{}
	n := len(promql)
	start := false
	lastIdx := 0
	curIdx := 0
	isVar := false
	for curIdx < n {
		if !start {
			if promql[curIdx] == '{' {
				start = true
				lastIdx = curIdx
			}
			sb.WriteRune(rune(promql[curIdx]))
		} else {
			if promql[curIdx] == '$' {
				isVar = true
			}
			if promql[curIdx] == ',' || promql[curIdx] == '}' {
				if !isVar {
					if sb.String()[sb.Len()-1] == '{' {
						lastIdx++
					}
					sb.WriteString(promql[lastIdx:curIdx])
				}
				isVar = false
				if promql[curIdx] == '}' {
					start = false
					sb.WriteRune(rune(promql[curIdx]))
				}
				lastIdx = curIdx
			}
		}
		curIdx++
	}

	return sb.String()
}

// errParamValueFetch 表示参数变量取值失败（如请求中心/DB 出错），区别于筛选结果为空。
// 取值失败时本轮评估必须中止，否则会被当成"无异常点"而误发恢复，或让子筛选失效。
var errParamValueFetch = errors.New("fail to fetch param values")

// 获取参数变量的所有组合
func (arw *AlertRuleWorker) getParamPermutation(paramVal map[string]models.ParamQuery, paramKeys []string, varToLabel map[string]string, originPromql string, readerClient promsdk.API) (map[string]struct{}, error) {

	// 参数变量查询，得到参数变量值
	paramMap := make(map[string][]string)
	for _, paramKey := range paramKeys {
		var params []string
		paramQuery, ok := paramVal[paramKey]
		if !ok {
			return nil, fmt.Errorf("param key not found: %s", paramKey)
		}
		switch paramQuery.ParamType {
		case "host":
			hostIdents, err := arw.getHostIdents(paramQuery)
			if err != nil {
				logger.Errorf("alert_eval_%d datasource_%d fail to get host idents, error:%v", arw.Rule.Id, arw.DatasourceId, err)
				if errors.Is(err, errParamValueFetch) {
					return nil, fmt.Errorf("param key %s: %w", paramKey, err)
				}
				// 筛选条件本身有问题（解析失败、无法编译），每轮结果都一样：与改动前一样跳过这个节点
				break
			}
			params = hostIdents
		case "device":
			deviceIdents, err := arw.getDeviceIdents(paramQuery)
			if err != nil {
				logger.Errorf("alert_eval_%d datasource_%d fail to get device idents, error:%v", arw.Rule.Id, arw.DatasourceId, err)
				return nil, fmt.Errorf("%w: param key %s: %v", errParamValueFetch, paramKey, err)
			}
			params = deviceIdents
		case "enum":
			q, _ := json.Marshal(paramQuery.Query)
			var query []string
			err := json.Unmarshal(q, &query)
			if err != nil {
				logger.Errorf("alert_eval_%d datasource_%d query:%s fail to unmarshalling into string slice, error:%v", arw.Rule.Id, arw.DatasourceId, paramQuery.Query, err)
			}
			if len(query) == 0 {
				paramsKeyAllLabel, err := getParamKeyAllLabel(varToLabel[paramKey], originPromql, readerClient, arw.DatasourceId, arw.Rule.Id, arw.Processor.Stats)
				if err != nil {
					logger.Errorf("alert_eval_%d datasource_%d fail to getParamKeyAllLabel, error:%v query:%s", arw.Rule.Id, arw.DatasourceId, err, paramQuery.Query)
					if errors.Is(err, errParamValueFetch) {
						return nil, err
					}
				}
				params = paramsKeyAllLabel
			} else {
				params = query
			}
		default:
			return nil, fmt.Errorf("unknown param type: %s", paramQuery.ParamType)
		}

		if len(params) == 0 {
			return nil, fmt.Errorf("param key: %s, params is empty", paramKey)
		}

		logger.Infof("alert_eval_%d datasource_%d paramKey: %s, params: %v", arw.Rule.Id, arw.DatasourceId, paramKey, params)
		paramMap[paramKey] = params
	}

	// 得到以 paramKeys 为顺序的所有参数组合
	permutation := mapPermutation(paramKeys, paramMap)

	res := make(map[string]struct{})
	for i := range permutation {
		res[strings.Join(permutation[i], JoinMark)] = struct{}{}
	}

	return res, nil
}

func getParamKeyAllLabel(paramKey string, promql string, client promsdk.API, dsId int64, rid int64, stats *astats.Stats) ([]string, error) {
	labels, metricName, err := promql2.GetLabelsAndMetricNameWithReplace(promql, "$")
	if err != nil {
		return nil, fmt.Errorf("promql:%s, get labels error:%v", promql, err)
	}
	labelstrs := make([]string, 0)
	for _, label := range labels {
		if strings.HasPrefix(label.Value, "$") {
			continue
		}
		labelstrs = append(labelstrs, label.Name+label.Op+label.Value)
	}
	pr := metricName + "{" + strings.Join(labelstrs, ",") + "}"

	stats.CounterQueryDataTotal.WithLabelValues(fmt.Sprintf("%d", dsId), fmt.Sprintf("%d", rid)).Inc()
	value, _, err := client.Query(context.Background(), pr, time.Now())
	if err != nil {
		if isInvalidQueryErr(err) {
			// 查询本身被数据源拒绝，每轮结果都一样：与改动前一样跳过这个节点
			return nil, fmt.Errorf("promql: %s query error: %w", pr, err)
		}
		return nil, fmt.Errorf("%w: promql: %s query error: %v", errParamValueFetch, pr, err)
	}
	labelValuesMap := make(map[string]struct{})

	switch value.Type() {
	case model.ValVector:
		vector := value.(model.Vector)
		for _, sample := range vector {
			for labelName, labelValue := range sample.Metric {
				// 只处理ParamKeys中指定的label
				if string(labelName) == paramKey {
					labelValuesMap[string(labelValue)] = struct{}{}
				}
			}
		}
	case model.ValMatrix:
		matrix := value.(model.Matrix)
		for _, series := range matrix {
			for labelName, labelValue := range series.Metric {
				// 只处理ParamKeys中指定的label
				if string(labelName) == paramKey {
					labelValuesMap[string(labelValue)] = struct{}{}
				}
			}
		}
	}

	result := make([]string, 0)
	for labelValue, _ := range labelValuesMap {
		result = append(result, labelValue)
	}

	return result, nil
}

func (arw *AlertRuleWorker) getHostIdents(paramQuery models.ParamQuery) ([]string, error) {
	var params []string
	q, _ := json.Marshal(paramQuery.Query)

	cacheKey := "Host_" + string(q)
	value, hit := arw.HostAndDeviceIdentCache.Load(cacheKey)
	if idents, ok := value.([]string); hit && ok {
		params = idents
		return params, nil
	}

	var queries []models.HostQuery
	err := json.Unmarshal(q, &queries)
	if err != nil {
		return nil, err
	}

	if !arw.Ctx.IsCenter && arw.Processor != nil && arw.Processor.TargetCache != nil {
		// edge 用本地 TargetCache 过滤，不再每轮请求中心，避免网络抖动导致取不到主机列表。
		// TargetCache 启动时首次同步失败会直接退出，这里拿到的总是一份完整列表。
		lst, err := models.FilterTargetsByHostQueries(arw.Processor.TargetCache.GetAll(), queries)
		if err != nil {
			return nil, err
		}
		for i := range lst {
			params = append(params, lst[i].Ident)
		}
	} else if !arw.Ctx.IsCenter {
		lst, err := poster.PostByUrlsWithResp[[]*models.Target](arw.Ctx, "/v1/n9e/targets-of-host-query", queries)
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errParamValueFetch, err)
		}
		for i := range lst {
			params = append(params, lst[i].Ident)
		}
	} else {
		hostsQuery := models.GetHostsQuery(queries)
		session := models.TargetFilterQueryBuild(arw.Ctx, hostsQuery, 0, 0)
		var lst []*models.Target
		err = session.Find(&lst).Error
		if err != nil {
			return nil, fmt.Errorf("%w: %v", errParamValueFetch, err)
		}
		for i := range lst {
			params = append(params, lst[i].Ident)
		}
	}

	arw.HostAndDeviceIdentCache.Store(cacheKey, params)
	return params, nil
}

func (arw *AlertRuleWorker) getDeviceIdents(paramQuery models.ParamQuery) ([]string, error) {
	return arw.DeviceIdentHook(arw, paramQuery)
}

// 生成所有排列组合
func mapPermutation(paramKeys []string, paraMap map[string][]string) [][]string {
	var result [][]string
	current := make([]string, len(paramKeys))
	combine(paramKeys, paraMap, 0, current, &result)
	return result
}

// 递归生成所有排列组合
func combine(paramKeys []string, paraMap map[string][]string, index int, current []string, result *[][]string) {
	// 当到达最后一个 key 时，存储当前的组合
	if index == len(paramKeys) {
		combination := make([]string, len(current))
		copy(combination, current)
		*result = append(*result, combination)
		return
	}

	// 获取当前 key 对应的 value 列表
	key := paramKeys[index]
	valueList := paraMap[key]

	// 遍历每个 value，并递归生成下一个 key 的组合
	for _, value := range valueList {
		current[index] = value
		combine(paramKeys, paraMap, index+1, current, result)
	}
}

func (arw *AlertRuleWorker) GetHostAnomalyPoint(ruleConfig string) ([]models.AnomalyPoint, error) {
	var lst []models.AnomalyPoint
	start := time.Now()
	defer func() {
		arw.Processor.Stats.GaugeRuleEvalDuration.WithLabelValues(fmt.Sprintf("%v", arw.Rule.Id), fmt.Sprintf("%v", arw.Processor.DatasourceId())).Set(float64(time.Since(start).Milliseconds()))
	}()

	var rule *models.HostRuleConfig
	if err := json.Unmarshal([]byte(ruleConfig), &rule); err != nil {
		logger.Errorf("alert_eval_%d datasource_%d rule_config:%s, error:%v", arw.Rule.Id, arw.DatasourceId, ruleConfig, err)
		arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), GET_RULE_CONFIG, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
		arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
			fmt.Sprintf("%v", arw.Rule.Id),
			fmt.Sprintf("%v", arw.Processor.DatasourceId()),
			"",
		).Set(0)
		return lst, err
	}

	if rule == nil {
		logger.Errorf("alert_eval_%d datasource_%d rule_config:%s, error:rule is nil", arw.Rule.Id, arw.DatasourceId, ruleConfig)
		arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), GET_RULE_CONFIG, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
		arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
			fmt.Sprintf("%v", arw.Rule.Id),
			fmt.Sprintf("%v", arw.Processor.DatasourceId()),
			"",
		).Set(0)
		return lst, errors.New("rule is nil")
	}

	arw.Inhibit = rule.Inhibit
	now := time.Now().Unix()
	for _, trigger := range rule.Triggers {
		switch trigger.Type {
		case "target_miss":
			t := now - int64(trigger.Duration)

			var idents, engineIdents, missEngineIdents []string
			var exists bool
			if arw.Ctx.IsCenter {
				// 如果是中心节点, 将不再上报数据的主机 engineName 为空的机器，也加入到 targets 中
				missEngineIdents, exists = arw.Processor.TargetsOfAlertRuleCache.Get("", arw.Rule.Id)
				if !exists {
					logger.Debugf("alert_eval_%d datasource_%d targets not found engineName:%s", arw.Rule.Id, arw.DatasourceId, arw.Processor.EngineName)
					arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), QUERY_DATA, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
				}
			}
			idents = append(idents, missEngineIdents...)

			engineIdents, exists = arw.Processor.TargetsOfAlertRuleCache.Get(arw.Processor.EngineName, arw.Rule.Id)
			if !exists {
				logger.Warningf("alert_eval_%d datasource_%d targets not found engineName:%s", arw.Rule.Id, arw.DatasourceId, arw.Processor.EngineName)
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), QUERY_DATA, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
			}
			idents = append(idents, engineIdents...)

			if len(idents) == 0 {
				arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
					fmt.Sprintf("%v", arw.Rule.Id),
					fmt.Sprintf("%v", arw.Processor.DatasourceId()),
					"",
				).Set(0)
				continue
			}

			var missTargets []string
			targetUpdateTimeMap := arw.Processor.TargetCache.GetHostUpdateTime(idents)
			for ident, updateTime := range targetUpdateTimeMap {
				if updateTime < t {
					missTargets = append(missTargets, ident)
				}
			}
			arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
				fmt.Sprintf("%v", arw.Rule.Id),
				fmt.Sprintf("%v", arw.Processor.DatasourceId()),
				"",
			).Set(float64(len(missTargets)))

			logger.Debugf("alert_eval_%d datasource_%d missTargets:%v", arw.Rule.Id, arw.DatasourceId, missTargets)
			targets := arw.Processor.TargetCache.Gets(missTargets)
			for _, target := range targets {
				m := make(map[string]string)
				for k, v := range target.TagsMap {
					m[k] = v
				}
				m["ident"] = target.Ident

				lst = append(lst, models.NewAnomalyPoint(trigger.Type, m, now, float64(now-target.BeatTime), trigger.Severity))
			}

			if arw.EvalRec != nil {
				samples := make([]evallog.SeriesSample, 0)
				for i := 0; i < len(targets) && i < evallog.SeriesCap(); i++ {
					samples = append(samples, evallog.SeriesSample{
						Labels: map[string]string{"ident": targets[i].Ident},
						Points: [][2]float64{{float64(now), float64(now - targets[i].BeatTime)}},
					})
				}
				arw.EvalRec.AddQuery(evallog.QueryRecord{
					Ref:         trigger.Type,
					Query:       fmt.Sprintf("target_miss duration=%ds, checked=%d", trigger.Duration, len(idents)),
					SeriesTotal: len(missTargets),
					Series:      samples,
				})
			}
		case "offset":
			idents, exists := arw.Processor.TargetsOfAlertRuleCache.Get(arw.Processor.EngineName, arw.Rule.Id)
			if !exists {
				arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
					fmt.Sprintf("%v", arw.Rule.Id),
					fmt.Sprintf("%v", arw.Processor.DatasourceId()),
					"",
				).Set(0)
				logger.Warningf("alert_eval_%d datasource_%d targets not found", arw.Rule.Id, arw.DatasourceId)
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), QUERY_DATA, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
				continue
			}

			targets := arw.Processor.TargetCache.Gets(idents)
			targetMap := make(map[string]*models.Target)
			for _, target := range targets {
				targetMap[target.Ident] = target
			}

			offsetIdents := make(map[string]int64)
			targetsMeta := arw.Processor.TargetCache.GetHostMetas(targets)
			for ident, meta := range targetsMeta {
				if meta.CpuNum <= 0 {
					// means this target is not collect by categraf, do not check offset
					continue
				}
				if target, exists := targetMap[ident]; exists {
					if now-target.BeatTime > 120 {
						// means this target is not a active host, do not check offset
						continue
					}
				}

				offset := meta.Offset
				if math.Abs(float64(offset)) > float64(trigger.Duration) {
					offsetIdents[ident] = offset
				}
			}

			logger.Debugf("alert_eval_%d datasource_%d offsetIdents:%v", arw.Rule.Id, arw.DatasourceId, offsetIdents)
			arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
				fmt.Sprintf("%v", arw.Rule.Id),
				fmt.Sprintf("%v", arw.Processor.DatasourceId()),
				"",
			).Set(float64(len(offsetIdents)))
			for host, offset := range offsetIdents {
				m := make(map[string]string)
				target, exists := arw.Processor.TargetCache.Get(host)
				if exists {
					for k, v := range target.TagsMap {
						m[k] = v
					}
				}
				m["ident"] = host

				lst = append(lst, models.NewAnomalyPoint(trigger.Type, m, now, float64(offset), trigger.Severity))
			}

			if arw.EvalRec != nil {
				samples := make([]evallog.SeriesSample, 0)
				for host, offset := range offsetIdents {
					if len(samples) >= evallog.SeriesCap() {
						break
					}
					samples = append(samples, evallog.SeriesSample{
						Labels: map[string]string{"ident": host},
						Points: [][2]float64{{float64(now), float64(offset)}},
					})
				}
				arw.EvalRec.AddQuery(evallog.QueryRecord{
					Ref:         trigger.Type,
					Query:       fmt.Sprintf("offset duration=%dms, checked=%d", trigger.Duration, len(idents)),
					SeriesTotal: len(offsetIdents),
					Series:      samples,
				})
			}
		case "pct_target_miss":
			t := now - int64(trigger.Duration)
			idents, exists := arw.Processor.TargetsOfAlertRuleCache.Get(arw.Processor.EngineName, arw.Rule.Id)
			if !exists {
				arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
					fmt.Sprintf("%v", arw.Rule.Id),
					fmt.Sprintf("%v", arw.Processor.DatasourceId()),
					"",
				).Set(0)
				logger.Warningf("alert_eval_%d datasource_%d targets not found", arw.Rule.Id, arw.DatasourceId)
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), QUERY_DATA, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
				continue
			}

			var missTargets []string
			targetUpdateTimeMap := arw.Processor.TargetCache.GetHostUpdateTime(idents)
			for ident, updateTime := range targetUpdateTimeMap {
				if updateTime < t {
					missTargets = append(missTargets, ident)
				}
			}
			logger.Debugf("alert_eval_%d datasource_%d missTargets:%v", arw.Rule.Id, arw.DatasourceId, missTargets)
			arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
				fmt.Sprintf("%v", arw.Rule.Id),
				fmt.Sprintf("%v", arw.Processor.DatasourceId()),
				"",
			).Set(float64(len(missTargets)))
			pct := float64(len(missTargets)) / float64(len(idents)) * 100
			if pct >= float64(trigger.Percent) {
				lst = append(lst, models.NewAnomalyPoint(trigger.Type, nil, now, pct, trigger.Severity))
			}

			if arw.EvalRec != nil {
				arw.EvalRec.AddQuery(evallog.QueryRecord{
					Ref:         trigger.Type,
					Query:       fmt.Sprintf("pct_target_miss duration=%ds percent=%d%%, checked=%d, missed=%d, pct=%.1f%%", trigger.Duration, trigger.Percent, len(idents), len(missTargets), pct),
					SeriesTotal: len(missTargets),
				})
			}
		}
	}
	return lst, nil
}

func flatten(rehashed map[uint64][][]uint64) map[uint64][]uint64 {
	seriesTagIndex := make(map[uint64][]uint64)
	var i uint64
	for _, HashTagIndex := range rehashed {
		for u := range HashTagIndex {
			seriesTagIndex[i] = HashTagIndex[u]
			i++
		}
	}
	return seriesTagIndex
}

// onJoin 组合两个经过 rehash 之后的集合
// 如查询 A，经过 on data_base rehash 分组后
// [[A1{data_base=1, table=alert}，A2{data_base=1, table=alert}]，[A5{data_base=1, table=board}]]
// [[A3{data_base=2, table=board}]，[A4{data_base=2, table=alert}]]
// 查询 B，经过 on data_base rehash 分组后
// [[B1{data_base=1, table=alert}]]
// [[B2{data_base=2, table=alert}]]
// 内联得到
// [[A1{data_base=1, table=alert}，A2{data_base=1, table=alert}，B1{data_base=1, table=alert}]，[A5{data_base=1, table=board}，[B1{data_base=1, table=alert}]]
// [[A3{data_base=2, table=board}，B2{data_base=2, table=alert}]，[A4{data_base=2, table=alert}，B2{data_base=2, table=alert}]]
func onJoin(reHashTagIndex1 map[uint64][][]uint64, reHashTagIndex2 map[uint64][][]uint64, joinType JoinType) map[uint64][][]uint64 {
	reHashTagIndex := make(map[uint64][][]uint64)
	for rehash := range reHashTagIndex1 {
		if _, ok := reHashTagIndex2[rehash]; ok {
			// 若有 rehash 相同的记录，两两合并
			for i1 := range reHashTagIndex1[rehash] {
				for i2 := range reHashTagIndex2[rehash] {
					reHashTagIndex[rehash] = append(reHashTagIndex[rehash], mergeNewArray(reHashTagIndex1[rehash][i1], reHashTagIndex2[rehash][i2]))
				}
			}
		} else {
			// 合并方式不为 inner 时，需要保留 reHashTagIndex1 中未匹配的记录
			if joinType != Inner {
				reHashTagIndex[rehash] = reHashTagIndex1[rehash]
			}
		}
	}
	return reHashTagIndex
}

// rehashSet 重新 hash 分组
// 如当前查询 A 有五条记录
// A1{data_base=1, table=alert}
// A2{data_base=1, table=alert}
// A3{data_base=2, table=board}
// A4{data_base=2, table=alert}
// A5{data_base=1, table=board}
// 经过预处理（按曲线分组，此步已在进入 GetAnomalyPoint 函数前完成）后，分为 4 组，
// [A1{data_base=1, table=alert}，A2{data_base=1, table=alert}]
// [A3{data_base=2, table=board}]
// [A4{data_base=2, table=alert}]
// [A5{data_base=1, table=board}]
// 若 rehashSet 按 data_base 重新分组，此时会得到按 rehash 值分的二维数组，即不会将 rehash 值相同的记录完全合并
// [[A1{data_base=1, table=alert}，A2{data_base=1, table=alert}]，[A5{data_base=1, table=board}]]
// [[A3{data_base=2, table=board}]，[A4{data_base=2, table=alert}]]
func rehashSet(seriesTagIndex1 map[uint64][]uint64, seriesStore map[uint64]models.DataResp, on []string) map[uint64][][]uint64 {
	reHashTagIndex := make(map[uint64][][]uint64)
	for _, seriesHashes := range seriesTagIndex1 {
		if len(seriesHashes) == 0 {
			continue
		}
		series, exists := seriesStore[seriesHashes[0]]
		if !exists {
			continue
		}

		rehash := hash.GetTargetTagHash(series.Metric, on)
		if _, ok := reHashTagIndex[rehash]; !ok {
			reHashTagIndex[rehash] = make([][]uint64, 0)
		}
		reHashTagIndex[rehash] = append(reHashTagIndex[rehash], seriesHashes)
	}
	return reHashTagIndex
}

// 笛卡尔积，查询的结果两两合并
func cartesianJoin(seriesTagIndex1 map[uint64][]uint64, seriesTagIndex2 map[uint64][]uint64) map[uint64][]uint64 {
	var index uint64
	seriesTagIndex := make(map[uint64][]uint64)
	for _, seriesHashes1 := range seriesTagIndex1 {
		for _, seriesHashes2 := range seriesTagIndex2 {
			seriesTagIndex[index] = mergeNewArray(seriesHashes1, seriesHashes2)
			index++
		}
	}
	return seriesTagIndex
}

// noneJoin 直接拼接
func noneJoin(seriesTagIndex1 map[uint64][]uint64, seriesTagIndex2 map[uint64][]uint64) map[uint64][]uint64 {
	seriesTagIndex := make(map[uint64][]uint64)
	var index uint64
	for _, seriesHashes := range seriesTagIndex1 {
		seriesTagIndex[index] = seriesHashes
		index++
	}
	for _, seriesHashes := range seriesTagIndex2 {
		seriesTagIndex[index] = seriesHashes
		index++
	}
	return seriesTagIndex
}

// originalJoin 原始分组方案，key 相同，即标签全部相同分为一组
func originalJoin(seriesTagIndex1 map[uint64][]uint64, seriesTagIndex2 map[uint64][]uint64) map[uint64][]uint64 {
	seriesTagIndex := make(map[uint64][]uint64)
	for tagHash, seriesHashes := range seriesTagIndex1 {
		if _, ok := seriesTagIndex[tagHash]; !ok {
			seriesTagIndex[tagHash] = mergeNewArray(seriesHashes)
		} else {
			seriesTagIndex[tagHash] = append(seriesTagIndex[tagHash], seriesHashes...)
		}
	}

	for tagHash, seriesHashes := range seriesTagIndex2 {
		if _, ok := seriesTagIndex[tagHash]; !ok {
			seriesTagIndex[tagHash] = mergeNewArray(seriesHashes)
		} else {
			seriesTagIndex[tagHash] = append(seriesTagIndex[tagHash], seriesHashes...)
		}
	}

	return seriesTagIndex
}

// exclude 左斥，留下在 reHashTagIndex1 中，但不在 reHashTagIndex2 中的记录
func exclude(reHashTagIndex1 map[uint64][][]uint64, reHashTagIndex2 map[uint64][][]uint64) map[uint64][][]uint64 {
	reHashTagIndex := make(map[uint64][][]uint64)
	for rehash, _ := range reHashTagIndex1 {
		if _, ok := reHashTagIndex2[rehash]; !ok {
			reHashTagIndex[rehash] = reHashTagIndex1[rehash]
		}
	}
	return reHashTagIndex
}

func MakeSeriesMap(series []models.DataResp, seriesTagIndex map[uint64][]uint64, seriesStore map[uint64]models.DataResp) {
	for i := 0; i < len(series); i++ {
		seriesHash := hash.GetHash(series[i].Metric, series[i].Ref)
		tagHash := hash.GetTagHash(series[i].Metric)
		seriesStore[seriesHash] = series[i]

		// 将曲线按照相同的 tag 分组
		if _, exists := seriesTagIndex[tagHash]; !exists {
			seriesTagIndex[tagHash] = make([]uint64, 0)
		}
		seriesTagIndex[tagHash] = append(seriesTagIndex[tagHash], seriesHash)
	}
}

func mergeNewArray(arg ...[]uint64) []uint64 {
	res := make([]uint64, 0)
	for _, a := range arg {
		res = append(res, a...)
	}
	return res
}

func ProcessJoins(ruleId int64, trigger models.Trigger, seriesTagIndexes map[string]map[uint64][]uint64, seriesStore map[uint64]models.DataResp) map[uint64][]uint64 {
	last := make(map[uint64][]uint64)
	if len(seriesTagIndexes) == 0 {
		return last
	}

	if len(trigger.Joins) == 0 {
		idx := 0
		for _, seriesTagIndex := range seriesTagIndexes {
			if idx == 0 {
				last = seriesTagIndex
			} else {
				last = originalJoin(last, seriesTagIndex)
			}
			idx++
		}
		return last
	}

	// 有 join 条件，按条件依次合并
	if len(seriesTagIndexes) < len(trigger.Joins)+1 {
		logger.Errorf("alert_eval_%d queries' count: %d not match join condition's count: %d", ruleId, len(seriesTagIndexes), len(trigger.Joins))
		return nil
	}

	last = seriesTagIndexes[trigger.JoinRef]
	lastRehashed := rehashSet(last, seriesStore, trigger.Joins[0].On)
	for i := range trigger.Joins {
		cur := seriesTagIndexes[trigger.Joins[i].Ref]
		switch trigger.Joins[i].JoinType {
		case "original":
			last = originalJoin(last, cur)
		case "none":
			last = noneJoin(last, cur)
		case "cartesian":
			last = cartesianJoin(last, cur)
		case "inner_join":
			curRehashed := rehashSet(cur, seriesStore, trigger.Joins[i].On)
			lastRehashed = onJoin(lastRehashed, curRehashed, Inner)
			last = flatten(lastRehashed)
		case "left_join":
			curRehashed := rehashSet(cur, seriesStore, trigger.Joins[i].On)
			lastRehashed = onJoin(lastRehashed, curRehashed, Left)
			last = flatten(lastRehashed)
		case "right_join":
			curRehashed := rehashSet(cur, seriesStore, trigger.Joins[i].On)
			lastRehashed = onJoin(curRehashed, lastRehashed, Right)
			last = flatten(lastRehashed)
		case "left_exclude":
			curRehashed := rehashSet(cur, seriesStore, trigger.Joins[i].On)
			lastRehashed = exclude(lastRehashed, curRehashed)
			last = flatten(lastRehashed)
		case "right_exclude":
			curRehashed := rehashSet(cur, seriesStore, trigger.Joins[i].On)
			lastRehashed = exclude(curRehashed, lastRehashed)
			last = flatten(lastRehashed)
		default:
			logger.Warningf("alert_eval_%d join type:%s not support", ruleId, trigger.Joins[i].JoinType)
		}
	}
	return last
}

func GetQueryRef(query interface{}) (string, error) {
	// 首先检查是否为 map
	if m, ok := query.(map[string]interface{}); ok {
		if ref, exists := m["ref"]; exists {
			if refStr, ok := ref.(string); ok {
				return refStr, nil
			}
			return "", fmt.Errorf("ref 字段不是字符串类型")
		}
		return "", fmt.Errorf("query 中没有找到 ref 字段")
	}

	// 如果不是 map，则按原来的方式处理结构体
	v := reflect.ValueOf(query)
	if v.Kind() == reflect.Ptr {
		v = v.Elem()
	}

	if v.Kind() != reflect.Struct {
		return "", fmt.Errorf("query not a struct or map")
	}

	refField := v.FieldByName("Ref")
	if !refField.IsValid() {
		return "", fmt.Errorf("not find ref field")
	}

	if refField.Kind() != reflect.String {
		return "", fmt.Errorf("ref not a string")
	}

	return refField.String(), nil
}

// query 可能是 string 或是 int int64 float64 等数字，全部转为 string
func getString(query interface{}) string {
	switch query.(type) {
	case string:
		return query.(string)
	case float64:
		return strconv.FormatFloat(query.(float64), 'f', -1, 64)
	default:
		return ""
	}
}

func GetQueryRefAndUnit(query interface{}) (string, string, error) {
	type Query struct {
		Ref  string `json:"ref"`
		Unit string `json:"unit"`
	}

	queryMap := Query{}
	queryBytes, err := json.Marshal(query)
	if err != nil {
		return "", "", err
	}
	json.Unmarshal(queryBytes, &queryMap)
	return queryMap.Ref, queryMap.Unit, nil
}

// VarFillingBeforeQuery 填充变量，先填充变量再查询，针对有聚合函数的情况
// 公式: avg(mem_used_percent{host="$host"}) > $val 其中 $host 为参数变量，$val 为值变量
// 实现步骤:
// 依次遍历参数配置节点，保证同一参数变量的子筛选可以覆盖上一层筛选
// 每个节点先填充参数再进行查询, 即先得到完整的 promql avg(mem_used_percent{host="127.0.0.1"}) > 5
// 再查询得到满足值变量的所有结果加入异常点列表
// 参数变量的值不满足的组合，需要覆盖上层筛选中产生的异常点
func (arw *AlertRuleWorker) VarFillingBeforeQuery(query models.PromQuery, readerClient promsdk.API) ([]models.AnomalyPoint, error) {
	points, _, err := arw.varFillingBeforeQuery(query, readerClient)
	return points, err
}

// varFillingBeforeQuery 额外返回写入 eval log 的警告（如被跳过的不合法子查询）
func (arw *AlertRuleWorker) varFillingBeforeQuery(query models.PromQuery, readerClient promsdk.API) ([]models.AnomalyPoint, []string, error) {
	var warns []string
	varToLabel := ExtractVarMapping(query.PromQl)
	// 存储异常点的 map，key 为参数变量的组合，可以实现子筛选对上一层筛选的覆盖
	anomalyPointsMap := sync.Map{}
	// 统一变量配置格式
	VarConfigForCalc := &models.ChildVarConfig{
		ParamVal:        make([]map[string]models.ParamQuery, 1),
		ChildVarConfigs: query.VarConfig.ChildVarConfigs,
	}
	VarConfigForCalc.ParamVal[0] = make(map[string]models.ParamQuery)
	for _, p := range query.VarConfig.ParamVal {
		VarConfigForCalc.ParamVal[0][p.Name] = models.ParamQuery{
			ParamType: p.ParamType,
			Query:     p.Query,
		}
	}
	// 使用一个统一的参数变量顺序
	var ParamKeys []string
	for val, valQuery := range VarConfigForCalc.ParamVal[0] {
		if valQuery.ParamType == "threshold" {
			continue
		}
		ParamKeys = append(ParamKeys, val)
	}
	sort.Slice(ParamKeys, func(i, j int) bool {
		return ParamKeys[i] < ParamKeys[j]
	})
	// 遍历变量配置链表
	curNode := VarConfigForCalc
	for curNode != nil {
		for _, param := range curNode.ParamVal {
			curPromql := query.PromQl
			// 取出阈值变量
			valMap := make(map[string]string)
			for val, valQuery := range param {
				if valQuery.ParamType == "threshold" {
					valMap[val] = getString(valQuery.Query)
				}
			}
			// 替换阈值变量
			for key, val := range valMap {
				curPromql = strings.Replace(curPromql, fmt.Sprintf("$%s", key), val, -1)
			}
			// 得到参数变量的所有组合
			paramPermutation, err := arw.getParamPermutation(param, ParamKeys, varToLabel, query.PromQl, readerClient)
			if err != nil {
				logger.Errorf("alert_eval_%d datasource_%d paramPermutation error:%v", arw.Rule.Id, arw.DatasourceId, err)
				if errors.Is(err, errParamValueFetch) {
					return nil, nil, err
				}
				continue
			}

			keyToPromql := make(map[string]string)
			for paramPermutationKeys, _ := range paramPermutation {
				realPromql := curPromql
				split := strings.Split(paramPermutationKeys, JoinMark)
				for j := range ParamKeys {
					realPromql = fillVarEscaped(realPromql, ParamKeys[j], split[j])
				}
				keyToPromql[paramPermutationKeys] = realPromql
			}

			// 并发查询
			wg := sync.WaitGroup{}
			semaphore := make(chan struct{}, 200)
			var queryErrOnce, invalidErrOnce sync.Once
			var queryErr, invalidErr error
			var invalidCount atomic.Int32
			for key, promql := range keyToPromql {
				wg.Add(1)
				semaphore <- struct{}{}
				go func(key, promql string) {
					defer func() {
						<-semaphore
						wg.Done()
					}()
					arw.Processor.Stats.CounterQueryDataTotal.WithLabelValues(fmt.Sprintf("%d", arw.DatasourceId), fmt.Sprintf("%d", arw.Rule.Id)).Inc()
					value, _, err := readerClient.Query(context.Background(), promql, time.Now())
					if err != nil {
						logger.Errorf("alert_eval_%d datasource_%d promql:%s, error:%v", arw.Rule.Id, arw.DatasourceId, promql, err)
						arw.Processor.Stats.CounterQueryDataErrorTotal.WithLabelValues(fmt.Sprintf("%d", arw.DatasourceId)).Inc()
						if isInvalidQueryErr(err) {
							// 只是这个组合的查询本身不合法，每轮结果都一样：与改动前一样只跳过这个组合，
							// 否则一个组合就会让整条规则每轮都中止
							invalidCount.Add(1)
							invalidErrOnce.Do(func() {
								invalidErr = fmt.Errorf("promql:%s query error: %w", promql, err)
							})
							return
						}
						queryErrOnce.Do(func() {
							queryErr = fmt.Errorf("promql:%s query error: %w", promql, err)
						})
						return
					}
					logger.Infof("alert_eval_%d datasource_%d promql:%s, value:%+v", arw.Rule.Id, arw.DatasourceId, promql, value)

					points := models.ConvertAnomalyPoints(value)
					if len(points) == 0 {
						anomalyPointsMap.Delete(key)
						return
					}
					for i := 0; i < len(points); i++ {
						points[i].Severity = query.Severity
						points[i].Query = promql
						points[i].ValuesUnit = map[string]unit.FormattedValue{
							"v": unit.ValueFormatter(query.Unit, 2, points[i].Value),
						}
						// 每个异常点都需要生成 key，子筛选使用 key 覆盖上层筛选，解决 issue https://github.com/ccfos/nightingale/issues/2433 提的问题
						var cur []string
						for _, paramKey := range ParamKeys {
							val := string(points[i].Labels[model.LabelName(varToLabel[paramKey])])
							cur = append(cur, val)
						}
						anomalyPointsMap.Store(strings.Join(cur, JoinMark), points[i])
					}
				}(key, promql)
			}
			wg.Wait()
			if queryErr != nil {
				// 超时、数据源不可达等失败中止本轮，避免失败的组合被当成"无数据"而误发恢复
				return nil, nil, queryErr
			}
			if n := int(invalidCount.Load()); n > 0 {
				if n == len(keyToPromql) {
					// 所有组合都不合法，说明 promql 本身有问题，与不带变量的查询失败一样处理
					return nil, nil, fmt.Errorf("all %d sub-queries are invalid, first: %w", n, invalidErr)
				}
				warns = append(warns, fmt.Sprintf("%d of %d sub-queries rejected as invalid and skipped, first error: %v", n, len(keyToPromql), invalidErr))
			}
		}
		curNode = curNode.ChildVarConfigs
	}
	anomalyPoints := make([]models.AnomalyPoint, 0)
	anomalyPointsMap.Range(func(key, value any) bool {
		if point, ok := value.(models.AnomalyPoint); ok {
			anomalyPoints = append(anomalyPoints, point)
		}
		return true
	})
	return anomalyPoints, warns, nil
}

// 判断 query 中是否有会导致标签丢失的聚合函数
func hasLabelLossAggregator(query models.PromQuery) bool {
	noLabelAggregators := []string{
		"sum", "min", "max", "avg",
		"stddev", "stdvar",
		"count", "quantile",
		"group",
	}
	promql := strings.ToLower(query.PromQl)

	for _, fn := range noLabelAggregators {
		// 检查是否包含这些聚合函数，需要确保函数名后面跟着左括号
		if strings.Contains(promql, fn+"(") {
			return true
		}
	}

	return false
}

// 判断 query 中是否有 != =~ !~
func notExactMatch(query models.PromQuery) bool {
	promql := strings.ToLower(query.PromQl)
	if strings.Contains(promql, "!=") || strings.Contains(promql, "=~") || strings.Contains(promql, "!~") {
		return true
	}
	return false
}

// ExtractVarMapping 从 promql 中提取变量映射关系，为了在 query 之后可以将标签正确的放回 promql
// 输入: sum(rate(mem_used_percent{host="$my_host"})) by (instance) + avg(node_load1{region="$region"}) > $val
// 输出: map[string]string{"my_host":"host", "region":"region"}
func ExtractVarMapping(promql string) map[string]string {
	varMapping := make(map[string]string)

	// 遍历所有花括号对
	for {
		start := strings.Index(promql, "{")
		if start == -1 {
			break
		}

		end := strings.Index(promql, "}")
		if end == -1 {
			break
		}

		// 提取标签键值对
		labels := promql[start+1 : end]
		pairs := strings.Split(labels, ",")

		for _, pair := range pairs {
			// 分割键值对
			var kv []string
			if strings.Contains(pair, "!=") {
				kv = strings.Split(pair, "!=")
			} else if strings.Contains(pair, "=~") {
				kv = strings.Split(pair, "=~")
			} else if strings.Contains(pair, "!~") {
				kv = strings.Split(pair, "!~")
			} else {
				kv = strings.Split(pair, "=")
			}
			if len(kv) != 2 {
				continue
			}

			key := strings.TrimSpace(kv[0])
			value := strings.Trim(strings.TrimSpace(kv[1]), "\"")
			value = strings.Trim(value, "'")

			// 检查值是否为变量(以$开头)
			if strings.HasPrefix(value, "$") {
				varName := value[1:] // 去掉$前缀
				varMapping[varName] = key
			}
		}

		// 继续处理剩余部分
		promql = promql[end+1:]
	}

	return varMapping
}

var (
	promqlSingleQuoteEscaper = strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	promqlDoubleQuoteEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
)

// fillVar 把参数值原样填进 promql 里带引号的变量位置。
// VarFillingAfterQuery 用它生成异常点的展示 query；该 query 参与告警事件 hash，
// 改成转义会让已触发的告警在升级后先恢复再重新触发，所以保持原样
func fillVar(curRealQuery string, paramKey string, val string) string {
	curRealQuery = strings.Replace(curRealQuery, fmt.Sprintf("'$%s'", paramKey), fmt.Sprintf("'%s'", val), -1)
	curRealQuery = strings.Replace(curRealQuery, fmt.Sprintf("\"$%s\"", paramKey), fmt.Sprintf("\"%s\"", val), -1)
	return curRealQuery
}

// fillVarEscaped 同 fillVar，但值按 PromQL 字符串规则转义，用于真正发给数据源的查询；
// 否则值里的引号或反斜杠（如 HOST\SQLEXPRESS）会让查询每轮都解析失败
func fillVarEscaped(curRealQuery string, paramKey string, val string) string {
	curRealQuery = strings.Replace(curRealQuery, fmt.Sprintf("'$%s'", paramKey), "'"+promqlSingleQuoteEscaper.Replace(val)+"'", -1)
	curRealQuery = strings.Replace(curRealQuery, fmt.Sprintf("\"$%s\"", paramKey), "\""+promqlDoubleQuoteEscaper.Replace(val)+"\"", -1)
	return curRealQuery
}

// isInvalidQueryErr 判断是否是数据源拒绝了查询本身：bad_data（如 PromQL 解析失败），
// 或 execution（如 many-to-many 匹配、duplicate series、样本数超限）。
// 这类错误由查询和数据决定，每轮都会复现；超时、5xx、网络错误等不在此列
func isInvalidQueryErr(err error) bool {
	var pe *promsdk.Error
	return errors.As(err, &pe) && (pe.Type == promsdk.ErrBadData || pe.Type == promsdk.ErrExec)
}

func (arw *AlertRuleWorker) GetAnomalyPoint(rule *models.AlertRule, dsId int64) ([]models.AnomalyPoint, []models.AnomalyPoint, error) {
	// 获取查询和规则判断条件
	start := time.Now()
	defer func() {
		arw.Processor.Stats.GaugeRuleEvalDuration.WithLabelValues(fmt.Sprintf("%v", arw.Rule.Id), fmt.Sprintf("%v", arw.Processor.DatasourceId())).Set(float64(time.Since(start).Milliseconds()))
	}()

	points := []models.AnomalyPoint{}
	recoverPoints := []models.AnomalyPoint{}
	ruleConfig := strings.TrimSpace(rule.RuleConfig)
	if ruleConfig == "" {
		logger.Warningf("alert_eval_%d datasource_%d ruleConfig is blank", rule.Id, dsId)
		arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), GET_RULE_CONFIG, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
		arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
			fmt.Sprintf("%v", arw.Rule.Id),
			fmt.Sprintf("%v", arw.Processor.DatasourceId()),
			"",
		).Set(0)

		return points, recoverPoints, fmt.Errorf("alert_eval_%d datasource_%d ruleConfig is blank", rule.Id, dsId)
	}

	var ruleQuery models.RuleQuery
	err := json.Unmarshal([]byte(ruleConfig), &ruleQuery)
	if err != nil {
		logger.Warningf("alert_eval_%d datasource_%d promql parse error:%s", rule.Id, dsId, err.Error())
		arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), GET_RULE_CONFIG, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
		return points, recoverPoints, fmt.Errorf("alert_eval_%d datasource_%d promql parse error:%s", rule.Id, dsId, err.Error())
	}

	arw.Inhibit = ruleQuery.Inhibit
	if len(ruleQuery.Queries) > 0 {
		seriesStore := make(map[uint64]models.DataResp)
		seriesTagIndexes := make(map[string]map[uint64][]uint64, 0)
		for i, query := range ruleQuery.Queries {
			seriesTagIndex := make(map[uint64][]uint64)

			plug, exists := dscache.DsCache.Get(rule.Cate, dsId)
			if !exists {
				logger.Warningf("alert_eval_%d datasource_%d not exists", rule.Id, dsId)
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), GET_CLIENT, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()

				arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
					fmt.Sprintf("%v", arw.Rule.Id),
					fmt.Sprintf("%v", arw.Processor.DatasourceId()),
					fmt.Sprintf("%v", i),
				).Set(-2)

				return points, recoverPoints, fmt.Errorf("alert_eval_%d datasource_%d not exists", rule.Id, dsId)
			}

			if err = ExecuteQueryTemplate(rule.Cate, query, nil); err != nil {
				logger.Warningf("alert_eval_%d datasource_%d execute query template error: %v", rule.Id, dsId, err)
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), EXEC_TEMPLATE, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
				arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
					fmt.Sprintf("%v", arw.Rule.Id),
					fmt.Sprintf("%v", arw.Processor.DatasourceId()),
					fmt.Sprintf("%v", i),
				).Set(-3)
			}

			ctx := context.WithValue(context.Background(), "delay", int64(rule.Delay))
			ctx = dskittypes.WithCallContext(ctx, dskittypes.CallContext{
				DatasourceID:    dsId,
				Operator:        "alert_rule",
				RuleID:          rule.Id,
				UseInternalUser: true,
			})
			queryStart := time.Now()
			series, err := plug.QueryData(ctx, query)
			arw.Processor.Stats.CounterQueryDataTotal.WithLabelValues(fmt.Sprintf("%d", arw.DatasourceId), fmt.Sprintf("%d", rule.Id)).Inc()
			if err != nil {
				logger.Warningf("alert_eval_%d datasource_%d query data error: %v", rule.Id, dsId, err)
				arw.Processor.Stats.CounterRuleEvalErrorTotal.WithLabelValues(fmt.Sprintf("%v", arw.Processor.DatasourceId()), GET_CLIENT, arw.Processor.BusiGroupCache.GetNameByBusiGroupId(arw.Rule.GroupId), fmt.Sprintf("%v", arw.Rule.Id)).Inc()
				arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
					fmt.Sprintf("%v", arw.Rule.Id),
					fmt.Sprintf("%v", arw.Processor.DatasourceId()),
					fmt.Sprintf("%v", i),
				).Set(-1)

				if arw.EvalRec != nil {
					ref, _ := GetQueryRef(query)
					arw.EvalRec.AddQuery(evallog.QueryRecord{
						Ref:        ref,
						Query:      EvalLogQueryString(query),
						DurationMs: time.Since(queryStart).Milliseconds(),
						Error:      err.Error(),
					})
				}

				return points, recoverPoints, fmt.Errorf("alert_eval_%d datasource_%d query data error: %v", rule.Id, dsId, err)
			}

			arw.Processor.Stats.GaugeQuerySeriesCount.WithLabelValues(
				fmt.Sprintf("%v", arw.Rule.Id),
				fmt.Sprintf("%v", arw.Processor.DatasourceId()),
				fmt.Sprintf("%v", i),
			).Set(float64(len(series)))

			if arw.EvalRec != nil {
				ref, _ := GetQueryRef(query)
				samples, total := EvalLogSamplesFromDataResps(series)
				arw.EvalRec.AddQuery(evallog.QueryRecord{
					Ref:         ref,
					Query:       EvalLogQueryString(query),
					DurationMs:  time.Since(queryStart).Milliseconds(),
					SeriesTotal: total,
					Series:      samples,
				})
			}

			// 此条日志很重要，是告警判断的现场值；evallog 已结构化落盘时降为 debug
			if arw.EvalRec != nil {
				logger.Debugf("alert_eval_%d datasource_%d req:%+v resp:%v", rule.Id, dsId, query, series)
			} else {
				logger.Infof("alert_eval_%d datasource_%d req:%+v resp:%v", rule.Id, dsId, query, series)
			}
			for i := 0; i < len(series); i++ {
				seriesHash := hash.GetHash(series[i].Metric, series[i].Ref)
				tagHash := hash.GetTagHash(series[i].Metric)
				seriesStore[seriesHash] = series[i]

				// 将曲线按照相同的 tag 分组
				if _, exists := seriesTagIndex[tagHash]; !exists {
					seriesTagIndex[tagHash] = make([]uint64, 0)
				}
				seriesTagIndex[tagHash] = append(seriesTagIndex[tagHash], seriesHash)
			}
			ref, err := GetQueryRef(query)
			if err != nil {
				logger.Warningf("alert_eval_%d datasource_%d query:%+v get ref error:%s", rule.Id, dsId, query, err.Error())
				continue
			}
			seriesTagIndexes[ref] = seriesTagIndex
		}

		unitMap := make(map[string]string)
		for _, query := range ruleQuery.Queries {
			ref, unit, err := GetQueryRefAndUnit(query)
			if err != nil {
				logger.Warningf("alert_eval_%d datasource_%d query:%+v get ref and unit error:%s", rule.Id, dsId, query, err.Error())
				continue
			}
			unitMap[ref] = unit
		}

		if !ruleQuery.ExpTriggerDisable {
			for _, trigger := range ruleQuery.Triggers {
				seriesTagIndex := ProcessJoins(rule.Id, trigger, seriesTagIndexes, seriesStore)
				for _, seriesHash := range seriesTagIndex {
					valuesUnitMap := make(map[string]unit.FormattedValue)

					sort.Slice(seriesHash, func(i, j int) bool {
						return seriesHash[i] < seriesHash[j]
					})

					m := make(map[string]interface{})
					var ts int64
					var sample models.DataResp
					var value float64
					for _, seriesHash := range seriesHash {
						series, exists := seriesStore[seriesHash]
						if !exists {
							logger.Warningf("alert_eval_%d datasource_%d series:%+v not found", rule.Id, dsId, series)
							continue
						}
						t, v, exists := series.Last()
						if !exists {
							logger.Warningf("alert_eval_%d datasource_%d series:%+v value not found", rule.Id, dsId, series)
							continue
						}

						if !strings.Contains(trigger.Exp, "$"+series.Ref) {
							// 表达式中不包含该变量
							continue
						}

						m["$"+series.Ref] = v
						m["$"+series.Ref+"."+series.MetricName()] = v
						for k, v := range series.Metric {
							if k == "__name__" {
								continue
							}

							if !strings.Contains(trigger.Exp, "$"+series.Ref+"."+string(k)) {
								// 过滤掉表达式中不包含的标签
								continue
							}

							m["$"+series.Ref+"."+string(k)] = string(v)
						}

						if u, exists := unitMap[series.Ref]; exists {
							valuesUnitMap["$"+series.Ref+"."+series.MetricName()] = unit.ValueFormatter(u, 2, v)
						}

						ts = int64(t)
						sample = series
						value = v
						logger.Infof("alert_eval_%d datasource_%d origin series labels:%+v", rule.Id, dsId, series.Metric)
					}

					if len(m) == 0 {
						// 该分组内没有表达式引用的曲线（如多个查询标签不同、分组里只有其他查询的曲线），
						// 表达式必然因变量缺失而计算失败，直接跳过，避免无意义的错误日志
						continue
					}

					isTriggered := parser.CalcWithRid(trigger.Exp, m, rule.Id)
					//  此条日志很重要，是告警判断的现场值
					logger.Infof("alert_eval_%d datasource_%d trigger:%+v exp:%s res:%v m:%v", rule.Id, dsId, trigger, trigger.Exp, isTriggered, m)

					var values string
					for k, v := range m {
						if !strings.Contains(k, ".") {
							continue
						}

						if u, exists := valuesUnitMap[k]; exists { // 配置了单位，优先用配置了单位的值
							values += fmt.Sprintf("%s:%s ", k, u.Text)
						} else {
							switch v.(type) {
							case float64:
								values += fmt.Sprintf("%s:%.3f ", k, v)
							case string:
								values += fmt.Sprintf("%s:%s ", k, v)
							}
						}
					}

					queries := ruleQuery.Queries
					if sample.Query != "" {
						queries = []interface{}{sample.Query}
					}

					point := models.AnomalyPoint{
						Key:           sample.MetricName(),
						Labels:        sample.Metric,
						Timestamp:     int64(ts),
						Value:         value,
						Values:        values,
						Severity:      trigger.Severity,
						Triggered:     isTriggered,
						Query:         fmt.Sprintf("query:%+v trigger:%+v", queries, trigger),
						RecoverConfig: trigger.RecoverConfig,
						ValuesUnit:    valuesUnitMap,
					}

					if isTriggered {
						points = append(points, point)
					} else {
						switch trigger.RecoverConfig.JudgeType {
						case models.Origin:
							// do nothing
						case models.RecoverOnCondition:
							fulfill := parser.CalcWithRid(trigger.RecoverConfig.RecoverExp, m, rule.Id)
							if !fulfill {
								continue
							}
						}
						recoverPoints = append(recoverPoints, point)
					}
				}
			}
		}

		if ruleQuery.NodataTrigger.Enable {

			now := time.Now().Unix()

			// 使用 arw.LastSeriesStore 检查上次查询结果
			if len(arw.LastSeriesStore) > 0 {
				// 遍历上次的曲线数据
				for hash, lastSeries := range arw.LastSeriesStore {

					if ruleQuery.NodataTrigger.ResolveAfterEnable {
						lastTs, _, exists := lastSeries.Last()
						if !exists {
							continue
						}

						// 检查是否超过 resolve_after 时间
						if now-int64(lastTs) > int64(ruleQuery.NodataTrigger.ResolveAfter) {
							logger.Infof("alert_eval_%d datasource_%d series:%+v resolve after %d seconds now:%d lastTs:%d", rule.Id, dsId, lastSeries, ruleQuery.NodataTrigger.ResolveAfter, now, int64(lastTs))
							delete(arw.LastSeriesStore, hash)
							continue
						}
					}

					// 检查是否在本次查询结果中存在
					if _, exists := seriesStore[hash]; !exists {
						// 生成无数据告警点
						point := models.AnomalyPoint{
							Key:         lastSeries.MetricName(),
							Labels:      lastSeries.Metric,
							Timestamp:   now,
							Value:       0,
							Values:      fmt.Sprintf("nodata since %v", time.Unix(now, 0).Format("2006-01-02 15:04:05")),
							Severity:    ruleQuery.NodataTrigger.Severity,
							Triggered:   true,
							Query:       fmt.Sprintf("nodata check for %s", lastSeries.LabelsString()),
							TriggerType: models.TriggerTypeNodata,
						}
						points = append(points, point)
						logger.Infof("alert_eval_%d datasource_%d nodata point:%+v", rule.Id, dsId, point)
					}
				}

			}

			// 更新 arw.LastSeriesStore
			for hash, series := range seriesStore {
				arw.LastSeriesStore[hash] = series
			}
		}
	}

	return points, recoverPoints, nil
}

// ExecuteQueryTemplate 根据数据源类型对 Query 进行模板渲染处理
// cate: 数据源类别，如 "mysql", "pgsql" 等
// query: 查询对象，如果是数据库类型的数据源，会处理其中的 sql 字段
// data: 模板数据对象，如果为 nil 则使用空结构体（不支持变量渲染），如果不为 nil 则使用传入的数据（支持变量渲染）
func ExecuteQueryTemplate(cate string, query interface{}, data interface{}) error {
	// 检查 query 是否是 map，且包含 sql 字段
	queryMap, ok := query.(map[string]interface{})
	if !ok {
		return nil
	}

	sqlVal, exists := queryMap["sql"]
	if !exists {
		return nil
	}

	sqlStr, ok := sqlVal.(string)
	if !ok {
		return nil
	}

	// 调用 ExecuteSqlTemplate 处理 sql 字段
	processedSQL, err := ExecuteSqlTemplate(sqlStr, data)
	if err != nil {
		return fmt.Errorf("execute sql template error: %w", err)
	}

	// 更新 query 中的 sql 字段
	queryMap["sql"] = processedSQL
	return nil
}

// ExecuteSqlTemplate 执行 query 中的 golang 模板语法函数
// query: 要处理的 query 字符串
// data: 模板数据对象，如果为 nil 则使用空结构体（不支持变量渲染），如果不为 nil 则使用传入的数据（支持变量渲染）
func ExecuteSqlTemplate(query string, data interface{}) (string, error) {
	if !strings.Contains(query, "{{") || !strings.Contains(query, "}}") {
		return query, nil
	}

	tmpl, err := template.New("query").Funcs(tplx.TemplateFuncMap).Parse(query)
	if err != nil {
		return "", fmt.Errorf("query tmpl parse error: %w", err)
	}

	var buf strings.Builder
	templateData := data
	if templateData == nil {
		templateData = struct{}{}
	}

	if err := tmpl.Execute(&buf, templateData); err != nil {
		return "", fmt.Errorf("query tmpl execute error: %w", err)
	}

	return buf.String(), nil
}
