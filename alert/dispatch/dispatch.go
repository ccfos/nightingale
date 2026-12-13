package dispatch

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ccfos/nightingale/v6/alert/aconf"
	"github.com/ccfos/nightingale/v6/alert/astats"
	"github.com/ccfos/nightingale/v6/alert/common"
	"github.com/ccfos/nightingale/v6/alert/pipeline"
	"github.com/ccfos/nightingale/v6/alert/pipeline/engine"
	"github.com/ccfos/nightingale/v6/alert/sender"
	"github.com/ccfos/nightingale/v6/alert/sender/provider"
	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/externalpush"
	"github.com/ccfos/nightingale/v6/pkg/siteevent"

	"github.com/toolkits/pkg/logger"
)

var ShouldSkipNotify func(*ctx.Context, *models.AlertCurEvent, int64) bool
var SendByNotifyRule func(*ctx.Context, *memsto.UserCacheType, *memsto.UserGroupCacheType, *memsto.NotifyChannelCacheType, *memsto.CvalCache,
	[]*models.AlertCurEvent, int64, *models.NotifyConfig, *models.NotifyChannelConfig, *models.MessageTemplate)

var EventProcessorCache *memsto.EventProcessorCacheType

func init() {
	ShouldSkipNotify = shouldSkipNotify
	SendByNotifyRule = SendNotifyRuleMessage
}

type Dispatch struct {
	alertRuleCache      *memsto.AlertRuleCacheType
	userCache           *memsto.UserCacheType
	userGroupCache      *memsto.UserGroupCacheType
	alertSubscribeCache *memsto.AlertSubscribeCacheType
	targetCache         *memsto.TargetCacheType
	notifyConfigCache   *memsto.NotifyConfigCacheType
	taskTplsCache       *memsto.TaskTplCache
	configCvalCache     *memsto.CvalCache

	notifyRuleCache      *memsto.NotifyRuleCacheType
	notifyChannelCache   *memsto.NotifyChannelCacheType
	messageTemplateCache *memsto.MessageTemplateCacheType
	eventProcessorCache  *memsto.EventProcessorCacheType

	alerting aconf.Alerting

	Senders          map[string]sender.Sender
	CallBacks        map[string]sender.CallBacker
	tpls             map[string]*template.Template
	ExtraSenders     map[string]sender.Sender
	BeforeSenderHook func(*models.AlertCurEvent) bool
	ctx              *ctx.Context
	Astats           *astats.Stats

	RwLock sync.RWMutex
}

// 创建一个 Notify 实例
func NewDispatch(alertRuleCache *memsto.AlertRuleCacheType, userCache *memsto.UserCacheType, userGroupCache *memsto.UserGroupCacheType,
	alertSubscribeCache *memsto.AlertSubscribeCacheType, targetCache *memsto.TargetCacheType, notifyConfigCache *memsto.NotifyConfigCacheType,
	taskTplsCache *memsto.TaskTplCache, notifyRuleCache *memsto.NotifyRuleCacheType, notifyChannelCache *memsto.NotifyChannelCacheType,
	messageTemplateCache *memsto.MessageTemplateCacheType, eventProcessorCache *memsto.EventProcessorCacheType, configCvalCache *memsto.CvalCache, alerting aconf.Alerting, c *ctx.Context, astats *astats.Stats) *Dispatch {
	notify := &Dispatch{
		alertRuleCache:       alertRuleCache,
		userCache:            userCache,
		userGroupCache:       userGroupCache,
		alertSubscribeCache:  alertSubscribeCache,
		targetCache:          targetCache,
		notifyConfigCache:    notifyConfigCache,
		taskTplsCache:        taskTplsCache,
		notifyRuleCache:      notifyRuleCache,
		notifyChannelCache:   notifyChannelCache,
		messageTemplateCache: messageTemplateCache,
		eventProcessorCache:  eventProcessorCache,
		configCvalCache:      configCvalCache,

		alerting: alerting,

		Senders:          make(map[string]sender.Sender),
		tpls:             make(map[string]*template.Template),
		ExtraSenders:     make(map[string]sender.Sender),
		BeforeSenderHook: func(*models.AlertCurEvent) bool { return true },

		ctx:    c,
		Astats: astats,
	}

	pipeline.Init()
	EventProcessorCache = eventProcessorCache

	// 设置通知记录回调函数
	notifyChannelCache.SetNotifyRecordFunc(sender.NotifyRecord)

	return notify
}

func (e *Dispatch) ReloadTpls() error {
	err := e.reloadTpls()
	if err != nil {
		logger.Errorf("failed to reload tpls: %v", err)
	}

	duration := time.Duration(9000) * time.Millisecond
	for {
		time.Sleep(duration)
		if err := e.reloadTpls(); err != nil {
			logger.Warning("failed to reload tpls:", err)
		}
	}
}

