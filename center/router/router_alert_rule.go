package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/alert/mute"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/ccfos/nightingale/v6/pkg/strx"
	"github.com/ccfos/nightingale/v6/pushgw/pconf"
	"github.com/ccfos/nightingale/v6/pushgw/writer"

	"github.com/gin-gonic/gin"
	"github.com/jinzhu/copier"
	"github.com/pkg/errors"
	"github.com/prometheus/prometheus/prompb"
	"github.com/toolkits/pkg/i18n"
)

type AlertRuleModifyHookFunc func(ar *models.AlertRule)

// Return all, front-end search and paging
func (rt *Router) alertRuleGets(c *gin.Context) {
	busiGroupId := ginx.UrlParamInt64(c, "id")
	if managedWeb(c) {
		rt.bgroCheck(c, busiGroupId)
	}
	ars, err := models.AlertRuleGets(rt.Ctx, busiGroupId)
	if err == nil {
		cache := make(map[int64]*models.UserGroup)
		for i := 0; i < len(ars); i++ {
			ars[i].FillNotifyGroups(rt.Ctx, cache)
		}
		models.FillUpdateByNicknames(rt.Ctx, ars)
	}
	ginx.NewRender(c).Data(ars, err)
}

func GetAlertCueEventTimeRange(c *gin.Context) (stime, etime int64) {
	stime = ginx.QueryInt64(c, "stime", 0)
	etime = ginx.QueryInt64(c, "etime", 0)
	if etime == 0 {
		etime = time.Now().Unix()
	}
	if stime == 0 || stime >= etime {
		stime = etime - 30*24*int64(time.Hour.Seconds())
	}
	return
}

func (rt *Router) alertRuleGetsByGids(c *gin.Context) {
	gids := strx.IdsInt64ForAPI(ginx.QueryStr(c, "gids", ""), ",")
	if managedWeb(c) {
		gids = rt.managedWebGroups(c, "/alert-rules", gids)
		if len(gids) == 0 {
			ginx.NewRender(c).Data([]int{}, nil)
			return
		}
	} else if len(gids) > 0 {
		for _, gid := range gids {
			rt.bgroCheck(c, gid)
		}
	} else {
		me := c.MustGet("user").(*models.User)
		if !me.IsAdmin() {
			var err error
			gids, err = models.MyBusiGroupIds(rt.Ctx, me.Id)
			ginx.Dangerous(err)

			if len(gids) == 0 {
				ginx.NewRender(c).Data([]int{}, nil)
				return
			}
		}
	}

	ars, err := models.AlertRuleGetsByBGIds(rt.Ctx, gids)
	if err == nil {
		cache := make(map[int64]*models.UserGroup)
		rids := make([]int64, 0, len(ars))
		for i := 0; i < len(ars); i++ {
			ars[i].FillNotifyGroups(rt.Ctx, cache)

			if len(ars[i].DatasourceQueries) != 0 {
				ars[i].DatasourceIdsJson = rt.DatasourceCache.GetIDsByDsCateAndQueries(ars[i].Cate, ars[i].DatasourceQueries)
			}

			rids = append(rids, ars[i].Id)
		}

		stime, etime := GetAlertCueEventTimeRange(c)
		cnt := models.AlertCurEventCountByRuleId(rt.Ctx, rids, stime, etime)
		if cnt != nil {
			for i := 0; i < len(ars); i++ {
				ars[i].CurEventCount = cnt[ars[i].Id]
			}
		}

		models.FillUpdateByNicknames(rt.Ctx, ars)
	}
	ginx.NewRender(c).Data(ars, err)
}

func (rt *Router) alertRulesGetByService(c *gin.Context) {
	prods := []string{}
	prodStr := ginx.QueryStr(c, "prods", "")
	if prodStr != "" {
		prods = strings.Split(ginx.QueryStr(c, "prods", ""), ",")
	}

	query := ginx.QueryStr(c, "query", "")
	algorithm := ginx.QueryStr(c, "algorithm", "")
	cluster := ginx.QueryStr(c, "cluster", "")
	cate := ginx.QueryStr(c, "cate", "$all")
	cates := []string{}
	if cate != "$all" {
		cates = strings.Split(cate, ",")
	}

	disabled := ginx.QueryInt(c, "disabled", -1)
	ars, err := models.AlertRulesGetsBy(rt.Ctx, prods, query, algorithm, cluster, cates, disabled)
	if err == nil {
		cache := make(map[int64]*models.UserGroup)
		for i := 0; i < len(ars); i++ {
			ars[i].FillNotifyGroups(rt.Ctx, cache)

			if len(ars[i].DatasourceQueries) != 0 {
				ars[i].DatasourceIdsJson = rt.DatasourceCache.GetIDsByDsCateAndQueries(ars[i].Cate, ars[i].DatasourceQueries)
			}
		}
		models.FillUpdateByNicknames(rt.Ctx, ars)
	}
	ginx.NewRender(c).Data(ars, err)
}

