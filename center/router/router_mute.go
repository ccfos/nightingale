package router

import (
	"net/http"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/alert/common"
	"github.com/ccfos/nightingale/v6/alert/mute"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/ccfos/nightingale/v6/pkg/strx"

	"github.com/gin-gonic/gin"
	"github.com/toolkits/pkg/logger"
)

// Return all, front-end search and paging
func (rt *Router) alertMuteGetsByBG(c *gin.Context) {
	bgid := ginx.UrlParamInt64(c, "id")
	prods := strings.Fields(ginx.QueryStr(c, "prods", ""))
	query := ginx.QueryStr(c, "query", "")
	expired := ginx.QueryInt(c, "expired", -1)
	lst, err := models.AlertMuteGets(rt.Ctx, prods, bgid, -1, expired, query)
	if err == nil {
		models.FillUpdateByNicknames(rt.Ctx, lst)
	}

	ginx.NewRender(c).Data(lst, err)
}

func (rt *Router) alertMuteGetsByGids(c *gin.Context) {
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

	lst, err := models.AlertMuteGetsByBGIds(rt.Ctx, gids)
	if err == nil {
		models.FillUpdateByNicknames(rt.Ctx, lst)
	}

	ginx.NewRender(c).Data(lst, err)
}

func (rt *Router) alertMuteGets(c *gin.Context) {
	prods := strings.Fields(ginx.QueryStr(c, "prods", ""))
	bgid := ginx.QueryInt64(c, "bgid", -1)
	query := ginx.QueryStr(c, "query", "")
	disabled := ginx.QueryInt(c, "disabled", -1)
	expired := ginx.QueryInt(c, "expired", -1)
	lst, err := models.AlertMuteGets(rt.Ctx, prods, bgid, disabled, expired, query)
	if err == nil {
		models.FillUpdateByNicknames(rt.Ctx, lst)
	}

	ginx.NewRender(c).Data(lst, err)
}

func (rt *Router) activeAlertMuteGets(c *gin.Context) {
	lst, err := models.AlertMuteGetsAll(rt.Ctx)
	ginx.NewRender(c).Data(lst, err)
}

func (rt *Router) alertMuteAdd(c *gin.Context) {

	var f models.AlertMute
	ginx.BindJSON(c, &f)

	username := c.MustGet("username").(string)
	f.CreateBy = username
	f.UpdateBy = username
	f.GroupId = ginx.UrlParamInt64(c, "id")

	ginx.Dangerous(f.Add(rt.Ctx))
	ginx.NewRender(c).Data(f.Id, nil)
}

type MuteTestForm struct {
	EventId       int64            `json:"event_id" binding:"required"`
	AlertMute     models.AlertMute `json:"config" binding:"required"`
	PassTimeCheck bool             `json:"pass_time_check"`
}

func (rt *Router) alertMuteTryRun(c *gin.Context) {
	var f MuteTestForm
	ginx.BindJSON(c, &f)
	ginx.Dangerous(f.AlertMute.Verify())

	hisEvent, err := models.AlertHisEventGetById(rt.Ctx, f.EventId)
	ginx.Dangerous(err)

	if hisEvent == nil {
		ginx.Bomb(http.StatusNotFound, "event not found")
	}

	curEvent := *hisEvent.ToCur()
	curEvent.SetTagsMap()

	if f.PassTimeCheck {
		f.AlertMute.MuteTimeType = models.Periodic
		f.AlertMute.PeriodicMutesJson = []models.PeriodicMute{
			{
				EnableDaysOfWeek: "0 1 2 3 4 5 6",
				EnableStime:      "00:00",
				EnableEtime:      "00:00",
			},
		}
	}

	match, err := mute.MatchMute(&curEvent, &f.AlertMute)
	if err != nil {
		bombMsg(http.StatusBadRequest, translate(c, err.Error()))
	}

	if !match {
		ginx.NewRender(c).Data("event not match mute", nil)
		return
	}

	ginx.NewRender(c).Data("event match mute", nil)
}

// Preview events (alert_cur_event) that match the mute strategy based on the following criteria:
// business group ID (group_id, group_id), product (prod, rule_prod),
// alert event severity (severities, severity), and event tags (tags, tags).
// For products of type not 'host', also consider the category (cate, cate) and datasource ID (datasource_ids, datasource_id).
func (rt *Router) alertMutePreview(c *gin.Context) {
	//Generally the match of events would be less.

	var f models.AlertMute
	ginx.BindJSON(c, &f)
	f.GroupId = ginx.UrlParamInt64(c, "id")
	ginx.Dangerous(f.Verify()) //verify and parse tags json to ITags
	events, err := models.AlertCurEventGetsFromAlertMute(rt.Ctx, &f)
	ginx.Dangerous(err)

	matchEvents := make([]*models.AlertCurEvent, 0, len(events))
	for i := 0; i < len(events); i++ {
		events[i].DB2Mem()
		if common.MatchTags(events[i].TagsMap, f.ITags) {
			matchEvents = append(matchEvents, events[i])
		}
	}
	ginx.NewRender(c).Data(matchEvents, err)

}

