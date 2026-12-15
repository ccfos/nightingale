package router

import (
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/alert/dispatch"
	"github.com/ccfos/nightingale/v6/alert/sender/provider"
	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/ccfos/nightingale/v6/pkg/slice"

	"github.com/gin-gonic/gin"
	"github.com/toolkits/pkg/i18n"
	"github.com/toolkits/pkg/logger"
)

func (rt *Router) notifyRulesAdd(c *gin.Context) {
	var lst []*models.NotifyRule
	ginx.BindJSON(c, &lst)
	if len(lst) == 0 {
		ginx.Bomb(http.StatusBadRequest, "input json is empty")
	}

	me := c.MustGet("user").(*models.User)
	isAdmin := me.IsAdmin()
	gids, err := models.MyGroupIds(rt.Ctx, me.Id)
	ginx.Dangerous(err)

	now := time.Now().Unix()
	for _, nr := range lst {
		ginx.Dangerous(nr.Verify())
		if !isAdmin && !slice.HaveIntersection(gids, nr.UserGroupIds) {
			ginx.Bomb(http.StatusForbidden, "forbidden")
		}

		nr.CreateBy = me.Username
		nr.CreateAt = now
		nr.UpdateBy = me.Username
		nr.UpdateAt = now
		nr.CleanFEFields()

		err := models.Insert(rt.Ctx, nr)
		ginx.Dangerous(err)
	}
	ginx.NewRender(c).Data(lst, nil)
}

func (rt *Router) notifyRulesDel(c *gin.Context) {
	var f idsForm
	ginx.BindJSON(c, &f)
	f.Verify()

	if me := c.MustGet("user").(*models.User); !me.IsAdmin() {
		lst, err := models.NotifyRulesGet(rt.Ctx, "id in (?)", f.Ids)
		ginx.Dangerous(err)
		gids, err := models.MyGroupIds(rt.Ctx, me.Id)
		ginx.Dangerous(err)
		for _, t := range lst {
			if !slice.HaveIntersection(gids, t.UserGroupIds) {
				ginx.Bomb(http.StatusForbidden, "forbidden")
			}
		}
	}

	ginx.NewRender(c).Message(models.DB(rt.Ctx).
		Delete(&models.NotifyRule{}, "id in (?)", f.Ids).Error)
}

func (rt *Router) notifyRulePut(c *gin.Context) {
	var f models.NotifyRule
	ginx.BindJSON(c, &f)

	nr, err := models.NotifyRuleGet(rt.Ctx, "id = ?", ginx.UrlParamInt64(c, "id"))
	ginx.Dangerous(err)
	if nr == nil {
		ginx.Bomb(http.StatusNotFound, "notify rule not found")
	}

	me := c.MustGet("user").(*models.User)
	gids, err := models.MyGroupIds(rt.Ctx, me.Id)
	ginx.Dangerous(err)
	if !slice.HaveIntersection(gids, nr.UserGroupIds) && !me.IsAdmin() {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}

	f.UpdateBy = me.Username
	f.CleanFEFields()
	ginx.NewRender(c).Message(nr.Update(rt.Ctx, f))
}

func (rt *Router) notifyRuleGet(c *gin.Context) {
	me := c.MustGet("user").(*models.User)
	gids, err := models.MyGroupIds(rt.Ctx, me.Id)
	ginx.Dangerous(err)

	tid := ginx.UrlParamInt64(c, "id")
	nr, err := models.NotifyRuleGet(rt.Ctx, "id = ?", tid)
	ginx.Dangerous(err)
	if nr == nil {
		ginx.Bomb(http.StatusNotFound, "notify rule not found")
	}

	if !slice.HaveIntersection(gids, nr.UserGroupIds) && !me.IsAdmin() {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}

	rt.fillNotifyConfigNames([]*models.NotifyRule{nr})
	ginx.NewRender(c).Data(nr, nil)
}