func (e *Dispatch) reloadTpls() error {
	tmpTpls, err := models.ListTpls(e.ctx)
	if err != nil {
		return err
	}
	smtp := e.notifyConfigCache.GetSMTP()

	senders := map[string]sender.Sender{
		models.Email:      sender.NewSender(models.Email, tmpTpls, smtp),
		models.Dingtalk:   sender.NewSender(models.Dingtalk, tmpTpls),
		models.Wecom:      sender.NewSender(models.Wecom, tmpTpls),
		models.Feishu:     sender.NewSender(models.Feishu, tmpTpls),
		models.Mm:         sender.NewSender(models.Mm, tmpTpls),
		models.Telegram:   sender.NewSender(models.Telegram, tmpTpls),
		models.FeishuCard: sender.NewSender(models.FeishuCard, tmpTpls),
		models.Lark:       sender.NewSender(models.Lark, tmpTpls),
		models.LarkCard:   sender.NewSender(models.LarkCard, tmpTpls),
	}

	// domain -> Callback()
	callbacks := map[string]sender.CallBacker{
		models.DingtalkDomain:   sender.NewCallBacker(models.DingtalkDomain, e.targetCache, e.userCache, e.taskTplsCache, tmpTpls),
		models.WecomDomain:      sender.NewCallBacker(models.WecomDomain, e.targetCache, e.userCache, e.taskTplsCache, tmpTpls),
		models.FeishuDomain:     sender.NewCallBacker(models.FeishuDomain, e.targetCache, e.userCache, e.taskTplsCache, tmpTpls),
		models.TelegramDomain:   sender.NewCallBacker(models.TelegramDomain, e.targetCache, e.userCache, e.taskTplsCache, tmpTpls),
		models.FeishuCardDomain: sender.NewCallBacker(models.FeishuCardDomain, e.targetCache, e.userCache, e.taskTplsCache, tmpTpls),
		models.IbexDomain:       sender.NewCallBacker(models.IbexDomain, e.targetCache, e.userCache, e.taskTplsCache, tmpTpls),
		models.LarkDomain:       sender.NewCallBacker(models.LarkDomain, e.targetCache, e.userCache, e.taskTplsCache, tmpTpls),
		models.DefaultDomain:    sender.NewCallBacker(models.DefaultDomain, e.targetCache, e.userCache, e.taskTplsCache, tmpTpls),
		models.LarkCardDomain:   sender.NewCallBacker(models.LarkCardDomain, e.targetCache, e.userCache, e.taskTplsCache, tmpTpls),
	}

	e.RwLock.RLock()
	for channelName, extraSender := range e.ExtraSenders {
		senders[channelName] = extraSender
	}
	e.RwLock.RUnlock()

	e.RwLock.Lock()
	e.tpls = tmpTpls
	e.Senders = senders
	e.CallBacks = callbacks
	e.RwLock.Unlock()
	return nil
}

func (e *Dispatch) HandleEventWithNotifyRule(eventOrigin *models.AlertCurEvent) {
	batch := &externalDispatchBatch{}
	e.handleEventWithNotifyRule(eventOrigin, batch)
	batch.flush(e.ctx)
}

func (e *Dispatch) handleEventWithNotifyRule(eventOrigin *models.AlertCurEvent, batch *externalDispatchBatch) {
	if len(eventOrigin.NotifyRuleIds) > 0 {
		for _, notifyRuleId := range eventOrigin.NotifyRuleIds {
			// 深拷贝新的 event，避免并发修改 event 冲突
			eventCopy := eventOrigin.DeepCopy()

			logger.Infof("notify rule ids: %v, event: %s", notifyRuleId, eventCopy.Hash)
			notifyRule := e.notifyRuleCache.Get(notifyRuleId)
			if notifyRule == nil {
				continue
			}

			if !notifyRule.Enable {
				continue
			}
			eventCopy.NotifyRuleId = notifyRuleId
			eventCopy.NotifyRuleName = notifyRule.Name

			eventCopy = HandleEventPipeline(notifyRule.PipelineConfigs, eventOrigin, eventCopy, e.eventProcessorCache, e.ctx, notifyRuleId, "notify_rule")
			if eventCopy == nil {
				continue
			}
			if ShouldSkipNotify(e.ctx, eventCopy, notifyRuleId) {
				logger.Infof("notify_id: %d, event:%s, should skip notify", notifyRuleId, eventCopy.Hash)
				continue
			}

			// notify
			for i := range notifyRule.NotifyConfigs {
				err := NotifyRuleMatchCheck(&notifyRule.NotifyConfigs[i], eventCopy)
				if err != nil {
					logger.Errorf("notify_id: %d, event:%s, channel_id:%d, template_id: %d, notify_config:%+v, err:%v", notifyRuleId, eventCopy.Hash, notifyRule.NotifyConfigs[i].ChannelID, notifyRule.NotifyConfigs[i].TemplateID, notifyConfigForLog(&notifyRule.NotifyConfigs[i]), err)
					continue
				}

				notifyChannel := e.notifyChannelCache.Get(notifyRule.NotifyConfigs[i].ChannelID)
				messageTemplate := e.messageTemplateCache.Get(notifyRule.NotifyConfigs[i].TemplateID)
				if notifyChannel == nil {
					sender.NotifyRecord(e.ctx, []*models.AlertCurEvent{eventCopy}, notifyRuleId, fmt.Sprintf("notify_channel_id:%d", notifyRule.NotifyConfigs[i].ChannelID), "", "", errors.New("notify_channel not found"))
					logger.Warningf("notify_id: %d, event:%s, channel_id:%d, template_id: %d, notify_channel not found", notifyRuleId, eventCopy.Hash, notifyRule.NotifyConfigs[i].ChannelID, notifyRule.NotifyConfigs[i].TemplateID)
					continue
				}

				// callback 媒介的 body 直接透传 $events（内置 Callback 是 {{ jsonMarshal $events }}），
				// 不消费 $tpl；前端的通知配置也因此不展示「消息模板」选择器，template_id 恒为 0。
				// 这里不放行就等于「界面上没处填模板，真实告警却被判缺模板整条丢弃」。
				// TODO: 例外应按 request_config 是否引用 $tpl 判定，而不是按 ident 硬编码，
				// 免得前后端两份例外清单再次漂移。
				if notifyChannel.RequestType != "flashduty" && notifyChannel.RequestType != "pagerduty" &&
					notifyChannel.Ident != "callback" && notifyChannel.RequestType != models.ExternalPushType &&
					notifyChannel.RequestType != models.RequestTypePlatform20 && messageTemplate == nil {
					logger.Warningf("notify_id: %d, channel_name: %v, event:%s, template_id: %d, message_template not found", notifyRuleId, notifyChannel.Ident, eventCopy.Hash, notifyRule.NotifyConfigs[i].TemplateID)
					sender.NotifyRecord(e.ctx, []*models.AlertCurEvent{eventCopy}, notifyRuleId, notifyChannel.Name, "", "", errors.New("message_template not found"))

					continue
				}

				if notifyChannel.Enable {
					if sink := siteevent.FromContext(e.ctx.Ctx); sink != nil && !eventCopy.IsRecovered {
						ids := siteRecipientIDs(&notifyRule.NotifyConfigs[i], e.userGroupCache)
						if err := sink(e.ctx.Ctx, eventCopy.Id, notifyRuleId, ids); err != nil {
							logger.Warningf("queue site alert candidates: %v", err)
						}
					}
				}
				if notifyChannel.RequestType == models.ExternalPushType {
					if notifyChannel.Enable {
						batch.add(externalpush.Submission{ChannelID: notifyChannel.ID, NotifyRuleID: notifyRuleId, Params: notifyRule.NotifyConfigs[i].Params, Event: eventCopy})
					}
					continue
				}
				go SendByNotifyRule(e.ctx, e.userCache, e.userGroupCache, e.notifyChannelCache, e.configCvalCache, []*models.AlertCurEvent{eventCopy}, notifyRuleId, &notifyRule.NotifyConfigs[i], notifyChannel, messageTemplate)
			}
		}
	}
}