// single or import
func (rt *Router) alertRuleAddByFE(c *gin.Context) {
	username := c.MustGet("username").(string)

	var lst []models.AlertRule
	ginx.BindJSON(c, &lst)

	count := len(lst)
	if count == 0 {
		ginx.Bomb(http.StatusBadRequest, "input json is empty")
	}

	// 生效时段非法是纯输入错误，先整体校验再逐条入库，避免前面几条已写库、后面一条才报错的半截结果。
	// 一次收齐所有不合法的规则再报，批量提交时调用方才知道是哪几条出了问题。
	var invalidTimes []string
	for i := 0; i < count; i++ {
		checkManagedRuleBindings(c, nil, &lst[i])
		if err := lst[i].ValidateEffectiveTimes(); err != nil {
			invalidTimes = append(invalidTimes, fmt.Sprintf("%s: %s", lst[i].Name, err.Error()))
		}
	}
	if len(invalidTimes) > 0 {
		ginx.Bomb(http.StatusBadRequest, "%s", strings.Join(invalidTimes, "; "))
	}

	bgid := ginx.UrlParamInt64(c, "id")
	reterr := rt.alertRuleAdd(c, lst, username, bgid, c.GetHeader("X-Language"))

	ginx.NewRender(c).Data(reterr, nil)
}

type AlertRuleTryRunForm struct {
	EventId         int64            `json:"event_id" binding:"required"`
	AlertRuleConfig models.AlertRule `json:"config" binding:"required"`
}

func (rt *Router) alertRuleNotifyTryRun(c *gin.Context) {
	// check notify channels of old version
	var f AlertRuleTryRunForm
	ginx.BindJSON(c, &f)

	hisEvent, err := models.AlertHisEventGetById(rt.Ctx, f.EventId)
	ginx.Dangerous(err)

	if hisEvent == nil {
		ginx.Bomb(http.StatusNotFound, "event not found")
	}

	curEvent := *hisEvent.ToCur()
	curEvent.SetTagsMap()

	if f.AlertRuleConfig.NotifyVersion == 1 {
		for _, id := range f.AlertRuleConfig.NotifyRuleIds {
			notifyRule, err := models.GetNotifyRule(rt.Ctx, id)
			ginx.Dangerous(err)
			for _, notifyConfig := range notifyRule.NotifyConfigs {
				_, err = SendNotifyChannelMessage(rt.Ctx, rt.UserCache, rt.UserGroupCache, notifyConfig, []*models.AlertCurEvent{&curEvent})
				ginx.Dangerous(err)
			}
		}

		ginx.NewRender(c).Data("notification test ok", nil)
		return
	}

	if len(f.AlertRuleConfig.NotifyChannelsJSON) == 0 {
		ginx.Bomb(http.StatusOK, "no notify channels selected")
	}

	if len(f.AlertRuleConfig.NotifyGroupsJSON) == 0 {
		ginx.Bomb(http.StatusOK, "no notify groups selected")
	}

	ancs := make([]string, 0, len(curEvent.NotifyChannelsJSON))
	ugids := f.AlertRuleConfig.NotifyGroupsJSON
	ngids := make([]int64, 0)
	for i := 0; i < len(ugids); i++ {
		if gid, err := strconv.ParseInt(ugids[i], 10, 64); err == nil {
			ngids = append(ngids, gid)
		}
	}
	userGroups := rt.UserGroupCache.GetByUserGroupIds(ngids)
	uids := make([]int64, 0)
	for i := range userGroups {
		uids = append(uids, userGroups[i].UserIds...)
	}
	users := rt.UserCache.GetByUserIds(uids)
	for _, NotifyChannels := range curEvent.NotifyChannelsJSON {
		flag := true
		// ignore non-default channels
		switch NotifyChannels {
		case models.Dingtalk, models.Wecom, models.Feishu, models.Mm,
			models.Telegram, models.Email, models.FeishuCard:
			// do nothing
		default:
			continue
		}
		// default channels
		for ui := range users {
			if _, b := users[ui].ExtractToken(NotifyChannels); b {
				flag = false
				break
			}
		}
		if flag {
			ancs = append(ancs, NotifyChannels)
		}
	}
	if len(ancs) > 0 {
		ginx.Dangerous(errors.New(fmt.Sprintf("All users are missing notify channel configurations. Please check for missing tokens (each channel should be configured with at least one user). %v", ancs)))
	}

	ginx.NewRender(c).Data("notification test ok", nil)
}

