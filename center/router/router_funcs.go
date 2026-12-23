package router

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/ginx"

	"github.com/gin-gonic/gin"
	"gorm.io/gorm"
)

const defaultLimit = 300

func (rt *Router) statistic(c *gin.Context) {
	name := ginx.QueryStr(c, "name")
	var model interface{}
	var err error
	var statistics *models.Statistics
	switch name {
	case "alert_mute":
		model = models.AlertMute{}
	case "alert_rule":
		model = models.AlertRule{}
	case "alert_subscribe":
		model = models.AlertSubscribe{}
	case "busi_group":
		model = models.BusiGroup{}
	case "recording_rule":
		model = models.RecordingRule{}
	case "target":
		// Answer from the center's TargetCache rather than running
		// count(*)/max(update_at) over the target table for every edge poll.
		// It is only a change signal: with several centers the edge's next
		// /v1/n9e/targets call may hit a center whose cache is at another
		// stat, so the edge stores the stat derived from the list it actually
		// received (see memsto TargetCacheType.syncTargets). Older edges that
		// store this stat as is get the list from the DB instead (see
		// targetGetsByService), which is never older than a cached stat.
		//
		// engine_name comes from an edge that syncs only its own targets: the
		// stat then covers just the targets of that engine cluster.
		if engineName := ginx.QueryStr(c, "engine_name", ""); engineName != "" {
			if rt.TargetCache != nil {
				total, lastUpdated := rt.TargetCache.StatOfEngine(engineName)
				ginx.NewRender(c).Data(&models.Statistics{Total: total, LastUpdated: lastUpdated}, nil)
				return
			}
			statistics, err = models.TargetStatisticsOfEngine(rt.Ctx, engineName)
			ginx.NewRender(c).Data(statistics, err)
			return
		}
		if rt.TargetCache != nil {
			total, lastUpdated := rt.TargetCache.Stat()
			ginx.NewRender(c).Data(&models.Statistics{Total: total, LastUpdated: lastUpdated}, nil)
			return
		}
		model = models.Target{}
	case "user":
		model = models.User{}
	case "user_group":
		model = models.UserGroup{}
	case "notify_rule":
		model = models.NotifyRule{}
	case "notify_channel":
		model = models.NotifyChannel{}
	case "event_pipeline":
		statistics, err = models.EventPipelineStatistics(rt.Ctx)
		ginx.NewRender(c).Data(statistics, err)
		return
	case "datasource":
		// datasource update_at is different from others
		statistics, err = models.DatasourceStatistics(rt.Ctx)
		ginx.NewRender(c).Data(statistics, err)
		return
	case "user_variable":
		statistics, err = models.ConfigsUserVariableStatistics(rt.Ctx)
		ginx.NewRender(c).Data(statistics, err)
		return
	case "cval":
		statistics, err = models.ConfigCvalStatistics(rt.Ctx)
		ginx.NewRender(c).Data(statistics, err)
		return
	case "message_template":
		statistics, err = models.MessageTemplateStatistics(rt.Ctx)
		ginx.NewRender(c).Data(statistics, err)
		return
	default:
		ginx.Bomb(http.StatusBadRequest, "invalid name")
	}

	statistics, err = models.StatisticsGet(rt.Ctx, model)
	ginx.NewRender(c).Data(statistics, err)
}

func queryDatasourceIds(c *gin.Context) []int64 {
	datasourceIds := ginx.QueryStr(c, "datasource_ids", "")
	datasourceIds = strings.ReplaceAll(datasourceIds, ",", " ")
	idsStr := strings.Fields(datasourceIds)
	ids := make([]int64, len(idsStr))
	for i, idStr := range idsStr {
		id, _ := strconv.ParseInt(idStr, 10, 64)
		ids[i] = id
	}
	return ids
}

func queryStrListField(c *gin.Context, fieldName string, sep ...string) []string {
	str := ginx.QueryStr(c, fieldName, "")
	if str == "" {
		return nil
	}

	lst := []string{str}
	for _, s := range sep {
		var newLst []string
		for _, str := range lst {
			newLst = append(newLst, strings.Split(str, s)...)
		}
		lst = newLst
	}
	return lst
}