func shouldSkipNotify(ctx *ctx.Context, event *models.AlertCurEvent, notifyRuleId int64) bool {
	if event == nil {
		// 如果 eventCopy 为 nil，说明 eventCopy 被 processor drop 掉了, 不再发送通知
		return true
	}

	if event.IsRecovered && event.NotifyRecovered == 0 {
		// 如果 eventCopy 是恢复事件，且 NotifyRecovered 为 0，则不发送通知
		return true
	}
	return false
}

func HandleEventPipeline(pipelineConfigs []models.PipelineConfig, eventOrigin, event *models.AlertCurEvent, eventProcessorCache *memsto.EventProcessorCacheType, ctx *ctx.Context, id int64, from string) *models.AlertCurEvent {
	workflowEngine := engine.NewWorkflowEngine(ctx)

	for _, pipelineConfig := range pipelineConfigs {
		if !pipelineConfig.Enable {
			continue
		}

		eventPipeline := eventProcessorCache.Get(pipelineConfig.PipelineId)
		if eventPipeline == nil {
			logger.Warningf("processor_by_%s_id:%d pipeline_id:%d, event pipeline not found, event: %s", from, id, pipelineConfig.PipelineId, event.Hash)
			continue
		}

		if eventPipeline.Disabled {
			logger.Infof("processor_by_%s_id:%d pipeline_id:%d, event pipeline is disabled, event: %s", from, id, pipelineConfig.PipelineId, event.Hash)
			continue
		}

		if !PipelineApplicable(eventPipeline, event) {
			logger.Infof("processor_by_%s_id:%d pipeline_id:%d, event pipeline not applicable, event: %s", from, id, pipelineConfig.PipelineId, event.Hash)
			continue
		}

		// 统一使用工作流引擎执行（兼容线性模式和工作流模式）
		triggerCtx := &models.WorkflowTriggerContext{
			Mode:      models.TriggerModeEvent,
			TriggerBy: from + "_" + strconv.FormatInt(id, 10),
		}

		resultEvent, result, err := workflowEngine.Execute(eventPipeline, event, triggerCtx)
		if err != nil {
			logger.Errorf("processor_by_%s_id:%d pipeline_id:%d, pipeline execute error: %v", from, id, pipelineConfig.PipelineId, err)
			continue
		}

		if resultEvent == nil {
			logger.Infof("processor_by_%s_id:%d pipeline_id:%d, event dropped, event: %s", from, id, pipelineConfig.PipelineId, eventOrigin.Hash)
			if from == "notify_rule" {
				sender.NotifyRecord(ctx, []*models.AlertCurEvent{eventOrigin}, id, "", "", result.Message, fmt.Errorf("processor_by_%s_id:%d pipeline_id:%d, drop by pipeline", from, id, pipelineConfig.PipelineId))
			}
			return nil
		}

		event = resultEvent
		logger.Infof("processor_by_%s_id:%d pipeline_id:%d, pipeline executed, status:%s, message:%s", from, id, pipelineConfig.PipelineId, result.Status, result.Message)
	}

	event.FE2DB()
	event.FillTagsMap()
	return event
}

func PipelineApplicable(pipeline *models.EventPipeline, event *models.AlertCurEvent) bool {
	if pipeline == nil {
		return true
	}

	if !pipeline.FilterEnable {
		return true
	}

	tagMatch := true
	if len(pipeline.LabelFilters) > 0 {
		// Deep copy to avoid concurrent map writes on cached objects
		labelFiltersCopy := make([]models.TagFilter, len(pipeline.LabelFilters))
		copy(labelFiltersCopy, pipeline.LabelFilters)
		for i := range labelFiltersCopy {
			if labelFiltersCopy[i].Func == "" {
				labelFiltersCopy[i].Func = labelFiltersCopy[i].Op
			}
		}

		tagFilters, err := models.ParseTagFilter(labelFiltersCopy)
		if err != nil {
			logger.Errorf("pipeline applicable failed to parse tag filter: %v event:%s pipeline:%+v", err, event.Hash, pipeline)
			return false
		}
		tagMatch = common.MatchTags(event.TagsMap, tagFilters)
	}

	attributesMatch := true
	if len(pipeline.AttrFilters) > 0 {
		// Deep copy to avoid concurrent map writes on cached objects
		attrFiltersCopy := make([]models.TagFilter, len(pipeline.AttrFilters))
		copy(attrFiltersCopy, pipeline.AttrFilters)

		tagFilters, err := models.ParseTagFilter(attrFiltersCopy)
		if err != nil {
			logger.Errorf("pipeline applicable failed to parse tag filter: %v event:%s pipeline:%+v err:%v", tagFilters, event.Hash, pipeline, err)
			return false
		}

		attributesMatch = common.MatchTags(event.JsonTagsAndValue(), tagFilters)
	}

	return tagMatch && attributesMatch
}

