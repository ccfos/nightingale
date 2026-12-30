package router

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/ccfos/nightingale/v6/pkg/strx"
	"github.com/ccfos/nightingale/v6/pushgw/idents"
	"github.com/ccfos/nightingale/v6/storage"

	"github.com/gin-gonic/gin"
	"github.com/prometheus/common/model"
	"github.com/toolkits/pkg/logger"
)

type TargetQuery struct {
	Filters []models.HostQuery `json:"queries"`
	P       int                `json:"p"`
	Limit   int                `json:"limit"`
}

func (rt *Router) targetGetsByHostFilter(c *gin.Context) {
	var f TargetQuery
	ginx.BindJSON(c, &f)

	query := models.GetHostsQuery(f.Filters)

	hosts, err := models.TargetGetsByFilter(rt.Ctx, query, f.Limit, (f.P-1)*f.Limit)
	ginx.Dangerous(err)

	total, err := models.TargetCountByFilter(rt.Ctx, query)
	ginx.Dangerous(err)

	models.FillTargetsBeatTime(rt.Redis, hosts)
	now := time.Now().Unix()
	for i := 0; i < len(hosts); i++ {
		if now-hosts[i].BeatTime < 60 {
			hosts[i].TargetUp = 2
		} else if now-hosts[i].BeatTime < 180 {
			hosts[i].TargetUp = 1
		}
	}

	ginx.NewRender(c).Data(gin.H{
		"list":  hosts,
		"total": total,
	}, nil)
}

func (rt *Router) targetGets(c *gin.Context) {
	bgids := strx.IdsInt64ForAPI(ginx.QueryStr(c, "gids", ""), ",")
	query := ginx.QueryStr(c, "query", "")
	limit := ginx.QueryInt(c, "limit", 30)
	downtime := ginx.QueryInt64(c, "downtime", 0)

	order := ginx.QueryStr(c, "order", "ident")
	desc := ginx.QueryBool(c, "desc", false)

	hosts := queryStrListField(c, "hosts", ",", " ", "\n")

	var err error
	if len(bgids) > 0 {
		for _, gid := range bgids {
			if gid > 0 {
				rt.bgroCheck(c, gid)
			}
		}
	} else {
		user := c.MustGet("user").(*models.User)
		if !user.IsAdmin() {
			// 如果是非 admin 用户，全部对象的情况，找到用户有权限的业务组
			var err error
			bgids, err = models.MyBusiGroupIds(rt.Ctx, user.Id)
			ginx.Dangerous(err)

			// 将未分配业务组的对象也加入到列表中
			bgids = append(bgids, 0)
		}
	}

	options := []models.BuildTargetWhereOption{
		models.BuildTargetWhereWithBgids(bgids),
		models.BuildTargetWhereWithQuery(query),
		models.BuildTargetWhereWithHosts(hosts),
	}

	// downtime 筛选：从缓存获取心跳时间，选择较小的集合用 IN 或 NOT IN 过滤
	if downtime != 0 {
		downtimeOpt, hasMatch := rt.downtimeFilter(downtime)
		if !hasMatch {
			ginx.NewRender(c).Data(gin.H{
				"list":  []*models.Target{},
				"total": 0,
			}, nil)
			return
		}
		if downtimeOpt != nil {
			options = append(options, downtimeOpt)
		}
	}

	total, err := models.TargetTotal(rt.Ctx, options...)
	ginx.Dangerous(err)

	list, err := models.TargetGets(rt.Ctx, limit,
		ginx.Offset(c, limit), order, desc, options...)
	ginx.Dangerous(err)

	tgs, err := models.TargetBusiGroupsGetAll(rt.Ctx)
	ginx.Dangerous(err)

	for _, t := range list {
		t.GroupIds = tgs[t.Ident]
	}

	if err == nil {
		now := time.Now()
		cache := make(map[int64]*models.BusiGroup)

		// 从 Redis 补全 BeatTime
		models.FillTargetsBeatTime(rt.Redis, list)

		var keys []string
		for i := 0; i < len(list); i++ {
			ginx.Dangerous(list[i].FillGroup(rt.Ctx, cache))
			keys = append(keys, models.WrapIdent(list[i].Ident))

			if now.Unix()-list[i].BeatTime < 60 {
				list[i].TargetUp = 2
			} else if now.Unix()-list[i].BeatTime < 180 {
				list[i].TargetUp = 1
			}
		}

		if len(keys) > 0 {
			metaMap := make(map[string]*models.HostMeta)
			vals := storage.MGet(context.Background(), rt.Redis, keys)
			for _, value := range vals {
				var meta models.HostMeta
				if value == nil {
					continue
				}
				err := json.Unmarshal(value, &meta)
				if err != nil {
					logger.Warningf("unmarshal %v host meta failed: %v", value, err)
					continue
				}
				metaMap[meta.Hostname] = &meta
			}

			for i := 0; i < len(list); i++ {
				if meta, ok := metaMap[list[i].Ident]; ok {
					list[i].FillMeta(meta)
				} else {
					// 未上报过元数据的主机，cpuNum默认为-1, 用于前端展示 unknown
					list[i].CpuNum = -1
				}
			}
		}

	}

	ginx.NewRender(c).Data(gin.H{
		"list":  list,
		"total": total,
	}, nil)
}