// fillNotifyConfigNames 为通知配置回填展示用字段：channel_id 对应的媒介 ident，
// 以及邮件/短信/电话等 user-info 媒介按 params 里 user_ids/user_group_ids 解析出的
// 用户昵称与用户组名，供告警规则页「选择通知规则」列表直接展示媒介与收件人摘要。
// FlashDuty/PagerDuty 用的是 ids/pagerduty_integration_keys，不含这两个 key，天然跳过。
func (rt *Router) fillNotifyConfigNames(rules []*models.NotifyRule) {
	// 汇总所有 channel_id，一次查库拿到 ident 映射，避免逐条查询
	channelIDSet := make(map[int64]struct{})
	for _, nr := range rules {
		for i := range nr.NotifyConfigs {
			if id := nr.NotifyConfigs[i].ChannelID; id > 0 {
				channelIDSet[id] = struct{}{}
			}
		}
	}

	var channelIdents map[int64]string
	if len(channelIDSet) > 0 {
		ids := make([]int64, 0, len(channelIDSet))
		for id := range channelIDSet {
			ids = append(ids, id)
		}
		var err error
		channelIdents, err = models.NotifyChannelIdentsGet(rt.Ctx, ids)
		if err != nil {
			logger.Warningf("failed to get notify channel idents: %v", err)
		}
	}

	for _, nr := range rules {
		for i := range nr.NotifyConfigs {
			nc := &nr.NotifyConfigs[i]

			nc.ChannelIdent = channelIdents[nc.ChannelID]

			if userIDs := nc.ParseUserIDs(); len(userIDs) > 0 {
				names := make([]string, 0, len(userIDs))
				for _, u := range rt.UserCache.GetByUserIds(userIDs) {
					if u.Nickname != "" {
						names = append(names, u.Nickname)
					} else {
						names = append(names, u.Username)
					}
				}
				nc.UserNames = names
			}

			if groupIDs := nc.ParseUserGroupIDs(); len(groupIDs) > 0 {
				names := make([]string, 0, len(groupIDs))
				for _, g := range rt.UserGroupCache.GetByUserGroupIds(groupIDs) {
					names = append(names, g.Name)
				}
				nc.UserGroupNames = names
			}
		}
	}
}

func (rt *Router) notifyRulesGetByService(c *gin.Context) {
	ginx.NewRender(c).Data(models.NotifyRulesGet(rt.Ctx, "enable = ?", true))
}

func (rt *Router) notifyRulesGet(c *gin.Context) {
	me := c.MustGet("user").(*models.User)
	gids, err := models.MyGroupIds(rt.Ctx, me.Id)
	ginx.Dangerous(err)

	lst, err := models.NotifyRulesGet(rt.Ctx, "", nil)
	ginx.Dangerous(err)
	models.FillUpdateByNicknames(rt.Ctx, lst)
	if me.IsAdmin() {
		rt.fillNotifyConfigNames(lst)
		ginx.NewRender(c).Data(lst, nil)
		return
	}

	res := make([]*models.NotifyRule, 0)
	for _, nr := range lst {
		if slice.HaveIntersection[int64](gids, nr.UserGroupIds) {
			res = append(res, nr)
		}
	}
	rt.fillNotifyConfigNames(res)
	ginx.NewRender(c).Data(res, nil)
}

type NotifyTestForm struct {
	EventIDs     []int64             `json:"event_ids"`
	UseMockEvent bool                `json:"use_mock_event"` // 新环境无历史事件时，用内置模拟事件验证通知链路
	NotifyConfig models.NotifyConfig `json:"notify_config" binding:"required"`
	// WithRecovery 为 true 时先按告警、再按恢复各发一次，用来验证恢复闭环（如 Jira 恢复时关单）
	WithRecovery bool `json:"with_recovery"`
}

// buildNotifyTestMockEvent 构造用于通知测试的内置模拟事件，字段仅为演示用途，
// 不落库；severity 取通知配置勾选的最低级别，保证与配置语义一致。
// 事件骨架与工作流试跑的样例事件共用 newMockEvent，避免两处各自演化。
func buildNotifyTestMockEvent(lang string, notifyConfig models.NotifyConfig) *models.AlertCurEvent {
	severity := 2
	if len(notifyConfig.Severities) > 0 {
		severity = notifyConfig.Severities[0]
		for _, s := range notifyConfig.Severities {
			if s < severity {
				severity = s
			}
		}
	}

	return newMockEvent(mockEventSpec{
		RuleName:     i18n.Sprintf(lang, "Notification test mock event"),
		RuleNote:     i18n.Sprintf(lang, "This is a mock event sent by notification test, just to verify that the notification channel works"),
		Hash:         "notify-rule-test-mock-event",
		Severity:     severity,
		IsRecovered:  false,
		PromQL:       "cpu_usage_active > 80",
		TriggerValue: "81.5",
		ExtraTags:    []string{"ident=mock-host-01", "source=notify-rule-test"},
	})
}