// notifyConfigForLog 返回可写日志的通知配置副本：规则参数里有 Webhook 地址、机器人 token、API key 等凭证，
// 值按 provider.RedactParamsForLog 的敏感 key 规则打成 ***，原配置不动
func notifyConfigForLog(c *models.NotifyConfig) models.NotifyConfig {
	cp := *c
	params := make(map[string]string, len(c.Params))
	for k, v := range c.Params {
		params[k] = fmt.Sprint(v)
	}
	cp.Params = make(map[string]interface{}, len(params))
	for k, v := range provider.RedactParamsForLog(params) {
		cp.Params[k] = v
	}
	return cp
}

func NotifyRuleMatchCheck(notifyConfig *models.NotifyConfig, event *models.AlertCurEvent) error {
	tm := time.Unix(event.TriggerTime, 0)
	triggerTime := tm.Format("15:04")
	triggerWeek := int(tm.Weekday())

	timeMatch := false

	if len(notifyConfig.TimeRanges) == 0 {
		timeMatch = true
	}
	for j := range notifyConfig.TimeRanges {
		if timeMatch {
			break
		}
		enableStime := notifyConfig.TimeRanges[j].Start
		enableEtime := notifyConfig.TimeRanges[j].End
		enableDaysOfWeek := notifyConfig.TimeRanges[j].Week
		length := len(enableDaysOfWeek)
		// enableStime,enableEtime,enableDaysOfWeek三者长度肯定相同，这里循环一个即可
		for i := 0; i < length; i++ {
			if enableDaysOfWeek[i] != triggerWeek {
				continue
			}

			if enableStime < enableEtime {
				if enableEtime == "23:59" {
					// 02:00-23:59，这种情况做个特殊处理，相当于左闭右闭区间了
					if triggerTime < enableStime {
						// mute, 即没生效
						continue
					}
				} else {
					// 02:00-04:00 或者 02:00-24:00
					if triggerTime < enableStime || triggerTime >= enableEtime {
						// mute, 即没生效
						continue
					}
				}
			} else if enableStime > enableEtime {
				// 21:00-09:00
				if triggerTime < enableStime && triggerTime >= enableEtime {
					// mute, 即没生效
					continue
				}
			}

			// 到这里说明当前时刻在告警规则的某组生效时间范围内，即没有 mute，直接返回 false
			timeMatch = true
			break
		}
	}

	if !timeMatch {
		return fmt.Errorf("event time not match time filter")
	}

	severityMatch := false
	for i := range notifyConfig.Severities {
		if notifyConfig.Severities[i] == event.Severity {
			severityMatch = true
		}
	}

	if !severityMatch {
		return fmt.Errorf("event severity not match severity filter")
	}

	tagMatch := true
	if len(notifyConfig.LabelKeys) > 0 {
		// Deep copy to avoid concurrent map writes on cached objects
		labelKeysCopy := make([]models.TagFilter, len(notifyConfig.LabelKeys))
		copy(labelKeysCopy, notifyConfig.LabelKeys)
		for i := range labelKeysCopy {
			if labelKeysCopy[i].Func == "" {
				labelKeysCopy[i].Func = labelKeysCopy[i].Op
			}
		}

		tagFilters, err := models.ParseTagFilter(labelKeysCopy)
		if err != nil {
			logger.Errorf("notify send failed to parse tag filter: %v event:%s notify_config:%+v", err, event.Hash, notifyConfigForLog(notifyConfig))
			return fmt.Errorf("failed to parse tag filter: %v", err)
		}
		tagMatch = common.MatchTags(event.TagsMap, tagFilters)
	}

	if !tagMatch {
		return fmt.Errorf("event tag not match tag filter")
	}

	attributesMatch := true
	if len(notifyConfig.Attributes) > 0 {
		// Deep copy to avoid concurrent map writes on cached objects
		attributesCopy := make([]models.TagFilter, len(notifyConfig.Attributes))
		copy(attributesCopy, notifyConfig.Attributes)

		tagFilters, err := models.ParseTagFilter(attributesCopy)
		if err != nil {
			logger.Errorf("notify send failed to parse tag filter: %v event:%s notify_config:%+v err:%v", tagFilters, event.Hash, notifyConfigForLog(notifyConfig), err)
			return fmt.Errorf("failed to parse tag filter: %v", err)
		}

		attributesMatch = common.MatchTags(event.JsonTagsAndValue(), tagFilters)
	}

	if !attributesMatch {
		return fmt.Errorf("event attributes not match attributes filter")
	}

	logger.Infof("notify send timeMatch:%v severityMatch:%v tagMatch:%v attributesMatch:%v event:%s notify_config:%+v", timeMatch, severityMatch, tagMatch, attributesMatch, event.Hash, notifyConfigForLog(notifyConfig))
	return nil
}