func (rt *Router) alertRuleEnableTryRun(c *gin.Context) {
	// check notify channels of old version
	var f AlertRuleTryRunForm
	ginx.BindJSON(c, &f)

	hisEvent, err := models.AlertHisEventGetById(rt.Ctx, f.EventId)
	ginx.Dangerous(err)

	if hisEvent == nil {
		ginx.Bomb(http.StatusNotFound, "event not found")
	}

	curEvent := *hisEvent.ToCur()
	curEvent.SetTagsMap()

	if f.AlertRuleConfig.Disabled == 1 {
		ginx.Bomb(http.StatusOK, "rule is disabled")
	}

	if mute.TimeSpanMuteStrategy(&f.AlertRuleConfig, &curEvent) {
		ginx.Bomb(http.StatusOK, "event is not match for period of time")
	}

	if mute.BgNotMatchMuteStrategy(&f.AlertRuleConfig, &curEvent, rt.TargetCache) {
		ginx.Bomb(http.StatusOK, "event target busi group not match rule busi group")
	}

	ginx.NewRender(c).Data("event is effective", nil)
}

func (rt *Router) alertRuleAddByImport(c *gin.Context) {
	username := c.MustGet("username").(string)
	force := ginx.QueryBool(c, "force", false)

	var lst []models.AlertRule
	ginx.BindJSON(c, &lst)

	count := len(lst)
	if count == 0 {
		ginx.Bomb(http.StatusBadRequest, "input json is empty")
	}

	for i := range lst {
		if len(lst[i].DatasourceQueries) == 0 {
			lst[i].DatasourceQueries = []models.DatasourceQuery{
				models.DataSourceQueryAll,
			}
		}

		// 将导入的规则统一转为新版本的通知规则配置
		lst[i].NotifyVersion = 1
		lst[i].NotifyChannelsJSON = []string{}
		lst[i].NotifyGroupsJSON = []string{}
		lst[i].NotifyChannels = ""
		lst[i].NotifyGroups = ""
		lst[i].Callbacks = ""
		lst[i].CallbacksJSON = []string{}
	}

	bgid := ginx.UrlParamInt64(c, "id")
	lang := c.GetHeader("X-Language")

	var reterr map[string]string
	if force {
		reterr = rt.alertRuleUpsert(c, lst, username, bgid, lang)
	} else {
		reterr = rt.alertRuleAdd(c, lst, username, bgid, lang)
	}

	ginx.NewRender(c).Data(reterr, nil)
}

type promRuleForm struct {
	Payload           string                   `json:"payload" binding:"required"`
	DatasourceQueries []models.DatasourceQuery `json:"datasource_queries" binding:"required"`
	Disabled          int                      `json:"disabled" binding:"gte=0,lte=1"`
}

func (rt *Router) alertRuleAddByImportPromRule(c *gin.Context) {
	var f promRuleForm
	ginx.Dangerous(c.BindJSON(&f))

	groups, err := models.ParsePromRuleYAML(f.Payload)
	if err != nil {
		ginx.Bomb(http.StatusBadRequest, "%s", err.Error())
	}

	lst := models.DealPromGroup(groups, f.DatasourceQueries, f.Disabled)
	username := c.MustGet("username").(string)
	bgid := ginx.UrlParamInt64(c, "id")
	ginx.NewRender(c).Data(rt.alertRuleAdd(c, lst, username, bgid, c.GetHeader("X-Language")), nil)
}

func (rt *Router) alertRuleAddByService(c *gin.Context) {
	var lst []models.AlertRule
	ginx.BindJSON(c, &lst)

	count := len(lst)
	if count == 0 {
		ginx.Bomb(http.StatusBadRequest, "input json is empty")
	}
	reterr := rt.alertRuleAddForService(lst, "")
	ginx.NewRender(c).Data(reterr, nil)
}

func (rt *Router) alertRuleAddOneByService(c *gin.Context) {
	var f models.AlertRule
	ginx.BindJSON(c, &f)

	err := f.FE2DB()
	ginx.Dangerous(err)

	err = f.Add(rt.Ctx)
	ginx.NewRender(c).Data(f.Id, err)
}

func (rt *Router) alertRuleAddForService(lst []models.AlertRule, username string) map[string]string {
	count := len(lst)
	// alert rule name -> error string
	reterr := make(map[string]string)
	for i := 0; i < count; i++ {
		lst[i].Id = 0
		if username != "" {
			lst[i].CreateBy = username
			lst[i].UpdateBy = username
		}

		if err := lst[i].FE2DB(); err != nil {
			reterr[lst[i].Name] = err.Error()
			continue
		}

		if err := lst[i].Add(rt.Ctx); err != nil {
			reterr[lst[i].Name] = err.Error()
		} else {
			reterr[lst[i].Name] = ""
		}
	}
	return reterr
}

