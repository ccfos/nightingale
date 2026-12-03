package router

import (
	"errors"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ginx"

	"github.com/gin-gonic/gin"
)

const EMBEDDEDDASHBOARD = "embedded-dashboards"

func (rt *Router) configsGet(c *gin.Context) {
	prefix := ginx.QueryStr(c, "prefix", "")
	limit := ginx.QueryInt(c, "limit", 10)
	configs, err := models.ConfigsGets(rt.Ctx, prefix, limit, ginx.Offset(c, limit))
	if err == nil {
		models.FillUpdateByNicknames(rt.Ctx, configs)
	}
	ginx.NewRender(c).Data(configs, err)
}

func (rt *Router) configGet(c *gin.Context) {
	id := ginx.UrlParamInt64(c, "id")
	configs, err := models.ConfigGet(rt.Ctx, id)
	ginx.NewRender(c).Data(configs, err)
}

func (rt *Router) configGetAll(c *gin.Context) {
	config, err := models.ConfigsGetAll(rt.Ctx)
	ginx.NewRender(c).Data(config, err)
}

func (rt *Router) configGetByKey(c *gin.Context) {
	config, err := models.ConfigsGet(rt.Ctx, ginx.QueryStr(c, "key"))
	ginx.NewRender(c).Data(config, err)
}

func (rt *Router) configPutByKey(c *gin.Context) {
	var f models.Configs
	ginx.BindJSON(c, &f)
	username := c.MustGet("username").(string)
	ginx.NewRender(c).Message(models.ConfigsSetWithUname(rt.Ctx.WithContext(c.Request.Context()), f.Ckey, f.Cval, username))
}

func (rt *Router) passwordPolicyGet(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	policy, err := models.GetPasswordPolicy(rt.Ctx)
	if errors.Is(err, models.ErrStoredPasswordPolicy) {
		ginx.NewRender(c).Data(struct {
			models.PasswordPolicy
			NeedsRepair bool `json:"needs_repair"`
		}{policy, true}, nil)
		return
	}
	ginx.NewRender(c).Data(policy, err)
}

func (rt *Router) embeddedDashboardsGet(c *gin.Context) {
	config, err := models.ConfigsGet(rt.Ctx, EMBEDDEDDASHBOARD)
	ginx.NewRender(c).Data(config, err)
}

func (rt *Router) embeddedDashboardsPut(c *gin.Context) {
	var f models.Configs
	ginx.BindJSON(c, &f)
	username := c.MustGet("username").(string)
	ginx.NewRender(c).Message(models.ConfigsSetWithUname(rt.Ctx, EMBEDDEDDASHBOARD, f.Cval, username))
}

func (rt *Router) configsDel(c *gin.Context) {
	var f idsForm
	ginx.BindJSON(c, &f)
	ginx.NewRender(c).Message(models.ConfigsDel(rt.Ctx.WithContext(c.Request.Context()), f.Ids))
}

func (rt *Router) configsPut(c *gin.Context) { //for APIForService
	var arr []models.Configs
	ginx.BindJSON(c, &arr)
	username := c.GetString("user")
	if username == "" {
		username = "default"
	}
	now := time.Now().Unix()
	for i := 0; i < len(arr); i++ {
		arr[i].UpdateBy = username
		arr[i].UpdateAt = now
		ginx.Dangerous(arr[i].Update(rt.Ctx.WithContext(c.Request.Context())))
	}

	ginx.NewRender(c).Message(nil)
}

func (rt *Router) configsPost(c *gin.Context) { //for APIForService
	var arr []models.Configs
	ginx.BindJSON(c, &arr)
	username := c.GetString("user")
	if username == "" {
		username = "default"
	}
	now := time.Now().Unix()
	for i := 0; i < len(arr); i++ {
		arr[i].CreateBy = username
		arr[i].UpdateBy = username
		arr[i].CreateAt = now
		arr[i].UpdateAt = now
		ginx.Dangerous(arr[i].Add(rt.Ctx.WithContext(c.Request.Context())))
	}

	ginx.NewRender(c).Message(nil)
}