func GetNotifyConfigParams(notifyConfig *models.NotifyConfig, contactKey string, userCache *memsto.UserCacheType, userGroupCache *memsto.UserGroupCacheType) ([]string, []int64, []string, map[string]string, []string) {
	customParams := make(map[string]string)
	var flashDutyChannelIDs []int64
	var pagerDutyRoutingKeys []string
	var userInfoParams models.CustomParams
	var imGroupIDs []string

	for key, value := range notifyConfig.Params {
		switch key {
		case "user_ids", "user_group_ids", "ids":
			if data, err := json.Marshal(value); err == nil {
				var ids []int64
				if json.Unmarshal(data, &ids) == nil {
					if key == "user_ids" {
						userInfoParams.UserIDs = ids
					} else if key == "user_group_ids" {
						userInfoParams.UserGroupIDs = ids
					} else if key == "ids" {
						flashDutyChannelIDs = ids
					}
				}
			}
		case "pagerduty_integration_keys", "pagerduty_integration_ids":
			if key == "pagerduty_integration_ids" {
				// 不处理ids，直接跳过，这个字段只给前端标记用
				continue
			}
			if data, err := json.Marshal(value); err == nil {
				var keys []string
				if json.Unmarshal(data, &keys) == nil {
					pagerDutyRoutingKeys = keys
					break
				}
			}
		case "im_group_ids":
			// 发送到指定的飞书群/钉钉群
			if data, err := json.Marshal(value); err == nil {
				var ids []string
				if json.Unmarshal(data, &ids) == nil {
					imGroupIDs = ids
				}
			}
		default:
			// 避免直接 value.(string) 导致 panic，支持多种类型并统一为字符串
			if s, ok := value.(string); ok {
				customParams[key] = s
			} else {
				customParams[key] = fmt.Sprint(value)
			}
		}
	}

	if len(userInfoParams.UserIDs) == 0 && len(userInfoParams.UserGroupIDs) == 0 {
		return []string{}, flashDutyChannelIDs, pagerDutyRoutingKeys, customParams, imGroupIDs
	}

	userIds := make([]int64, 0)
	userIds = append(userIds, userInfoParams.UserIDs...)

	if len(userInfoParams.UserGroupIDs) > 0 {
		userGroups := userGroupCache.GetByUserGroupIds(userInfoParams.UserGroupIDs)
		for _, userGroup := range userGroups {
			userIds = append(userIds, userGroup.UserIds...)
		}
	}

	users := userCache.GetByUserIds(userIds)
	visited := make(map[int64]bool)
	sendtos := make([]string, 0)
	for _, user := range users {
		if visited[user.Id] {
			continue
		}
		var sendto string
		if contactKey == "phone" {
			sendto = user.Phone
		} else if contactKey == "email" {
			sendto = user.Email
		} else {
			sendto, _ = user.ExtractToken(contactKey)
		}

		if sendto == "" {
			continue
		}
		sendtos = append(sendtos, sendto)
		visited[user.Id] = true
	}

	return sendtos, flashDutyChannelIDs, pagerDutyRoutingKeys, customParams, imGroupIDs
}

// NotifyContext 由 BuildNotifyContext 产生，封装一次通知所需的 provider + 请求参数。
// dispatch 正常发送路径、router test-send 路径共用此结构，差异仅在传输层（同步/异步/扇出）。
type NotifyContext struct {
	Provider provider.NotifyChannelProvider
	Request  *provider.NotifyRequest
}

// BuildNotifyContext 抽取两条发送路径的公共粘合逻辑：
// 从 notifyConfig 中解出收件人 + 定位 provider + 组装 NotifyRequest。
// 调用方各自决定拿到 context 后走队列、同步、扇出还是同步发邮件等。
// nctx 用于预取发送期需要的 DB 派生信息（如钉钉群 robotCode），可为 nil（仅 test-send 等无 ctx 场景）。
func BuildNotifyContext(nctx *ctx.Context, userCache *memsto.UserCacheType, userGroupCache *memsto.UserGroupCacheType,
	events []*models.AlertCurEvent, notifyRuleId int64, notifyConfig *models.NotifyConfig,
	notifyChannel *models.NotifyChannelConfig, tplContent map[string]interface{},
	httpClient *http.Client, siteUrl string) (*NotifyContext, error) {

	var contactKey string
	if notifyChannel.ParamConfig != nil && notifyChannel.ParamConfig.UserInfo != nil {
		contactKey = notifyChannel.ParamConfig.UserInfo.ContactKey
	}
	sendtos, flashDutyChannelIDs, pagerDutyRoutingKeys, customParams, imGroupIDs :=
		GetNotifyConfigParams(notifyConfig, contactKey, userCache, userGroupCache)

	p, ok := provider.DefaultRegistry.Resolve(notifyChannel)
	if !ok {
		return nil, fmt.Errorf("unknown channel ident(%s), request_type(%s)",
			notifyChannel.Ident, notifyChannel.RequestType)
	}

	// TODO(dingtalkapp): 钉钉应用本次不上线，按 AppKey 预取群 RobotCode 的分支先注释；上线时恢复整段。
	var imGroupRobotCodes map[string]string
	// if notifyChannel.RequestType == "dingtalkapp" && len(imGroupIDs) > 0 && nctx != nil &&
	// 	notifyChannel.RequestConfig != nil && notifyChannel.RequestConfig.DingtalkAppRequestConfig != nil {
	// 	appKey := strings.TrimSpace(notifyChannel.RequestConfig.DingtalkAppRequestConfig.AppKey)
	// 	if appKey != "" {
	// 		codes, rcErr := models.DingtalkGroupRobotCodes(nctx, appKey, imGroupIDs)
	// 		if rcErr != nil {
	// 			logger.Warningf("lookup dingtalk group robot_code failed appKey=%s: %v", appKey, rcErr)
	// 		} else {
	// 			imGroupRobotCodes = codes
	// 		}
	// 	}
	// }

	return &NotifyContext{
		Provider: p,
		Request: &provider.NotifyRequest{
			NotifyRuleId:         notifyRuleId,
			Config:               notifyChannel,
			Events:               events,
			TplContent:           tplContent,
			FlashDutyChannelIDs:  flashDutyChannelIDs,
			PagerDutyRoutingKeys: pagerDutyRoutingKeys,
			CustomParams:         customParams,
			Sendtos:              sendtos,
			ImGroupIDs:           imGroupIDs,
			ImGroupRobotCodes:    imGroupRobotCodes,
			HttpClient:           httpClient,
			SiteUrl:              siteUrl,
		},
	}, nil
}