// downtimeFilter 从缓存获取心跳时间，生成 downtime 筛选条件
// 选择匹配集和非匹配集中较小的一方，用 IN 或 NOT IN 来减少 SQL 参数量
// 返回值：
//   - option: 筛选条件，nil 表示所有 target 都符合条件（无需过滤）
//   - hasMatch: 是否有符合条件的 target，false 表示无匹配应返回空结果
func (rt *Router) downtimeFilter(downtime int64) (option models.BuildTargetWhereOption, hasMatch bool) {
	now := time.Now().Unix()
	targets := rt.TargetCache.GetAll()
	var matchIdents, nonMatchIdents []string
	for _, target := range targets {
		matched := false
		if downtime > 0 {
			matched = target.BeatTime < now-downtime
		} else if downtime < 0 {
			matched = target.BeatTime > now+downtime
		}
		if matched {
			matchIdents = append(matchIdents, target.Ident)
		} else {
			nonMatchIdents = append(nonMatchIdents, target.Ident)
		}
	}

	if len(matchIdents) == 0 {
		return nil, false
	}

	if len(nonMatchIdents) == 0 {
		return nil, true
	}

	if len(matchIdents) <= len(nonMatchIdents) {
		return models.BuildTargetWhereWithIdents(matchIdents), true
	}
	return models.BuildTargetWhereExcludeIdents(nonMatchIdents), true
}

func (rt *Router) targetExtendInfoByIdent(c *gin.Context) {
	ident := ginx.QueryStr(c, "ident", "")
	key := models.WrapExtendIdent(ident)
	vals := storage.MGet(context.Background(), rt.Redis, []string{key})
	if len(vals) > 0 {
		extInfo := string(vals[0])
		if extInfo == "null" {
			extInfo = ""
		}
		ginx.NewRender(c).Data(gin.H{
			"extend_info": extInfo,
			"ident":       ident,
		}, nil)
		return
	}
	ginx.NewRender(c).Data(gin.H{
		"extend_info": "",
		"ident":       ident,
	}, nil)
}

// targetGetsByService is polled by every edge/alert instance whenever the target
// statistic changes. Serving it from the center's TargetCache keeps those full
// reloads (target + target_busi_group full scans) off the DB; the cache holds the
// same rows TargetGetsAll returns, refreshed on the same statistic.
//
// Only callers sending from_cache=1 get the cached list. They store the stat
// derived from the list itself (memsto TargetCacheType.syncTargets). Older
// edges store the stat from /v1/n9e/statistic instead, which with several
// centers may come from a center whose cache is newer than the one serving
// the list, latching a stale list. They keep reading the DB: a DB list is
// never older than any center's cached stat, so at worst they reload once more.
//
// engine_name limits the list to the targets of that engine cluster, for edges
// that sync only their own targets (memsto NewTargetCacheOfEngine).
func (rt *Router) targetGetsByService(c *gin.Context) {
	if engineName := c.Query("engine_name"); engineName != "" {
		if rt.TargetCache == nil || c.Query("from_cache") != "1" {
			lst, err := models.TargetGetsOfEngine(rt.Ctx, engineName)
			ginx.NewRender(c).Data(lst, err)
			return
		}

		lst, _, _ := rt.TargetCache.SnapshotOfEngine(engineName)
		ginx.NewRender(c).Data(lst, nil)
		return
	}

	if rt.TargetCache == nil || c.Query("from_cache") != "1" {
		lst, err := models.TargetGetsAll(rt.Ctx)
		ginx.NewRender(c).Data(lst, err)
		return
	}

	lst, _, _ := rt.TargetCache.Snapshot()
	ginx.NewRender(c).Data(lst, nil)
}