func (rt *Router) notifyTest(c *gin.Context) {
	var f NotifyTestForm
	ginx.BindJSON(c, &f)

	// ChannelID 为空时 NotifyChannelGets 会查回全部渠道并取第一个，测试消息会发到无关渠道
	if f.NotifyConfig.ChannelID <= 0 {
		ginx.Bomb(http.StatusBadRequest, "notify_config.channel_id required")
	}

	events := []*models.AlertCurEvent{}
	if f.UseMockEvent {
		// 模拟事件用于验证通道连通性，不做筛选条件匹配校验
		events = append(events, buildNotifyTestMockEvent(c.GetHeader("X-Language"), f.NotifyConfig))
	} else {
		if len(f.EventIDs) == 0 {
			ginx.Bomb(http.StatusBadRequest, "event_ids or use_mock_event required")
		}

		hisEvents, err := models.AlertHisEventGetByIds(rt.Ctx, f.EventIDs)
		ginx.Dangerous(err)

		if len(hisEvents) == 0 {
			ginx.Bomb(http.StatusBadRequest, "event not found")
		}

		for _, he := range hisEvents {
			event := he.ToCur()
			event.SetTagsMap()
			if err := dispatch.NotifyRuleMatchCheck(&f.NotifyConfig, event); err != nil {
				bombErr(http.StatusBadRequest, err)
			}

			events = append(events, event)
		}
	}

	// 原生对接的媒介（Jira 等）每次测试用一个 nonce 拼去重键，见 withTestNonce
	if ch, _ := models.NotifyChannelGet(rt.Ctx, "id = ?", f.NotifyConfig.ChannelID); ch != nil && models.IsNativeRequestType(ch.RequestType) {
		f.NotifyConfig.Params = withTestNonce(f.NotifyConfig.Params)
	}

	var resps []string
	for _, round := range testRounds(events, f.WithRecovery) {
		resp, err := SendNotifyChannelMessage(rt.Ctx, rt.UserCache, rt.UserGroupCache, f.NotifyConfig, round)
		if resp != "" {
			resps = append(resps, resp)
		}
		if err != nil {
			// 提示部分按请求语言翻译，第三方报错原文保持原样
			ginx.NewRender(c).Data(strings.Join(resps, "\n"), errors.New(provider.LocalizeError(err, func(k string) string { return translate(c, k) })))
			return
		}
	}
	resp := strings.Join(resps, "\n")
	if resp == "" {
		resp = "success"
	}
	ginx.NewRender(c).Data(resp, nil)
}

// resolveSiteUrl 返回模板渲染与通知上下文共用的站点地址。
func resolveSiteUrl(ctx *ctx.Context) string {
	siteUrl, _ := models.ConfigsGetSiteUrl(ctx)
	if siteUrl == "" {
		siteUrl = "http://127.0.0.1:17000"
	}
	return siteUrl
}

// NeedMessageTemplate 表示该媒介类型是否依赖消息模板。
// flashduty / pagerduty 从 event 字段直接构造 payload，不走模板。
func NeedMessageTemplate(requestType string) bool {
	return requestType != "flashduty" && requestType != "pagerduty"
}

// TestFireNotifyPreparer can supply a private event and configuration before rendering.
type TestFireNotifyPreparer func(*ctx.Context, []*models.AlertCurEvent, *models.NotifyConfig,
	*models.NotifyChannelConfig, *http.Client) ([]*models.AlertCurEvent, *models.NotifyConfig, error)

func SendNotifyChannelMessage(ctx *ctx.Context, userCache *memsto.UserCacheType, userGroup *memsto.UserGroupCacheType, notifyConfig models.NotifyConfig, events []*models.AlertCurEvent) (string, error) {
	return sendNotifyChannelMessage(ctx, userCache, userGroup, notifyConfig, events, nil)
}