func SendNotifyRuleMessage(ctx *ctx.Context, userCache *memsto.UserCacheType, userGroupCache *memsto.UserGroupCacheType, notifyChannelCache *memsto.NotifyChannelCacheType, configCvalCache *memsto.CvalCache,
	events []*models.AlertCurEvent, notifyRuleId int64, notifyConfig *models.NotifyConfig, notifyChannel *models.NotifyChannelConfig, messageTemplate *models.MessageTemplate) {
	if len(events) == 0 {
		logger.Errorf("notify_id: %d events is empty", notifyRuleId)
		return
	}

	if notifyChannel.RequestType == models.ExternalPushType {
		sender.NotifyRecord(ctx, events, notifyRuleId, notifyChannel.Name, "external-push", "", errors.New("external push requires a complete applicable dispatch route plan; direct send is disabled"))
		return
	}
	siteInfo := configCvalCache.GetSiteInfo()
	tplContent := make(map[string]interface{})
	// flashduty / pagerduty 直接从 event 字段构造 payload，不需要模板，
	// 与 dispatch 入口处 messageTemplate 的可空判断保持一致，避免 nil 解引用。
	if notifyChannel.RequestType != "flashduty" && notifyChannel.RequestType != "pagerduty" &&
		notifyChannel.RequestType != models.RequestTypePlatform20 && messageTemplate != nil {
		// 原生对接的媒介按纯文本渲染，其余沿用各自的既有分支（见 RenderEventForChannel）
		tplContent = messageTemplate.RenderEventForChannel(notifyChannel.RequestType, events, siteInfo.SiteUrl)
	}

	nc, err := BuildNotifyContext(ctx, userCache, userGroupCache, events, notifyRuleId,
		notifyConfig, notifyChannel, tplContent, notifyChannelCache.GetHttpClient(notifyChannel.ID), siteInfo.SiteUrl)
	if err != nil {
		logger.Warningf("%v", err)
		return
	}

	// 传输层路由：根据 request_type 决定同步/异步
	switch notifyChannel.RequestType {
	case "http":
		// HTTP 类型走并发队列 (dingtalk/wecom/feishu/通用http 等都走这里)
		success := notifyChannelCache.EnqueueNotifyTask(&memsto.NotifyTask{
			NotifyRuleId: notifyRuleId,
			Provider:     nc.Provider,
			Request:      nc.Request,
		})
		if !success {
			logger.Errorf("failed to enqueue notify task for channel %d, notify_id: %d", notifyChannel.ID, notifyRuleId)
			sender.NotifyRecord(ctx, events, notifyRuleId, notifyChannel.Name,
				getSendTarget(nc.Request.CustomParams, nc.Request.Sendtos), "",
				errors.New("failed to enqueue notify task, queue is full"))
		}
	case "smtp":
		// SMTP 走邮件连接池
		nc.Request.SmtpChan = notifyChannelCache.GetSmtpClient(notifyChannel.ID)
		result := nc.Provider.Notify(ctx.Ctx, nc.Request)
		if result == nil {
			sender.NotifyRecord(ctx, events, notifyRuleId, notifyChannel.Name,
				getSendTarget(nc.Request.CustomParams, nc.Request.Sendtos), "",
				errors.New("smtp provider returned nil result"))
			return
		}
		if result.Err != nil {
			target := result.Target
			if target == "" {
				target = getSendTarget(nc.Request.CustomParams, nc.Request.Sendtos)
			}
			sender.NotifyRecord(ctx, events, notifyRuleId, notifyChannel.Name, target, result.Response, result.Err)
		}
	default:
		// flashduty/pagerduty/script 等直接调用
		result := nc.Provider.Notify(ctx.Ctx, nc.Request)
		sender.NotifyRecord(ctx, events, notifyRuleId, notifyChannel.Name, result.Target, result.Response, result.Err)
	}
}

func NeedBatchContacts(requestConfig *models.HTTPRequestConfig) bool {
	b, _ := json.Marshal(requestConfig)
	return strings.Contains(string(b), "$sendtos")
}

// HandleEventNotify 处理event事件的主逻辑
// event: 告警/恢复事件
// isSubscribe: 告警事件是否由subscribe的配置产生
func (e *Dispatch) HandleEventNotify(event *models.AlertCurEvent, isSubscribe bool) {
	batch := &externalDispatchBatch{}
	e.handleEventNotify(event, isSubscribe, batch)
	go batch.flush(e.ctx)
}

func (e *Dispatch) handleEventNotify(event *models.AlertCurEvent, isSubscribe bool, batch *externalDispatchBatch) {
	// Snapshot before the legacy path fills receiver fields on the original.
	notificationEvent := event.DeepCopy()
	batch.wg.Add(1)
	go func() { defer batch.wg.Done(); e.handleEventWithNotifyRule(notificationEvent, batch) }()
	if event.IsRecovered && event.NotifyRecovered == 0 {
		return
	}

	if !isSubscribe {
		go sender.SendStaticGlobalWebhook(e.ctx, event.DeepCopy(), e.Astats)
	}

	rule := e.alertRuleCache.Get(event.RuleId)
	if rule == nil {
		return
	}

	fillUsers(event, e.userCache, e.userGroupCache)

	var (
		// 处理事件到 notifyTarget 关系,处理的notifyTarget用OrMerge进行合并
		handlers []NotifyTargetDispatch

		// 额外去掉一些订阅,处理的notifyTarget用AndMerge进行合并, 如设置 channel=false,合并后不通过这个channel发送
		// 如果实现了相关 Dispatch,可以添加到interceptors中
		interceptorHandlers []NotifyTargetDispatch
	)
	if isSubscribe {
		handlers = []NotifyTargetDispatch{NotifyGroupDispatch, EventCallbacksDispatch}
	} else {
		handlers = []NotifyTargetDispatch{NotifyGroupDispatch, GlobalWebhookDispatch, EventCallbacksDispatch}
	}

	notifyTarget := NewNotifyTarget()
	// 处理订阅关系使用OrMerge
	for _, handler := range handlers {
		notifyTarget.OrMerge(handler(rule, event, notifyTarget, e))
	}

	// 处理移除订阅关系的逻辑,比如员工离职，临时静默某个通道的策略等
	for _, handler := range interceptorHandlers {
		notifyTarget.AndMerge(handler(rule, event, notifyTarget, e))
	}

	go e.Send(rule, event, notifyTarget, isSubscribe)

	// 如果是不是订阅规则出现的event, 则需要处理订阅规则的event
	if !isSubscribe {
		e.handleSubs(event, batch)
	}
}