func (rt *Router) targetGetTags(c *gin.Context) {
	idents := ginx.QueryStr(c, "idents", "")
	idents = strings.ReplaceAll(idents, ",", " ")
	ignoreHostTag := ginx.QueryBool(c, "ignore_host_tag", false)
	lst, err := models.TargetGetTags(rt.Ctx, strings.Fields(idents), ignoreHostTag, "")
	ginx.NewRender(c).Data(lst, err)
}

type targetTagsForm struct {
	Idents  []string `json:"idents" binding:"required_without=HostIps"`
	HostIps []string `json:"host_ips" binding:"required_without=Idents"`
	Tags    []string `json:"tags" binding:"required"`
}

func (rt *Router) targetBindTagsByFE(c *gin.Context) {
	var f targetTagsForm
	var err error
	var failedResults = make(map[string]string)
	ginx.BindJSON(c, &f)

	if len(f.Idents) == 0 && len(f.HostIps) == 0 {
		ginx.Bomb(http.StatusBadRequest, "idents or host_ips must be provided")
	}
	// Acquire idents by idents and hostIps
	failedResults, f.Idents, err = models.TargetsGetIdentsByIdentsAndHostIps(rt.Ctx, f.Idents, f.HostIps)
	if err != nil {
		bombErr(http.StatusBadRequest, err)
	}

	rt.checkTargetPerm(c, f.Idents)

	ginx.NewRender(c).Data(rt.targetBindTags(f, failedResults))
}

func (rt *Router) targetBindTagsByService(c *gin.Context) {
	var f targetTagsForm
	var err error
	var failedResults = make(map[string]string)
	ginx.BindJSON(c, &f)

	if len(f.Idents) == 0 && len(f.HostIps) == 0 {
		ginx.Bomb(http.StatusBadRequest, "idents or host_ips must be provided")
	}
	// Acquire idents by idents and hostIps
	failedResults, f.Idents, err = models.TargetsGetIdentsByIdentsAndHostIps(rt.Ctx, f.Idents, f.HostIps)
	if err != nil {
		bombErr(http.StatusBadRequest, err)
	}

	ginx.NewRender(c).Data(rt.targetBindTags(f, failedResults))
}

func (rt *Router) targetBindTags(f targetTagsForm, failedIdents map[string]string) (map[string]string, error) {
	// 1. Check tags
	if err := rt.validateTags(f.Tags); err != nil {
		return nil, err
	}

	// 2. Acquire targets by idents
	targets, err := models.TargetsGetByIdents(rt.Ctx, f.Idents)
	if err != nil {
		return nil, err
	}

	// 3. Add tags to targets
	for _, target := range targets {
		if err = rt.addTagsToTarget(target, f.Tags); err != nil {
			failedIdents[target.Ident] = err.Error()
		}
	}

	return failedIdents, nil
}

func (rt *Router) validateTags(tags []string) error {
	for _, tag := range tags {
		arr := strings.Split(tag, "=")
		if len(arr) != 2 {
			return fmt.Errorf("invalid tag format: %s (expected format: key=value)", tag)
		}

		key, value := strings.TrimSpace(arr[0]), strings.TrimSpace(arr[1])
		if key == "" {
			return fmt.Errorf("invalid tag: key is empty in tag %s", tag)
		}
		if value == "" {
			return fmt.Errorf("invalid tag: value is empty in tag %s", tag)
		}

		if strings.Contains(key, ".") {
			return fmt.Errorf("invalid tag key: %s (key cannot contain '.')", key)
		}

		if strings.Contains(key, "-") {
			return fmt.Errorf("invalid tag key: %s (key cannot contain '-')", key)
		}

		if !model.LabelNameRE.MatchString(key) {
			return fmt.Errorf("invalid tag key: %s "+
				"(key must start with a letter or underscore, followed by letters, digits, or underscores)", key)
		}
	}

	return nil
}

func (rt *Router) addTagsToTarget(target *models.Target, tags []string) error {
	for _, tag := range tags {
		tagKey := strings.Split(tag, "=")[0]
		if _, exist := target.TagsMap[tagKey]; exist {
			return fmt.Errorf("duplicate tagkey(%s)", tagKey)
		}
	}

	return target.AddTags(rt.Ctx, tags)
}