func (rt *Router) alertRuleAdd(c *gin.Context, lst []models.AlertRule, username string, bgid int64, lang string) map[string]string {
	count := len(lst)
	// alert rule name -> error string
	reterr := make(map[string]string)
	for i := 0; i < count; i++ {
		lst[i].Id = 0
		lst[i].GroupId = bgid
		if username != "" {
			lst[i].CreateBy = username
			lst[i].UpdateBy = username
		}

		if err := RuleChangeHook(c, &lst[i]); err != nil {
			reterr[lst[i].Name] = translateText(lang, err.Error())
			continue
		}

		if err := lst[i].FE2DB(); err != nil {
			reterr[lst[i].Name] = translateText(lang, err.Error())
			continue
		}

		if err := lst[i].Add(rt.Ctx); err != nil {
			reterr[lst[i].Name] = translateText(lang, err.Error())
		} else {
			reterr[lst[i].Name] = ""
		}
	}
	return reterr
}

// alertRuleUpsert 与 alertRuleAdd 对位，命中同名则覆盖；用于 force=true 的导入路径。
// 注意：FE2DB 由 Upsert 内部按分支调用，这里不要预调用，否则覆盖分支会双调 FE2DB 污染累加型字段（如 EnableDaysOfWeek）。
func (rt *Router) alertRuleUpsert(c *gin.Context, lst []models.AlertRule, username string, bgid int64, lang string) map[string]string {
	count := len(lst)
	reterr := make(map[string]string)
	for i := 0; i < count; i++ {
		lst[i].Id = 0
		lst[i].GroupId = bgid
		if username != "" {
			lst[i].CreateBy = username // 仅插入路径生效，覆盖路径会被 existing.CreateBy 还原
			lst[i].UpdateBy = username
		}

		if err := RuleChangeHook(c, &lst[i]); err != nil {
			reterr[lst[i].Name] = translateText(lang, err.Error())
			continue
		}

		if err := lst[i].Upsert(rt.Ctx); err != nil {
			reterr[lst[i].Name] = translateText(lang, err.Error())
		} else {
			reterr[lst[i].Name] = ""
		}
	}
	return reterr
}

func (rt *Router) alertRuleDel(c *gin.Context) {
	var f idsForm
	ginx.BindJSON(c, &f)
	f.Verify()

	group := ginx.UrlParamInt64(c, "id")
	if managedWeb(c) {
		for _, id := range f.Ids {
			rule, err := models.AlertRuleGetById(rt.Ctx, id)
			ginx.Dangerous(err)
			if rule == nil || rule.GroupId != group {
				ginx.Bomb(http.StatusForbidden, "forbidden")
			}
		}
	}
	ginx.NewRender(c).Message(models.AlertRuleDels(rt.Ctx, f.Ids, group))
}

func (rt *Router) alertRuleDelByService(c *gin.Context) {
	var f idsForm
	ginx.BindJSON(c, &f)
	f.Verify()
	ginx.NewRender(c).Message(models.AlertRuleDels(rt.Ctx, f.Ids))
}

func (rt *Router) alertRulePutByFE(c *gin.Context) {
	var f models.AlertRule
	ginx.BindJSON(c, &f)

	arid := ginx.UrlParamInt64(c, "arid")
	ar, err := models.AlertRuleGetById(rt.Ctx, arid)
	ginx.Dangerous(err)

	if ar == nil {
		ginx.NewRender(c, http.StatusNotFound).Message("No such AlertRule")
		return
	}

	if managedWeb(c) && ar.GroupId != ginx.UrlParamInt64(c, "id") {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}
	rt.bgrwCheck(c, ar.GroupId)
	checkManagedRuleBindings(c, ar, &f)

	if err := RuleChangeHook(c, &f); err != nil {
		ginx.Bomb(http.StatusForbidden, "%s", err.Error())
	}

	f.UpdateBy = c.MustGet("username").(string)
	ginx.NewRender(c).Message(ar.Update(rt.Ctx, f))
}