func sendNotifyChannelMessage(ctx *ctx.Context, userCache *memsto.UserCacheType, userGroup *memsto.UserGroupCacheType,
	notifyConfig models.NotifyConfig, events []*models.AlertCurEvent, prepare TestFireNotifyPreparer) (string, error) {
	notifyChannels, err := models.NotifyChannelGets(ctx, notifyConfig.ChannelID, "", "", -1)
	if err != nil {
		return "", fmt.Errorf("failed to get notify channels: %v", err)
	}

	if len(notifyChannels) == 0 {
		return "", fmt.Errorf("notify channel not found")
	}

	notifyChannel := notifyChannels[0]
	if !notifyChannel.Enable {
		return "", fmt.Errorf("notify channel not enabled, please enable it first")
	}

	siteUrl := resolveSiteUrl(ctx)

	var messageTemplate *models.MessageTemplate
	if NeedMessageTemplate(notifyChannel.RequestType) {
		messageTemplates, err := models.MessageTemplateGets(ctx, notifyConfig.TemplateID, "", "")
		if err != nil {
			return "", fmt.Errorf("failed to get message templates: %v", err)
		}
		if len(messageTemplates) == 0 {
			return "", fmt.Errorf("message template not found")
		}
		messageTemplate = messageTemplates[0]
	}

	var client *http.Client
	if prepare != nil {
		client, err = models.GetHTTPClient(notifyChannel)
		if err != nil {
			return "", fmt.Errorf("failed to get http client: %v", err)
		}
		var preparedConfig *models.NotifyConfig
		events, preparedConfig, err = prepare(ctx, events, &notifyConfig, notifyChannel, client)
		if err != nil {
			return "", err
		}
		notifyConfig = *preparedConfig
	}

	tplContent := make(map[string]interface{})
	if messageTemplate != nil {
		tplContent = messageTemplate.RenderEventForChannel(notifyChannel.RequestType, events, siteUrl)
	}
	if client != nil {
		return deliverNotifyChannel(ctx, userCache, userGroup, notifyConfig, notifyChannel, events, tplContent, siteUrl, client)
	}
	return sendToNotifyChannel(ctx, userCache, userGroup, notifyConfig, notifyChannel, events, tplContent, siteUrl)
}

// sendToNotifyChannel 是通知投递的公共下半段：在通道配置与「已渲染」的模板内容都确定之后，
// 构造通知上下文并按 request_type 分派投递。
//
// 之所以与上半段（按 ID 查库、Enable 闸门、按 template_id 查模板）拆开，是为了让
// 「测试一份尚未保存的媒介配置」能够复用与生产完全相同的投递路径——该场景下通道配置
// 来自请求体、模板内容来自内联源码，两者都无法从库里取。
//
// 注意 tplContent 必须是渲染后的结果（models.MessageTemplate.RenderEvent 的产物），
// 不是模板源码；传源码进来会把 {{$event.RuleName}} 原样发出去。
func sendToNotifyChannel(ctx *ctx.Context, userCache *memsto.UserCacheType, userGroup *memsto.UserGroupCacheType,
	notifyConfig models.NotifyConfig, notifyChannel *models.NotifyChannelConfig,
	events []*models.AlertCurEvent, tplContent map[string]interface{}, siteUrl string) (string, error) {
	client, err := models.GetHTTPClient(notifyChannel)
	if err != nil {
		return "", fmt.Errorf("failed to get http client: %v", err)
	}
	return deliverNotifyChannel(ctx, userCache, userGroup, notifyConfig, notifyChannel, events, tplContent, siteUrl, client)
}

