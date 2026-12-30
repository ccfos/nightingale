package router

import (
	"net/http"
	"sort"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/ccfos/nightingale/v6/pkg/strx"

	"github.com/gin-gonic/gin"
	"github.com/toolkits/pkg/str"
)

func (rt *Router) taskTplGets(c *gin.Context) {
	query := ginx.QueryStr(c, "query", "")
	limit := ginx.QueryInt(c, "limit", 20)
	groupId := ginx.UrlParamInt64(c, "id")
	authLevels := parseAuthLevels(ginx.QueryStr(c, "auth_level", ""))

	total, err := models.TaskTplTotal(rt.Ctx, []int64{groupId}, query, authLevels)
	ginx.Dangerous(err)

	list, err := models.TaskTplGets(rt.Ctx, []int64{groupId}, query, authLevels, limit, ginx.Offset(c, limit))
	ginx.Dangerous(err)
	models.FillUpdateByNicknames(rt.Ctx, list)

	ginx.NewRender(c).Data(gin.H{
		"total": total,
		"list":  list,
	}, nil)
}

func (rt *Router) taskTplGetsByGids(c *gin.Context) {
	query := ginx.QueryStr(c, "query", "")
	limit := ginx.QueryInt(c, "limit", 20)

	gids := strx.IdsInt64ForAPI(ginx.QueryStr(c, "gids", ""), ",")
	if len(gids) > 0 {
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

	authLevels := parseAuthLevels(ginx.QueryStr(c, "auth_level", ""))

	total, err := models.TaskTplTotal(rt.Ctx, gids, query, authLevels)
	ginx.Dangerous(err)

	list, err := models.TaskTplGets(rt.Ctx, gids, query, authLevels, limit, ginx.Offset(c, limit))
	ginx.Dangerous(err)
	models.FillUpdateByNicknames(rt.Ctx, list)

	ginx.NewRender(c).Data(gin.H{
		"total": total,
		"list":  list,
	}, nil)
}

func (rt *Router) taskTplGet(c *gin.Context) {
	tid := ginx.UrlParamInt64(c, "tid")

	tpl, err := models.TaskTplGet(rt.Ctx, "id = ?", tid)
	ginx.Dangerous(err)

	if tpl == nil {
		ginx.Bomb(404, "no such task template")
	}

	rt.bgroCheck(c, tpl.GroupId)

	hosts, err := tpl.Hosts(rt.Ctx)

	ginx.NewRender(c).Data(gin.H{
		"tpl":   tpl,
		"hosts": hosts,
	}, err)
}

func (rt *Router) taskTplGetByService(c *gin.Context) {
	tid := ginx.UrlParamInt64(c, "tid")

	tpl, err := models.TaskTplGetById(rt.Ctx, tid)
	ginx.Dangerous(err)

	if tpl == nil {
		ginx.Bomb(404, "no such task template")
	}

	ginx.NewRender(c).Data(tpl, err)
}

func (rt *Router) taskTplGetsByService(c *gin.Context) {
	ginx.NewRender(c).Data(models.TaskTplGetAll(rt.Ctx))
}

func (rt *Router) taskTplStatistics(c *gin.Context) {
	ginx.NewRender(c).Data(models.TaskTplStatistics(rt.Ctx))
}

type taskTplForm struct {
	Title     string   `json:"title" binding:"required"`
	Batch     int      `json:"batch"`
	Tolerance int      `json:"tolerance"`
	Timeout   int      `json:"timeout"`
	Pause     string   `json:"pause"`
	Script    string   `json:"script"`
	Args      string   `json:"args"`
	Tags      []string `json:"tags"`
	Account   string   `json:"account"`
	AuthLevel int      `json:"auth_level"` // AI 任务授权等级：0=关闭，1/2/3=对应授权等级
	Hosts     []string `json:"hosts"`
}

func (f *taskTplForm) Verify() {
	// 传入的 f.Hosts 可能是 []string{"", "a", "b"}，需要过滤掉空字符串
	args := make([]string, 0, len(f.Hosts))
	for _, ident := range f.Hosts {
		if strings.TrimSpace(ident) != "" {
			args = append(args, strings.TrimSpace(ident))
		}
	}

	f.Hosts = args

	if f.AuthLevel < 0 || f.AuthLevel > 3 {
		ginx.Bomb(http.StatusBadRequest, "auth_level invalid, expect 0/1/2/3")
	}
}

func (rt *Router) taskTplAdd(c *gin.Context) {
	if !rt.Ibex.Enable {
		bombI18n(c, 400, "This functionality has not been enabled. Please contact the system administrator to activate it.")
		return
	}

	var f taskTplForm
	ginx.BindJSON(c, &f)
	f.Verify()

	user := c.MustGet("user").(*models.User)
	now := time.Now().Unix()

	rt.checkTargetsExistByIndent(f.Hosts)

	sort.Strings(f.Tags)

	tpl := &models.TaskTpl{
		GroupId:   ginx.UrlParamInt64(c, "id"),
		Title:     f.Title,
		Batch:     f.Batch,
		Tolerance: f.Tolerance,
		Timeout:   f.Timeout,
		Pause:     f.Pause,
		Script:    f.Script,
		Args:      f.Args,
		Tags:      strings.Join(f.Tags, " ") + " ",
		Account:   f.Account,
		AuthLevel: f.AuthLevel,
		CreateBy:  user.Username,
		UpdateBy:  user.Username,
		CreateAt:  now,
		UpdateAt:  now,
	}

	ginx.NewRender(c).Message(tpl.Save(rt.Ctx, f.Hosts))
}

func (rt *Router) taskTplPut(c *gin.Context) {
	tid := ginx.UrlParamInt64(c, "tid")

	tpl, err := models.TaskTplGet(rt.Ctx, "id = ?", tid)
	ginx.Dangerous(err)

	if tpl == nil {
		ginx.NewRender(c).Message("no such task template")
		return
	}

	rt.bgrwCheck(c, tpl.GroupId)

	user := c.MustGet("user").(*models.User)

	var f taskTplForm
	ginx.BindJSON(c, &f)
	f.Verify()

	rt.checkTargetsExistByIndent(f.Hosts)

	sort.Strings(f.Tags)

	tpl.Title = f.Title
	tpl.Batch = f.Batch
	tpl.Tolerance = f.Tolerance
	tpl.Timeout = f.Timeout
	tpl.Pause = f.Pause
	tpl.Script = f.Script
	tpl.Args = f.Args
	tpl.Tags = strings.Join(f.Tags, " ") + " "
	tpl.Account = f.Account
	tpl.AuthLevel = f.AuthLevel
	tpl.UpdateBy = user.Username
	tpl.UpdateAt = time.Now().Unix()

	ginx.NewRender(c).Message(tpl.Update(rt.Ctx, f.Hosts))
}

func (rt *Router) taskTplDel(c *gin.Context) {
	tid := ginx.UrlParamInt64(c, "tid")

	tpl, err := models.TaskTplGet(rt.Ctx, "id = ?", tid)
	ginx.Dangerous(err)

	if tpl == nil {
		ginx.NewRender(c).Message(nil)
		return
	}

	rt.bgrwCheck(c, tpl.GroupId)

	ids, err := models.GetAlertRuleIdsByTaskId(rt.Ctx, tid)
	ginx.Dangerous(err)
	if len(ids) > 0 {
		ginx.NewRender(c).Message("can't del this task tpl, used by alert rule ids(%v) ", ids)
		return
	}

	ginx.NewRender(c).Message(tpl.Del(rt.Ctx))
}

type tplTagsForm struct {
	Ids  []int64  `json:"ids" binding:"required"`
	Tags []string `json:"tags" binding:"required"`
}

func (f *tplTagsForm) Verify() {
	if len(f.Ids) == 0 {
		ginx.Bomb(http.StatusBadRequest, "arg(ids) empty")
	}

	if len(f.Tags) == 0 {
		ginx.Bomb(http.StatusBadRequest, "arg(tags) empty")
	}

	newTags := make([]string, 0, len(f.Tags))
	for i := 0; i < len(f.Tags); i++ {
		tag := strings.TrimSpace(f.Tags[i])
		if tag == "" {
			continue
		}

		if str.Dangerous(tag) {
			ginx.Bomb(http.StatusBadRequest, "arg(tags) invalid")
		}

		newTags = append(newTags, tag)
	}

	f.Tags = newTags
	if len(f.Tags) == 0 {
		ginx.Bomb(http.StatusBadRequest, "arg(tags) empty")
	}
}

// writableTaskTpls loads the templates to edit, skipping missing ones, and
// requires write permission on the busi group of every one of them.
func (rt *Router) writableTaskTpls(c *gin.Context, ids []int64) []*models.TaskTpl {
	tpls := make([]*models.TaskTpl, 0, len(ids))
	bgids := make([]int64, 0, len(ids))
	for i := 0; i < len(ids); i++ {
		tpl, err := models.TaskTplGet(rt.Ctx, "id = ?", ids[i])
		ginx.Dangerous(err)

		if tpl == nil {
			continue
		}

		tpls = append(tpls, tpl)
		bgids = append(bgids, tpl.GroupId)
	}
	rt.bgrwChecks(c, bgids)

	return tpls
}

func (rt *Router) taskTplBindTags(c *gin.Context) {
	var f tplTagsForm
	ginx.BindJSON(c, &f)
	f.Verify()

	username := c.MustGet("username").(string)

	for _, tpl := range rt.writableTaskTpls(c, f.Ids) {
		ginx.Dangerous(tpl.AddTags(rt.Ctx, f.Tags, username))
	}

	ginx.NewRender(c).Message(nil)
}

func (rt *Router) taskTplUnbindTags(c *gin.Context) {
	var f tplTagsForm
	ginx.BindJSON(c, &f)
	f.Verify()

	username := c.MustGet("username").(string)

	for _, tpl := range rt.writableTaskTpls(c, f.Ids) {
		ginx.Dangerous(tpl.DelTags(rt.Ctx, f.Tags, username))
	}

	ginx.NewRender(c).Message(nil)
}