type idsForm struct {
	Ids               []int64 `json:"ids"`
	IsSyncToFlashDuty bool    `json:"is_sync_to_flashduty"`
}

func (f idsForm) Verify() {
	if len(f.Ids) == 0 {
		ginx.Bomb(http.StatusBadRequest, "ids empty")
	}
}

// batchFieldsCheck rejects batch updates of the columns that identify a row or
// tell which busi group owns it. gorm takes both column names and Go field
// names as map keys and writes an unknown key as a raw identifier, so the keys
// are resolved through the schema instead of being compared as strings.
func (rt *Router) batchFieldsCheck(c *gin.Context, model interface{}, fields map[string]interface{}) {
	stmt := &gorm.Statement{DB: models.DB(rt.Ctx)}
	ginx.Dangerous(stmt.Parse(model))

	readonly := []string{"id", "group_id", "create_at", "create_by"}
	for name := range fields {
		field := stmt.Schema.LookUpField(name)
		if field == nil || slices.Contains(readonly, field.DBName) {
			bombI18n(c, http.StatusBadRequest, "field %s can not be updated in batch", name)
		}
	}
}

func User(ctx *ctx.Context, id int64) *models.User {
	obj, err := models.UserGetById(ctx, id)
	ginx.Dangerous(err)

	if obj == nil {
		ginx.Bomb(http.StatusNotFound, "No such user")
	}

	return obj
}

func UserGroup(ctx *ctx.Context, id int64) *models.UserGroup {
	obj, err := models.UserGroupGetById(ctx, id)
	ginx.Dangerous(err)

	if obj == nil {
		ginx.Bomb(http.StatusNotFound, "No such UserGroup")
	}

	bgids, err := models.BusiGroupIds(ctx, []int64{id})
	ginx.Dangerous(err)

	obj.BusiGroups, err = models.BusiGroupGetByIds(ctx, bgids)
	ginx.Dangerous(err)

	return obj
}

func BusiGroup(ctx *ctx.Context, id int64) *models.BusiGroup {
	obj, err := models.BusiGroupGetById(ctx, id)
	ginx.Dangerous(err)

	if obj == nil {
		ginx.Bomb(http.StatusNotFound, "No such BusiGroup")
	}

	return obj
}

func Dashboard(ctx *ctx.Context, id int64) *models.Dashboard {
	obj, err := models.DashboardGet(ctx, "id=?", id)
	ginx.Dangerous(err)

	if obj == nil {
		ginx.Bomb(http.StatusNotFound, "No such dashboard")
	}

	return obj
}

type DoneIdsReply struct {
	Err string `json:"err"`
	Dat struct {
		List []int64 `json:"list"`
	} `json:"dat"`
}

type TaskCreateReply struct {
	Err string `json:"err"`
	Dat int64  `json:"dat"` // task.id
}

func Username(c *gin.Context) string {
	username := c.GetString(gin.AuthUserKey)
	if username == "" {
		user := c.MustGet("user").(*models.User)
		username = user.Username
	}
	return username
}

func HasPermission(ctx *ctx.Context, c *gin.Context, sourceType, sourceId string, isAnonymousAccess bool) bool {
	if sourceType == "event" && isAnonymousAccess {
		return true
	}

	// 尝试从请求中获取 __token 参数
	token := ginx.QueryStr(c, "__token", "")

	// 如果有 __token 参数，验证其合法性
	if token != "" {
		return ValidateSourceToken(ctx, sourceType, sourceId, token)
	}

	return false
}

func ValidateSourceToken(ctx *ctx.Context, sourceType, sourceId, token string) bool {
	if token == "" {
		return false
	}

	// 根据源类型、源ID和令牌获取源令牌记录
	sourceToken, err := models.GetSourceTokenBySource(ctx, sourceType, sourceId, token)
	if err != nil {
		return false
	}

	// 检查令牌是否过期
	if sourceToken.IsExpired() {
		return false
	}

	return true
}