func deliverNotifyChannel(ctx *ctx.Context, userCache *memsto.UserCacheType, userGroup *memsto.UserGroupCacheType,
	notifyConfig models.NotifyConfig, notifyChannel *models.NotifyChannelConfig,
	events []*models.AlertCurEvent, tplContent map[string]interface{}, siteUrl string, client *http.Client) (string, error) {
	nc, err := dispatch.BuildNotifyContext(ctx, userCache, userGroup, events, 0,
		&notifyConfig, notifyChannel, tplContent, client, siteUrl)
	if err != nil {
		return "", err
	}

	// smtp: Provider.Notify 走 SmtpChan 是异步入队，test-send 要同步拿结果
	if notifyChannel.RequestType == "smtp" {
		if len(nc.Request.Sendtos) == 0 {
			return "", fmt.Errorf("no valid email address in the user and team")
		}
		if err := provider.SendEmailNow(notifyChannel, events, tplContent, nc.Request.Sendtos); err != nil {
			return "", fmt.Errorf("failed to send email notify: %v", err)
		}
		return "", nil
	}

	// http: test-send 特有，按 sendto 扇出，让前端能看到每个收件人的结果
	if notifyChannel.RequestType == "http" {
		if notifyChannel.RequestConfig == nil || notifyChannel.RequestConfig.HTTPRequestConfig == nil {
			return "", fmt.Errorf("http request config is nil")
		}
		sendtos := nc.Request.Sendtos
		batches := [][]string{sendtos}
		if !dispatch.NeedBatchContacts(notifyChannel.RequestConfig.HTTPRequestConfig) && len(sendtos) > 0 {
			batches = make([][]string, len(sendtos))
			for i := range sendtos {
				batches[i] = []string{sendtos[i]}
			}
		}
		var lastResp string
		for _, batch := range batches {
			// 每轮拷贝一份 request，保持 nc.Request 的不可变快照语义，
			// 避免 Provider 内部异步持有引用时读到被后续迭代改写的 Sendtos
			reqCopy := *nc.Request
			reqCopy.Sendtos = batch
			r := nc.Provider.Notify(ctx.Ctx, &reqCopy)
			logger.Infof("channel_name=%s event=%s sendto=%v customParams=%v resp=%s err=%v",
				notifyChannel.Name, events[0].Hash, batch, provider.RedactParamsForLog(nc.Request.CustomParams), r.Response, r.Err)
			if r.Err != nil {
				return "", fmt.Errorf("failed to send http notify: %v", r.Err)
			}
			lastResp = r.Response
		}
		return lastResp, nil
	}

	// 其余：flashduty / pagerduty / script / feishuapp / wecomapp
	// TODO(dingtalkapp): 钉钉应用本次不上线，上线时在注释中补回 dingtalkapp。
	r := nc.Provider.Notify(ctx.Ctx, nc.Request)
	logger.Infof("channel_name=%s event=%s sendtos=%v customParams=%v resp=%s err=%v",
		notifyChannel.Name, events[0].Hash, provider.RedactSendtosForLog(notifyChannel.RequestType, nc.Request.Sendtos), provider.RedactParamsForLog(nc.Request.CustomParams), r.Response, r.Err)
	return r.Response, r.Err
}

type paramList struct {
	Name  string      `json:"name"`
	CName string      `json:"cname"`
	Value interface{} `json:"value"`
}

func (rt *Router) notifyRuleCustomParamsGet(c *gin.Context) {
	notifyChannelID := ginx.QueryInt64(c, "notify_channel_id")

	me := c.MustGet("user").(*models.User)
	gids, err := models.MyGroupIds(rt.Ctx, me.Id)
	ginx.Dangerous(err)

	notifyChannel, err := models.NotifyChannelGet(rt.Ctx, "id=?", notifyChannelID)
	ginx.Dangerous(err)

	keyMap := make(map[string]string)
	if notifyChannel == nil {
		ginx.NewRender(c).Data([][]paramList{}, nil)
		return
	}

	if notifyChannel.ParamConfig == nil {
		ginx.NewRender(c).Data([][]paramList{}, nil)
		return
	}

	for _, param := range notifyChannel.ParamConfig.Custom.Params {
		keyMap[param.Key] = param.CName
	}

	lst, err := models.NotifyRulesGet(rt.Ctx, "", nil)
	ginx.Dangerous(err)

	res := make([][]paramList, 0)
	filter := make(map[string]struct{})
	for _, nr := range lst {
		if !slice.HaveIntersection[int64](gids, nr.UserGroupIds) {
			continue
		}

		for _, nc := range nr.NotifyConfigs {
			if nc.ChannelID != notifyChannelID {
				continue
			}

			list := make([]paramList, 0)
			filterKey := ""
			for key, value := range nc.Params {
				// 找到在通知媒介中的自定义变量配置项，进行 cname 转换
				cname, exists := keyMap[key]
				if exists {
					list = append(list, paramList{
						Name:  key,
						CName: cname,
						Value: value,
					})
				}
				filterKey += fmt.Sprintf("%s:%s,", key, value)
			}
			if _, ok := filter[filterKey]; ok {
				continue
			}
			filter[filterKey] = struct{}{}
			res = append(res, list)
		}
	}

	ginx.NewRender(c).Data(res, nil)
}