func (rt *Router) targetUnbindTagsByFE(c *gin.Context) {
	var f targetTagsForm
	var err error
	var failedResults = make(map[string]string)
	ginx.BindJSON(c, &f)

	if len(f.Idents) == 0 && len(f.HostIps) == 0 {
		ginx.Bomb(http.StatusBadRequest, "idents or host_ips must be provided")
	}
	// Acquire idents by idents and hostIps
	failedResults, f.Idents, err = models.TargetsGetIdentsByIdentsAndHostIps(rt.Ctx, f.Idents, f.HostIps)
	if err != nil {
		bombErr(http.StatusBadRequest, err)
	}

	rt.checkTargetPerm(c, f.Idents)

	ginx.NewRender(c).Data(rt.targetUnbindTags(f, failedResults))
}

func (rt *Router) targetUnbindTagsByService(c *gin.Context) {
	var f targetTagsForm
	var err error
	var failedResults = make(map[string]string)
	ginx.BindJSON(c, &f)

	if len(f.Idents) == 0 && len(f.HostIps) == 0 {
		ginx.Bomb(http.StatusBadRequest, "idents or host_ips must be provided")
	}
	// Acquire idents by idents and hostIps
	failedResults, f.Idents, err = models.TargetsGetIdentsByIdentsAndHostIps(rt.Ctx, f.Idents, f.HostIps)
	if err != nil {
		bombErr(http.StatusBadRequest, err)
	}

	ginx.NewRender(c).Data(rt.targetUnbindTags(f, failedResults))
}

func (rt *Router) targetUnbindTags(f targetTagsForm, failedIdents map[string]string) (map[string]string, error) {
	// 1. Acquire targets by idents
	targets, err := models.TargetsGetByIdents(rt.Ctx, f.Idents)
	if err != nil {
		return nil, err
	}

	// 2. Remove tags from targets
	for _, target := range targets {
		err = target.DelTags(rt.Ctx, f.Tags)
		if err != nil {
			failedIdents[target.Ident] = err.Error()
			continue
		}
	}

	return failedIdents, nil
}

type targetNoteForm struct {
	Idents  []string `json:"idents" binding:"required_without=HostIps"`
	HostIps []string `json:"host_ips" binding:"required_without=Idents"`
	Note    string   `json:"note"`
}

func (rt *Router) targetUpdateNote(c *gin.Context) {
	var f targetNoteForm
	var err error
	var failedResults = make(map[string]string)
	ginx.BindJSON(c, &f)

	if len(f.Idents) == 0 && len(f.HostIps) == 0 {
		ginx.Bomb(http.StatusBadRequest, "idents or host_ips must be provided")
	}

	// Acquire idents by idents and hostIps
	failedResults, f.Idents, err = models.TargetsGetIdentsByIdentsAndHostIps(rt.Ctx, f.Idents, f.HostIps)
	if err != nil {
		bombErr(http.StatusBadRequest, err)
	}

	rt.checkTargetPerm(c, f.Idents)

	ginx.NewRender(c).Data(failedResults, models.TargetUpdateNote(rt.Ctx, f.Idents, f.Note))
}

func (rt *Router) targetUpdateNoteByService(c *gin.Context) {
	var f targetNoteForm
	var err error
	var failedResults = make(map[string]string)
	ginx.BindJSON(c, &f)

	if len(f.Idents) == 0 && len(f.HostIps) == 0 {
		ginx.Bomb(http.StatusBadRequest, "idents or host_ips must be provided")
	}

	// Acquire idents by idents and hostIps
	failedResults, f.Idents, err = models.TargetsGetIdentsByIdentsAndHostIps(rt.Ctx, f.Idents, f.HostIps)
	if err != nil {
		bombErr(http.StatusBadRequest, err)
	}

	ginx.NewRender(c).Data(failedResults, models.TargetUpdateNote(rt.Ctx, f.Idents, f.Note))
}

type targetBgidForm struct {
	Idents  []string `json:"idents" binding:"required_without=HostIps"`
	HostIps []string `json:"host_ips" binding:"required_without=Idents"`
	Bgid    int64    `json:"bgid"`
}