// Editing a rule does not grant control over task execution or notification
// destinations. Keep existing site-owned bindings when editing ordinary fields.
func checkManagedRuleBindings(c *gin.Context, before, after *models.AlertRule) {
	if !managedWeb(c) {
		return
	}
	if before == nil {
		before = &models.AlertRule{}
	}
	type bindings struct {
		TaskTpls              []models.Tpl `json:"task_tpls"`
		OverrideGlobalWebhook bool         `json:"override_global_webhook"`
	}
	var prior, next bindings
	if before.RuleConfig != "" {
		ginx.Dangerous(json.Unmarshal([]byte(before.RuleConfig), &prior))
	}
	raw, err := json.Marshal(after.RuleConfigJson)
	ginx.Dangerous(err)
	ginx.Dangerous(json.Unmarshal(raw, &next))
	if !slices.Equal(before.CallbacksJSON, after.CallbacksJSON) ||
		!slices.Equal(before.NotifyRuleIds, after.NotifyRuleIds) ||
		!slices.Equal(before.NotifyGroupsJSON, after.NotifyGroupsJSON) ||
		!slices.Equal(before.NotifyChannelsJSON, after.NotifyChannelsJSON) ||
		(len(prior.TaskTpls) != len(next.TaskTpls) || (len(prior.TaskTpls) > 0 && !reflect.DeepEqual(prior.TaskTpls, next.TaskTpls))) ||
		prior.OverrideGlobalWebhook != next.OverrideGlobalWebhook {
		ginx.Bomb(http.StatusForbidden, "site notification and automation bindings require separate permission")
	}
}

func (rt *Router) alertRulePutByService(c *gin.Context) {
	var f models.AlertRule
	ginx.BindJSON(c, &f)

	arid := ginx.UrlParamInt64(c, "arid")
	ar, err := models.AlertRuleGetById(rt.Ctx, arid)
	ginx.Dangerous(err)

	if ar == nil {
		ginx.NewRender(c, http.StatusNotFound).Message("No such AlertRule")
		return
	}

	ginx.NewRender(c).Message(ar.Update(rt.Ctx, f))
}

type alertRuleFieldForm struct {
	Ids    []int64                `json:"ids"`
	Fields map[string]interface{} `json:"fields"`
	Action string                 `json:"action"`
}

// update one field: cluster note severity disabled prom_eval_interval prom_for_duration notify_channels notify_groups notify_recovered notify_repeat_step callbacks runbook_url append_tags
func (rt *Router) alertRulePutFields(c *gin.Context) {
	var f alertRuleFieldForm
	ginx.BindJSON(c, &f)

	if len(f.Fields) == 0 {
		ginx.Bomb(http.StatusBadRequest, "fields empty")
	}

	// The generic branch below writes columns directly and bypasses AlertRule.Verify.
	// An empty pattern is fine: the engine falls back to prom_eval_interval.
	if v, ok := f.Fields["cron_pattern"]; ok {
		pattern, isStr := v.(string)
		if !isStr {
			ginx.Bomb(http.StatusBadRequest, "cron_pattern must be a string")
		}
		if pattern != "" {
			if err := models.ValidateCronPattern(pattern); err != nil {
				ginx.Bomb(http.StatusBadRequest, "%s", err.Error())
			}
		}
	}

	updateBy := c.MustGet("username").(string)
	updateAt := time.Now().Unix()

	for i := 0; i < len(f.Ids); i++ {
		ar, err := models.AlertRuleGetById(rt.Ctx, f.Ids[i])
		ginx.Dangerous(err)

		if ar == nil {
			continue
		}

		// 特殊 action 会在原有内容基础上做合并/追加/删除，处理完后必须跳过下面的通用字段写入，
		// 否则通用流程会用本次提交的原始内容再覆盖一次，导致上面的合并结果丢失（新增变覆盖、删除变只留删除项）。
		switch f.Action {
		case "update_triggers":
			if triggers, has := f.Fields["triggers"]; has {
				originRule := ar.RuleConfigJson.(map[string]interface{})
				originRule["triggers"] = triggers
				b, err := json.Marshal(originRule)
				ginx.Dangerous(err)
				candidate := *ar
				candidate.RuleConfig = string(b)
				ginx.Dangerous(candidate.ValidateRuleConfig(), http.StatusBadRequest)
				ginx.Dangerous(ar.UpdateFieldsMap(rt.Ctx, map[string]interface{}{"rule_config": string(b)}))
			}

		case "annotations_add":
			if annotations, has := f.Fields["annotations"]; has {
				annotationsMap := annotations.(map[string]interface{})
				for k, v := range annotationsMap {
					ar.AnnotationsJSON[k] = v.(string)
				}
				b, err := json.Marshal(ar.AnnotationsJSON)
				ginx.Dangerous(err)
				ginx.Dangerous(ar.UpdateFieldsMap(rt.Ctx, map[string]interface{}{"annotations": string(b)}))
			}

		case "annotations_del":
			if annotations, has := f.Fields["annotations"]; has {
				annotationsKeys := annotations.(map[string]interface{})
				for key := range annotationsKeys {
					delete(ar.AnnotationsJSON, key)
				}
				b, err := json.Marshal(ar.AnnotationsJSON)
				ginx.Dangerous(err)
				ginx.Dangerous(ar.UpdateFieldsMap(rt.Ctx, map[string]interface{}{"annotations": string(b)}))
			}

		case "callback_add":
			// 增加一个 callback 地址
			if callbacks, has := f.Fields["callbacks"]; has {
				callback := callbacks.(string)
				if !strings.Contains(ar.Callbacks, callback) {
					ginx.Dangerous(ar.UpdateFieldsMap(rt.Ctx, map[string]interface{}{"callbacks": ar.Callbacks + " " + callback}))
				}
			}

		case "callback_del":
			// 删除一个 callback 地址
			if callbacks, has := f.Fields["callbacks"]; has {
				callback := callbacks.(string)
				ginx.Dangerous(ar.UpdateFieldsMap(rt.Ctx, map[string]interface{}{"callbacks": strings.ReplaceAll(ar.Callbacks, callback, "")}))
			}

		case "datasource_change":
			// 修改数据源
			if datasourceQueries, has := f.Fields["datasource_queries"]; has {
				bytes, err := json.Marshal(datasourceQueries)
				ginx.Dangerous(err)
				ginx.Dangerous(ar.UpdateFieldsMap(rt.Ctx, map[string]interface{}{"datasource_queries": bytes}))
			}

		default:
			// 通用字段整体覆盖（对应前端 cover 模式及无特殊 action 的普通批量更新）
			for k, v := range f.Fields {
				// 检查 v 是否为各种切片类型
				switch v.(type) {
				case []interface{}, []int64, []int, []string:
					// 将切片转换为 JSON 字符串
					bytes, err := json.Marshal(v)
					ginx.Dangerous(err)
					ginx.Dangerous(ar.UpdateColumn(rt.Ctx, k, string(bytes)))
				default:
					ginx.Dangerous(ar.UpdateColumn(rt.Ctx, k, v))
				}
			}
		}

		// 统一更新更新时间和更新人，只有更新时间变了，告警规则才会被引擎拉取
		ginx.Dangerous(ar.UpdateFieldsMap(rt.Ctx, map[string]interface{}{
			"update_by": updateBy,
			"update_at": updateAt,
		}))
	}

	ginx.NewRender(c).Message(nil)
}