func (e *Dispatch) handleSubs(event *models.AlertCurEvent, batch *externalDispatchBatch) {
	// handle alert subscribes
	for _, sub := range e.collectSubscribes(event) {
		e.handleSub(sub, *event, batch)
	}
}

// collectSubscribes 收集与该事件相关的订阅规则（规则维度 + 全局），供发送与清理路径复用。
func (e *Dispatch) collectSubscribes(event *models.AlertCurEvent) []*models.AlertSubscribe {
	subscribes := make([]*models.AlertSubscribe, 0)
	// rule specific subscribes
	if subs, has := e.alertSubscribeCache.Get(event.RuleId); has {
		subscribes = append(subscribes, subs...)
	}
	// global subscribes
	if subs, has := e.alertSubscribeCache.Get(0); has {
		subscribes = append(subscribes, subs...)
	}
	return subscribes
}

// subMatches 判断订阅规则是否匹配该事件（过滤条件与 handleSub 一致），供发送与清理路径复用。
func (e *Dispatch) subMatches(sub *models.AlertSubscribe, event *models.AlertCurEvent) bool {
	if sub.IsDisabled() {
		return false
	}
	if !sub.MatchCluster(event.DatasourceId) {
		return false
	}
	if !sub.MatchProd(event.RuleProd) {
		return false
	}
	if !sub.MatchCate(event.Cate) {
		return false
	}
	if !common.MatchTags(event.TagsMap, sub.ITags) {
		return false
	}
	// event BusiGroups filter
	if !common.MatchGroupsName(event.GroupName, sub.IBusiGroups) {
		return false
	}
	if sub.ForDuration > (event.TriggerTime - event.FirstTriggerTime) {
		return false
	}
	if len(sub.SeveritiesJson) != 0 {
		match := false
		for _, s := range sub.SeveritiesJson {
			if s == event.Severity || s == 0 {
				match = true
				break
			}
		}
		if !match {
			return false
		}
	}
	return true
}

// handleSub 处理订阅规则的event,注意这里event要使用值传递,因为后面会修改event的状态
func (e *Dispatch) handleSub(sub *models.AlertSubscribe, event models.AlertCurEvent, batch *externalDispatchBatch) {
	if !e.subMatches(sub, &event) {
		return
	}

	e.Astats.CounterSubEventTotal.WithLabelValues(event.GroupName).Inc()
	sub.ModifyEvent(&event)
	event.SubRuleId = sub.Id

	LogEvent(&event, "subscribe")
	e.handleEventNotify(&event, true, batch)
}

// CleanupNotifyMuted 命中「只屏蔽通知」跳过发送时，对与正常 dispatch 相同的 notify rule 集合
// （告警规则自身 + 匹配的订阅规则）逐个触发下游清理（如恢复事件清理升级 Redis 记录），但不发送任何通知。
func (e *Dispatch) CleanupNotifyMuted(event *models.AlertCurEvent) {
	// 告警规则自身的 notify rules
	NotifyMutedEventHook(event)

	// 恢复事件还需覆盖订阅规则的 notify rules：正常路径经 handleSubs → sub.ModifyEvent 会把订阅的
	// notify rule 也写入升级 Redis，这里对匹配的订阅同样清理，避免残留。
	if !event.IsRecovered {
		return
	}
	for _, sub := range e.collectSubscribes(event) {
		if !e.subMatches(sub, event) {
			continue
		}
		subEvent := *event
		sub.ModifyEvent(&subEvent)
		NotifyMutedEventHook(&subEvent)
	}
}

func (e *Dispatch) Send(rule *models.AlertRule, event *models.AlertCurEvent, notifyTarget *NotifyTarget, isSubscribe bool) {
	needSend := e.BeforeSenderHook(event)
	if needSend {
		routes := notifyTarget.ToChannelUserMap()
		if sink := siteevent.FromContext(e.ctx.Ctx); sink != nil && !event.IsRecovered {
			var recipients []int64
			for _, ids := range routes {
				recipients = append(recipients, ids...)
			}
			if err := sink(e.ctx.Ctx, event.Id, rule.Id, recipients); err != nil {
				logger.Warningf("queue site alert candidates: %v", err)
			}
		}
		for channel, uids := range routes {
			msgCtx := sender.BuildMessageContext(e.ctx, rule, []*models.AlertCurEvent{event},
				uids, e.userCache, e.Astats)
			e.RwLock.RLock()
			s := e.Senders[channel]
			e.RwLock.RUnlock()
			if s == nil {
				logger.Debugf("no sender for channel: %s", channel)
				continue
			}

			var event *models.AlertCurEvent
			if len(msgCtx.Events) > 0 {
				event = msgCtx.Events[0]
			}

			logger.Debugf("send to channel:%s event:%s users:%+v", channel, event.Hash, msgCtx.Users)
			s.Send(msgCtx)
		}
	}

	// handle event callbacks
	e.SendCallbacks(rule, notifyTarget, event)

	// handle global webhooks
	if !event.OverrideGlobalWebhook() {
		if e.alerting.WebhookBatchSend {
			sender.BatchSendWebhooks(e.ctx, notifyTarget.ToWebhookMap(), event, e.Astats)
		} else {
			sender.SingleSendWebhooks(e.ctx, notifyTarget.ToWebhookMap(), event, e.Astats)
		}
	}

	// handle plugin call
	go sender.MayPluginNotify(e.ctx, e.genNoticeBytes(event), e.notifyConfigCache.
		GetNotifyScript(), e.Astats, event)

	if !isSubscribe {
		// handle ibex callbacks
		e.HandleIbex(rule, event)
	}
}