type targetBgidsForm struct {
	Idents  []string `json:"idents" binding:"required_without=HostIps"`
	HostIps []string `json:"host_ips" binding:"required_without=Idents"`
	Bgids   []int64  `json:"bgids"`
	Tags    []string `json:"tags"`
	Action  string   `json:"action"` // add del reset
	Force   bool     `json:"force"`  // 强制执行，跳过采集任务关联检查
}

func haveNeverGroupedIdent(ctx *ctx.Context, idents []string) (bool, error) {
	for _, ident := range idents {
		bgids, err := models.TargetGroupIdsGetByIdent(ctx, ident)
		if err != nil {
			return false, err
		}

		if len(bgids) <= 0 {
			return true, nil
		}
	}

	return false, nil
}

func (rt *Router) targetBindBgids(c *gin.Context) {
	var f targetBgidsForm
	var err error
	var failedResults = make(map[string]string)
	ginx.BindJSON(c, &f)

	if len(f.Idents) == 0 && len(f.HostIps) == 0 {
		ginx.Bomb(http.StatusBadRequest, "idents or host_ips must be provided")
	}

	// Acquire idents by idents and hostIps
	failedResults, f.Idents, err = models.TargetsGetIdentsByIdentsAndHostIps(rt.Ctx, f.Idents, f.HostIps)
	if err != nil {
		bombErr(http.StatusBadRequest, err)
	}

	user := c.MustGet("user").(*models.User)
	if !user.IsAdmin() {
		// 普通用户，检查用户是否有权限操作所有请求的业务组
		existing, _, err := models.SeparateTargetIdents(rt.Ctx, f.Idents)
		ginx.Dangerous(err)
		rt.checkTargetPerm(c, existing)

		var groupIds []int64
		if f.Action == "reset" {
			// 如果是复写，则需要检查用户是否有权限操作机器之前的业务组
			bgids, err := models.TargetGroupIdsGetByIdents(rt.Ctx, f.Idents)
			ginx.Dangerous(err)

			groupIds = append(groupIds, bgids...)
		}
		groupIds = append(groupIds, f.Bgids...)

		for _, bgid := range groupIds {
			bg := BusiGroup(rt.Ctx, bgid)
			can, err := user.CanDoBusiGroup(rt.Ctx, bg, "rw")
			ginx.Dangerous(err)

			if !can {
				ginx.Bomb(http.StatusForbidden, "forbidden")
			}
		}
		isNeverGrouped, checkErr := haveNeverGroupedIdent(rt.Ctx, f.Idents)
		ginx.Dangerous(checkErr)

		if isNeverGrouped {
			can, err := user.CheckPerm(rt.Ctx, "/targets/bind")
			ginx.Dangerous(err)
			if !can {
				ginx.Bomb(http.StatusForbidden, "forbidden")
			}
		}
	}

	switch f.Action {
	case "add":
		ginx.NewRender(c).Data(failedResults, models.TargetBindBgids(rt.Ctx, f.Idents, f.Bgids, f.Tags))
	case "del":
		// 非强制时逐台校验是否满足移出条件，有机器不满足则原样返回且不执行，前端确认后带 force=true 重试。
		if !f.Force {
			blocked, err := rt.TargetBgidChangeCheck(f.Idents, "del", f.Bgids)
			ginx.Dangerous(err)
			if len(blocked) > 0 {
				for ident, msg := range blocked {
					failedResults[ident] = msg
				}
				ginx.NewRender(c).Data(failedResults, nil)
				return
			}
		}
		ginx.NewRender(c).Data(failedResults, models.TargetUnbindBgids(rt.Ctx, f.Idents, f.Bgids))
	case "reset":
		if !f.Force {
			blocked, err := rt.TargetBgidChangeCheck(f.Idents, "reset", f.Bgids)
			ginx.Dangerous(err)
			if len(blocked) > 0 {
				for ident, msg := range blocked {
					failedResults[ident] = msg
				}
				ginx.NewRender(c).Data(failedResults, nil)
				return
			}
		}
		ginx.NewRender(c).Data(failedResults, models.TargetOverrideBgids(rt.Ctx, f.Idents, f.Bgids, f.Tags))
	default:
		ginx.Bomb(http.StatusBadRequest, "invalid action")
	}
}