func (rt *Router) alertRuleGet(c *gin.Context) {
	arid := ginx.UrlParamInt64(c, "arid")

	ar, err := models.AlertRuleGetById(rt.Ctx, arid)
	ginx.Dangerous(err)

	if ar == nil {
		ginx.NewRender(c, http.StatusNotFound).Message("No such AlertRule")
		return
	}
	if managedWeb(c) {
		rt.bgroCheck(c, ar.GroupId)
	}

	if len(ar.DatasourceQueries) != 0 {
		ar.DatasourceIdsJson = rt.DatasourceCache.GetIDsByDsCateAndQueries(ar.Cate, ar.DatasourceQueries)
	}

	err = ar.FillNotifyGroups(rt.Ctx, make(map[int64]*models.UserGroup))
	ginx.Dangerous(err)

	rt.AlertRuleModifyHook(ar)
	ginx.NewRender(c).Data(ar, err)
}

func (rt *Router) alertRulePureGet(c *gin.Context) {
	arid := ginx.UrlParamInt64(c, "arid")

	ar, err := models.AlertRuleGetById(rt.Ctx, arid)
	ginx.Dangerous(err)

	if ar == nil {
		ginx.NewRender(c, http.StatusNotFound).Message("No such AlertRule")
		return
	}
	if managedWeb(c) {
		rt.bgroCheck(c, ar.GroupId)
	}

	ginx.NewRender(c).Data(ar, err)
}