func (e *Dispatch) SendCallbacks(rule *models.AlertRule, notifyTarget *NotifyTarget, event *models.AlertCurEvent) {
	uids := notifyTarget.ToUidList()
	urls := notifyTarget.ToCallbackList()
	whMap := notifyTarget.ToWebhookMap()
	ogw := event.OverrideGlobalWebhook()
	for _, urlStr := range urls {
		if len(urlStr) == 0 {
			continue
		}

		cbCtx := sender.BuildCallBackContext(e.ctx, urlStr, rule, []*models.AlertCurEvent{event}, uids, e.userCache, e.alerting.WebhookBatchSend, e.Astats)

		if wh, ok := whMap[cbCtx.CallBackURL]; !ogw && ok && wh.Enable {
			logger.Debugf("SendCallbacks: webhook[%s] is in global conf.", cbCtx.CallBackURL)
			continue
		}

		if strings.HasPrefix(urlStr, "${ibex}") {
			e.CallBacks[models.IbexDomain].CallBack(cbCtx)
			continue
		}

		if !(strings.HasPrefix(urlStr, "http://") || strings.HasPrefix(urlStr, "https://")) {
			cbCtx.CallBackURL = "http://" + urlStr
		}

		parsedURL, err := url.Parse(urlStr)
		if err != nil {
			logger.Errorf("SendCallbacks: failed to url.Parse(urlStr=%s): %v", urlStr, err)
			continue
		}

		// process feishu card
		if parsedURL.Host == models.FeishuDomain && parsedURL.Query().Get("card") == "1" {
			e.CallBacks[models.FeishuCardDomain].CallBack(cbCtx)
			continue
		}

		// process lark card
		if parsedURL.Host == models.LarkDomain && parsedURL.Query().Get("card") == "1" {
			e.CallBacks[models.LarkCardDomain].CallBack(cbCtx)
			continue
		}

		callBacker, ok := e.CallBacks[parsedURL.Host]
		if ok {
			callBacker.CallBack(cbCtx)
		} else {
			e.CallBacks[models.DefaultDomain].CallBack(cbCtx)
		}
	}
}

func (e *Dispatch) HandleIbex(rule *models.AlertRule, event *models.AlertCurEvent) {
	// 解析 RuleConfig 字段
	var ruleConfig struct {
		TaskTpls []*models.Tpl `json:"task_tpls"`
	}
	json.Unmarshal([]byte(rule.RuleConfig), &ruleConfig)

	if event.IsRecovered {
		// 恢复事件不需要走故障自愈的逻辑
		return
	}

	for _, t := range ruleConfig.TaskTpls {
		if t.TplId == 0 {
			continue
		}

		if len(t.Host) == 0 {
			sender.CallIbex(e.ctx, t.TplId, event.TargetIdent,
				e.taskTplsCache, e.targetCache, e.userCache, event, "")
			continue
		}
		for _, host := range t.Host {
			sender.CallIbex(e.ctx, t.TplId, host,
				e.taskTplsCache, e.targetCache, e.userCache, event, "")
		}
	}
}

type Notice struct {
	Event *models.AlertCurEvent `json:"event"`
	Tpls  map[string]string     `json:"tpls"`
}

func (e *Dispatch) genNoticeBytes(event *models.AlertCurEvent) []byte {
	// build notice body with templates
	ntpls := make(map[string]string)

	e.RwLock.RLock()
	defer e.RwLock.RUnlock()
	for filename, tpl := range e.tpls {
		var body bytes.Buffer
		if err := tpl.Execute(&body, event); err != nil {
			ntpls[filename] = err.Error()
		} else {
			ntpls[filename] = body.String()
		}
	}

	notice := Notice{Event: event, Tpls: ntpls}
	stdinBytes, err := json.Marshal(notice)
	if err != nil {
		logger.Errorf("event_notify: failed to marshal notice: %v", err)
		return nil
	}

	return stdinBytes
}

// for alerting
func fillUsers(ce *models.AlertCurEvent, uc *memsto.UserCacheType, ugc *memsto.UserGroupCacheType) {
	gids := make([]int64, 0, len(ce.NotifyGroupsJSON))
	for i := 0; i < len(ce.NotifyGroupsJSON); i++ {
		gid, err := strconv.ParseInt(ce.NotifyGroupsJSON[i], 10, 64)
		if err != nil {
			continue
		}
		gids = append(gids, gid)
	}

	ce.NotifyGroupsObj = ugc.GetByUserGroupIds(gids)

	uids := make(map[int64]struct{})
	for i := 0; i < len(ce.NotifyGroupsObj); i++ {
		ug := ce.NotifyGroupsObj[i]
		for j := 0; j < len(ug.UserIds); j++ {
			uids[ug.UserIds[j]] = struct{}{}
		}
	}

	ce.NotifyUsersObj = uc.GetByUserIds(mapKeys(uids))
}

func mapKeys(m map[int64]struct{}) []int64 {
	lst := make([]int64, 0, len(m))
	for k := range m {
		lst = append(lst, k)
	}
	return lst
}

func getSendTarget(customParams map[string]string, sendtos []string) string {
	// 有规则参数时用参数生成目标：优先机器人名称，凭证只留后 4 位
	if target := provider.NotifyTargetFromParams(customParams); target != "" {
		return target
	}
	return strings.Join(sendtos, ",")
}

func siteRecipientIDs(config *models.NotifyConfig, groups *memsto.UserGroupCacheType) []int64 {
	ids := config.ParseUserIDs()
	if groups != nil {
		for _, group := range groups.GetByUserGroupIds(config.ParseUserGroupIDs()) {
			ids = append(ids, group.UserIds...)
		}
	}
	return ids
}