func (rt *Router) alertMuteAddByService(c *gin.Context) {
	var f models.AlertMute
	ginx.BindJSON(c, &f)

	err := f.Add(rt.Ctx)
	ginx.NewRender(c).Data(f.Id, err)
}

func (rt *Router) alertMuteDelByService(c *gin.Context) {
	var f idsForm
	ginx.BindJSON(c, &f)
	f.Verify()

	ginx.NewRender(c).Message(models.AlertMuteDel(rt.Ctx, f.Ids))
}

func (rt *Router) alertMuteDel(c *gin.Context) {
	var f idsForm
	ginx.BindJSON(c, &f)
	f.Verify()

	// param(busiGroupId) for protect
	ginx.NewRender(c).Message(models.AlertMuteDel(rt.Ctx, f.Ids, ginx.UrlParamInt64(c, "id")))
}

// alertMuteGet returns the alert mute by ID
func (rt *Router) alertMuteGet(c *gin.Context) {
	amid := ginx.UrlParamInt64(c, "amid")
	am, err := models.AlertMuteGetById(rt.Ctx, amid)
	ginx.Dangerous(err)

	if am == nil {
		ginx.NewRender(c, http.StatusNotFound).Message("No such AlertMute")
		return
	}

	rt.bgroCheck(c, am.GroupId)

	ginx.NewRender(c).Data(am, nil)
}

func (rt *Router) alertMutePutByFE(c *gin.Context) {
	var f models.AlertMute
	ginx.BindJSON(c, &f)

	amid := ginx.UrlParamInt64(c, "amid")
	am, err := models.AlertMuteGetById(rt.Ctx, amid)
	ginx.Dangerous(err)

	if am == nil {
		ginx.NewRender(c, http.StatusNotFound).Message("No such AlertMute")
		return
	}

	rt.bgrwCheck(c, am.GroupId)

	f.UpdateBy = c.MustGet("username").(string)
	ginx.NewRender(c).Message(am.Update(rt.Ctx, f))
}

type alertMuteFieldForm struct {
	Ids    []int64                `json:"ids"`
	Fields map[string]interface{} `json:"fields"`
}

type alertMuteBatchDeleteForm struct {
	GroupIds  []int64 `json:"group_ids"`
	Timestamp int64   `json:"timestamp" binding:"required"`
}

func (rt *Router) alertMuteBatchDelete(c *gin.Context) {
	var f alertMuteBatchDeleteForm
	ginx.BindJSON(c, &f)

	if f.Timestamp == 0 {
		ginx.Bomb(http.StatusBadRequest, "timestamp parameter is required")
		return
	}

	user := c.MustGet("user").(*models.User)

	go func() {
		limit := 1000
		for {
			n, err := models.AlertMuteBatchDelete(rt.Ctx, f.Timestamp, f.GroupIds, limit)
			if err != nil {
				logger.Errorf("Failed to delete alert mutes: operator=%s, timestamp=%d, group_ids=%v, error=%v",
					user.Username, f.Timestamp, f.GroupIds, err)
				break
			}
			logger.Debugf("Successfully deleted alert mutes: operator=%s, timestamp=%d, group_ids=%v, deleted=%d",
				user.Username, f.Timestamp, f.GroupIds, n)
			if n < int64(limit) {
				break
			}

			time.Sleep(100 * time.Millisecond)
		}
	}()
	ginx.NewRender(c).Data("Alert mutes deletion started", nil)
}

func (rt *Router) alertMutePutFields(c *gin.Context) {
	var f alertMuteFieldForm
	ginx.BindJSON(c, &f)

	if len(f.Fields) == 0 {
		ginx.Bomb(http.StatusBadRequest, "fields empty")
	}

	rt.batchFieldsCheck(c, &models.AlertMute{}, f.Fields)

	f.Fields["update_by"] = c.MustGet("username").(string)
	f.Fields["update_at"] = time.Now().Unix()

	mutes := make([]*models.AlertMute, 0, len(f.Ids))
	bgids := make([]int64, 0, len(f.Ids))
	for i := 0; i < len(f.Ids); i++ {
		am, err := models.AlertMuteGetById(rt.Ctx, f.Ids[i])
		ginx.Dangerous(err)

		if am == nil {
			continue
		}

		mutes = append(mutes, am)
		bgids = append(bgids, am.GroupId)
	}
	rt.bgrwChecks(c, bgids)

	for _, am := range mutes {
		am.FE2DB()
		ginx.Dangerous(am.UpdateFieldsMap(rt.Ctx, f.Fields))
	}

	ginx.NewRender(c).Message(nil)
}