// pre validation before save rule
func (rt *Router) alertRuleValidation(c *gin.Context) {
	var f models.AlertRule //new
	ginx.BindJSON(c, &f)

	if len(f.NotifyChannelsJSON) > 0 && len(f.NotifyGroupsJSON) > 0 { //Validation NotifyChannels
		ngids := make([]int64, 0, len(f.NotifyChannelsJSON))
		for i := range f.NotifyGroupsJSON {
			id, _ := strconv.ParseInt(f.NotifyGroupsJSON[i], 10, 64)
			ngids = append(ngids, id)
		}
		userGroups := rt.UserGroupCache.GetByUserGroupIds(ngids)
		uids := make([]int64, 0)
		for i := range userGroups {
			uids = append(uids, userGroups[i].UserIds...)
		}
		users := rt.UserCache.GetByUserIds(uids)
		//If any users have a certain notify channel's token, it will be okay. Otherwise, this notify channel is absent of tokens.
		ancs := make([]string, 0, len(f.NotifyChannelsJSON)) //absent Notify Channels
		for i := range f.NotifyChannelsJSON {
			flag := true
			//ignore non-default channels
			switch f.NotifyChannelsJSON[i] {
			case models.Dingtalk, models.Wecom, models.Feishu, models.Mm,
				models.Telegram, models.Email, models.FeishuCard:
				// do nothing
			default:
				continue
			}
			//default channels
			for ui := range users {
				if _, b := users[ui].ExtractToken(f.NotifyChannelsJSON[i]); b {
					flag = false
					break
				}
			}
			if flag {
				ancs = append(ancs, f.NotifyChannelsJSON[i])
			}
		}

		if len(ancs) > 0 {
			ginx.NewRender(c).Message("All users are missing notify channel configurations. Please check for missing tokens (each channel should be configured with at least one user). %s", ancs)
			return
		}

	}

	ginx.NewRender(c).Message("")
}

func (rt *Router) alertRuleCallbacks(c *gin.Context) {
	user := c.MustGet("user").(*models.User)
	bussGroupIds, err := models.MyBusiGroupIds(rt.Ctx, user.Id)
	ginx.Dangerous(err)
	if managedWeb(c) {
		rt.managedWebGroups(c, "/alert-rules", nil)
		ginx.NewRender(c).Data([]string{}, nil)
		return
	}

	ars, err := models.AlertRuleGetsByBGIds(rt.Ctx, bussGroupIds)
	ginx.Dangerous(err)

	var callbacks []string
	callbackFilter := make(map[string]struct{})
	for i := range ars {
		for _, callback := range ars[i].CallbacksJSON {
			if _, ok := callbackFilter[callback]; !ok {
				callbackFilter[callback] = struct{}{}
				callbacks = append(callbacks, callback)
			}
		}
	}

	ginx.NewRender(c).Data(callbacks, nil)
}

type alertRuleTestForm struct {
	Configs []*pconf.RelabelConfig `json:"configs"`
	Tags    []string               `json:"tags"`
}

func (rt *Router) relabelTest(c *gin.Context) {
	var f alertRuleTestForm
	ginx.BindJSON(c, &f)

	if len(f.Tags) == 0 || len(f.Configs) == 0 {
		ginx.Bomb(http.StatusBadRequest, "relabel config is empty")
	}

	labels := make([]prompb.Label, len(f.Tags))
	for i, tag := range f.Tags {
		label := strings.SplitN(tag, "=", 2)
		if len(label) != 2 {
			ginx.Bomb(http.StatusBadRequest, "tag:%s format error", tag)
		}

		labels[i] = prompb.Label{Name: label[0], Value: label[1]}
	}

	for i := 0; i < len(f.Configs); i++ {
		if f.Configs[i].Replacement == "" {
			f.Configs[i].Replacement = "$1"
		}

		if f.Configs[i].Separator == "" {
			f.Configs[i].Separator = ";"
		}

		if f.Configs[i].Regex == "" {
			f.Configs[i].Regex = "(.*)"
		}
	}

	relabels := writer.Process(labels, f.Configs...)

	var tags []string
	for _, label := range relabels {
		tags = append(tags, fmt.Sprintf("%s=%s", label.Name, label.Value))
	}

	ginx.NewRender(c).Data(tags, nil)
}

type identListForm struct {
	Ids       []int64  `json:"ids"`
	IdentList []string `json:"ident_list"`
}

func containsIdentOperator(s string) bool {
	pattern := `ident\s*(!=|!~|=~)`
	matched, err := regexp.MatchString(pattern, s)
	if err != nil {
		return false
	}
	return matched
}