func (rt *Router) targetUpdateBgidByService(c *gin.Context) {
	var f targetBgidForm
	var err error
	var failedResults = make(map[string]string)
	ginx.BindJSON(c, &f)

	if len(f.Idents) == 0 && len(f.HostIps) == 0 {
		ginx.Bomb(http.StatusBadRequest, "idents or host_ips must be provided")
	}

	// Acquire idents by idents and hostIps
	failedResults, f.Idents, err = models.TargetsGetIdentsByIdentsAndHostIps(rt.Ctx, f.Idents, f.HostIps)
	if err != nil {
		bombErr(http.StatusBadRequest, err)
	}

	ginx.NewRender(c).Data(failedResults, models.TargetOverrideBgids(rt.Ctx, f.Idents, []int64{f.Bgid}, nil))
}

type identsForm struct {
	Idents  []string `json:"idents" binding:"required_without=HostIps"`
	HostIps []string `json:"host_ips" binding:"required_without=Idents"`
	Force   bool     `json:"force"` // 强制执行，跳过采集任务关联检查
}

func (rt *Router) targetDel(c *gin.Context) {
	var f identsForm
	var err error
	var failedResults = make(map[string]string)
	ginx.BindJSON(c, &f)

	if len(f.Idents) == 0 && len(f.HostIps) == 0 {
		ginx.Bomb(http.StatusBadRequest, "idents or host_ips must be provided")
	}

	// Acquire idents by idents and hostIps
	failedResults, f.Idents, err = models.TargetsGetIdentsByIdentsAndHostIps(rt.Ctx, f.Idents, f.HostIps)
	if err != nil {
		bombErr(http.StatusBadRequest, err)
	}

	rt.checkTargetPerm(c, f.Idents)

	// 非强制删除时，先逐台校验是否满足删除条件（如仍被采集任务引用）。
	// 只要有机器不满足，就把它们连同原因一并返回，且不执行任何删除；前端确认后带 force=true 重试。
	if !f.Force {
		if blocked := rt.TargetDeleteCheck(f.Idents); len(blocked) > 0 {
			for ident, msg := range blocked {
				failedResults[ident] = msg
			}
			ginx.NewRender(c).Data(failedResults, nil)
			return
		}
	}

	ginx.NewRender(c).Data(failedResults, models.TargetDel(rt.Ctx, f.Idents, f.Force, rt.TargetDeleteHook))
}

func (rt *Router) targetDelByService(c *gin.Context) {
	var f identsForm
	var err error
	var failedResults = make(map[string]string)
	ginx.BindJSON(c, &f)

	if len(f.Idents) == 0 && len(f.HostIps) == 0 {
		ginx.Bomb(http.StatusBadRequest, "idents or host_ips must be provided")
	}

	// Acquire idents by idents and hostIps
	failedResults, f.Idents, err = models.TargetsGetIdentsByIdentsAndHostIps(rt.Ctx, f.Idents, f.HostIps)
	if err != nil {
		bombErr(http.StatusBadRequest, err)
	}

	ginx.NewRender(c).Data(failedResults, models.TargetDel(rt.Ctx, f.Idents, true, rt.TargetDeleteHook))
}

func (rt *Router) checkTargetPerm(c *gin.Context, idents []string) {
	CheckTargetPerm(rt.Ctx, c, idents)
}

func CheckTargetPerm(ctx *ctx.Context, c *gin.Context, idents []string) {
	user := c.MustGet("user").(*models.User)
	nopri, err := user.NopriIdents(ctx, idents)
	ginx.Dangerous(err)

	if len(nopri) > 0 {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}
}

// targetsOfAlertRule serves edge / standalone alert nodes the "host rule ->
// target idents" map for their engine. The response shape is
// {engine_name: {rule_id: [ident...]}} with at most the requested engine as key;
// an engine with no bound targets gets an empty object.
//
// The center's own alert engine already keeps this map in memory
// (memsto.TargetsOfAlertRuleCacheType, refreshed only when rules / group
// bindings / targets change), so the handler answers from that cache. The old
// path recomputed everything on each request: one target-table scan per host
// rule, for every engine, and then threw away all but one engine — with many
// rules and hosts that took longer than the edge's CenterApi timeout and the
// edge crash-looped at startup. The DB path is kept only as a fallback for
// embedders that never wired the cache.
func (rt *Router) targetsOfAlertRule(c *gin.Context) {
	engineName := ginx.QueryStr(c, "engine_name", "")
	ret := make(map[string]map[int64][]string)

	if rt.TargetsOfAlertRuleCache != nil {
		if m, has := rt.TargetsOfAlertRuleCache.GetByEngine(engineName); has {
			ret[engineName] = m
		}
		ginx.NewRender(c).Data(ret, nil)
		return
	}

	m, err := models.GetTargetsOfHostAlertRule(rt.Ctx, engineName)
	for en, v := range m {
		if en != engineName {
			continue
		}

		ret[en] = make(map[int64][]string)
		for rid, idents := range v {
			ret[en][rid] = idents
		}
	}

	ginx.NewRender(c).Data(ret, err)
}

func CheckTargetsExistByIndent(ctx *ctx.Context, idents []string) error {
	notExists, err := models.TargetNoExistIdents(ctx, idents)
	if err != nil {
		return err
	}

	if len(notExists) > 0 {
		return errors.New("targets not exist: " + strings.Join(notExists, ", "))
	}

	return nil
}

func (rt *Router) checkTargetsExistByIndent(idents []string) {
	err := CheckTargetsExistByIndent(rt.Ctx, idents)
	ginx.Dangerous(err)
}

func (rt *Router) targetsOfHostQuery(c *gin.Context) {
	var queries []models.HostQuery
	ginx.BindJSON(c, &queries)

	hostsQuery := models.GetHostsQuery(queries)
	session := models.TargetFilterQueryBuild(rt.Ctx, hostsQuery, 0, 0)
	var lst []*models.Target
	err := session.Find(&lst).Error
	if err != nil {
		bombErr(http.StatusInternalServerError, err)
	}

	ginx.NewRender(c).Data(lst, nil)
}

func (rt *Router) targetStats(c *gin.Context) {
	bgids := strx.IdsInt64ForAPI(ginx.QueryStr(c, "gids", ""), ",")

	var err error
	if len(bgids) > 0 {
		for _, gid := range bgids {
			if gid > 0 {
				rt.bgroCheck(c, gid)
			}
		}
	} else {
		user := c.MustGet("user").(*models.User)
		if !user.IsAdmin() {
			bgids, err = models.MyBusiGroupIds(rt.Ctx, user.Id)
			ginx.Dangerous(err)
			bgids = append(bgids, 0)
		}
	}

	targets := rt.TargetCache.GetAll()
	now := time.Now().Unix()

	var count, aliveCount, deadCount int64
	memUsage := map[string]int64{"-1": 0, "20": 0, "40": 0, "60": 0, "80": 0, "100": 0}
	cpuUsage := map[string]int64{"-1": 0, "20": 0, "40": 0, "60": 0, "80": 0, "100": 0}
	versions := make(map[string]int64)

	bgidSet := make(map[int64]struct{}, len(bgids))
	for _, gid := range bgids {
		bgidSet[gid] = struct{}{}
	}
	hasBgidFilter := len(bgids) > 0

	for _, t := range targets {
		if hasBgidFilter {
			matched := false
			if _, ok := bgidSet[0]; ok && len(t.GroupIds) == 0 {
				matched = true
			}
			if !matched {
				for _, gid := range t.GroupIds {
					if _, ok := bgidSet[gid]; ok {
						matched = true
						break
					}
				}
			}
			if !matched {
				continue
			}
		}

		count++

		if now-t.BeatTime < 180 {
			aliveCount++
		} else {
			deadCount++
		}

		if t.CpuNum <= 0 {
			cpuUsage["-1"]++
			memUsage["-1"]++
		} else {
			cpuUsage[usageBucket(t.CpuUtil)]++
			memUsage[usageBucket(t.MemUtil)]++
		}

		ver := t.AgentVersion
		if ver == "" {
			ver = "unknown"
		}
		versions[ver]++
	}

	ginx.NewRender(c).Data(gin.H{
		"count":       count,
		"alive_count": aliveCount,
		"dead_count":  deadCount,
		"mem_usage":   memUsage,
		"cpu_usage":   cpuUsage,
		"versions":    versions,
	}, nil)
}

func usageBucket(val float64) string {
	switch {
	case val < 20:
		return "20"
	case val < 40:
		return "40"
	case val < 60:
		return "60"
	case val < 80:
		return "80"
	default:
		return "100"
	}
}

func (rt *Router) targetUpdate(c *gin.Context) {
	var f idents.TargetUpdate
	ginx.BindJSON(c, &f)

	// Hosts that do not exist yet are registered by this call, only admins pass the check for them.
	rt.checkTargetPerm(c, f.Lst)

	ginx.NewRender(c).Message(rt.IdentSet.UpdateTargets(f.Lst, f.Now))
}