func (rt *Router) cloneToMachine(c *gin.Context) {
	var f identListForm
	ginx.BindJSON(c, &f)

	if len(f.IdentList) == 0 {
		ginx.Bomb(http.StatusBadRequest, "ident_list is empty")
	}

	alertRules, err := models.AlertRuleGetsByIds(rt.Ctx, f.Ids)
	ginx.Dangerous(err)

	re := regexp.MustCompile(`ident\s*=\s*\\".*?\\"`)

	user := c.MustGet("username").(string)
	now := time.Now().Unix()

	newRules := make([]*models.AlertRule, 0)

	reterr := make(map[string]map[string]string)

	for i := range alertRules {
		errMsg := make(map[string]string)

		if alertRules[i].Cate != "prometheus" {
			errMsg["all"] = "Only Prometheus rule can be cloned to machines"
			reterr[alertRules[i].Name] = errMsg
			continue
		}

		if containsIdentOperator(alertRules[i].RuleConfig) {
			errMsg["all"] = "promql is missing ident"
			reterr[alertRules[i].Name] = errMsg
			continue
		}

		for j := range f.IdentList {
			alertRules[i].RuleConfig = re.ReplaceAllString(alertRules[i].RuleConfig, fmt.Sprintf(`ident=\"%s\"`, f.IdentList[j]))

			newRule := &models.AlertRule{}
			if err := copier.Copy(newRule, alertRules[i]); err != nil {
				errMsg[f.IdentList[j]] = fmt.Sprintf("fail to clone rule, err: %s", err)
				continue
			}

			newRule.Id = 0
			newRule.Name = alertRules[i].Name + "_" + f.IdentList[j]
			newRule.CreateBy = user
			newRule.UpdateBy = user
			newRule.UpdateAt = now
			newRule.CreateAt = now
			newRule.RuleConfig = alertRules[i].RuleConfig

			exist, err := models.AlertRuleExists(rt.Ctx, 0, newRule.GroupId, newRule.Name)
			if err != nil {
				errMsg[f.IdentList[j]] = err.Error()
				continue
			}

			if exist {
				errMsg[f.IdentList[j]] = fmt.Sprintf("rule already exists, ruleName: %s", newRule.Name)
				continue
			}

			newRules = append(newRules, newRule)
		}

		if len(errMsg) > 0 {
			reterr[alertRules[i].Name] = errMsg
		}
	}

	ginx.NewRender(c).Data(reterr, models.InsertAlertRule(rt.Ctx, newRules))
}

type alertBatchCloneForm struct {
	RuleIds []int64 `json:"rule_ids"`
	Bgids   []int64 `json:"bgids"`
}

// 批量克隆告警规则
func (rt *Router) batchAlertRuleClone(c *gin.Context) {
	me := c.MustGet("user").(*models.User)

	var f alertBatchCloneForm
	ginx.BindJSON(c, &f)

	// 校验 bgids 操作权限
	for _, bgid := range f.Bgids {
		rt.bgrwCheck(c, bgid)
	}

	reterr := make(map[string]string, len(f.RuleIds))
	lang := c.GetHeader("X-Language")

	for _, arid := range f.RuleIds {
		ar, err := models.AlertRuleGetById(rt.Ctx, arid)
		for _, bgid := range f.Bgids {
			// 为了让 bgid 和 arid 对应，将上面的 err 放到这里处理
			if err != nil {
				reterr[fmt.Sprintf("%d-%d", arid, bgid)] = translateText(lang, err.Error())
				continue
			}

			if ar == nil {
				reterr[fmt.Sprintf("%d-%d", arid, bgid)] = i18n.Sprintf(lang, "alert rule not found")
				continue
			}

			newAr := ar.Clone(me.Username, bgid)
			err = newAr.Add(rt.Ctx)
			if err != nil {
				reterr[fmt.Sprintf("%d-%d", arid, bgid)] = translateText(lang, err.Error())
				continue
			}
		}
	}

	ginx.NewRender(c).Data(reterr, nil)
}

func (rt *Router) timezonesGet(c *gin.Context) {
	// 返回常用时区列表（按时差去重，每个时差只保留一个代表性时区）
	timezones := []string{
		"Local",
		"UTC",
		"Asia/Shanghai",       // UTC+8 (代表 Asia/Hong_Kong, Asia/Singapore 等)
		"Asia/Tokyo",          // UTC+9 (代表 Asia/Seoul 等)
		"Asia/Dubai",          // UTC+4
		"Asia/Kolkata",        // UTC+5:30
		"Asia/Bangkok",        // UTC+7 (代表 Asia/Jakarta 等)
		"Europe/London",       // UTC+0 (代表 UTC)
		"Europe/Paris",        // UTC+1 (代表 Europe/Berlin, Europe/Rome, Europe/Madrid 等)
		"Europe/Moscow",       // UTC+3
		"America/New_York",    // UTC-5 (代表 America/Toronto 等)
		"America/Chicago",     // UTC-6 (代表 America/Mexico_City 等)
		"America/Denver",      // UTC-7
		"America/Los_Angeles", // UTC-8
		"America/Sao_Paulo",   // UTC-3
		"Australia/Sydney",    // UTC+10 (代表 Australia/Melbourne 等)
		"Pacific/Auckland",    // UTC+12
	}

	ginx.NewRender(c).Data(timezones, nil)
}
