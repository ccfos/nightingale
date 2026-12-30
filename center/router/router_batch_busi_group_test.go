package router

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/aop"

	"github.com/gin-gonic/gin"
	"github.com/stretchr/testify/require"
)

// seedBusiGroupAdmin creates the busi group the edited objects belong to and
// returns a user who may write to it.
func seedBusiGroupAdmin(t *testing.T, rt *Router, bgid int64) *models.User {
	t.Helper()
	require.NoError(t, rt.Ctx.DB.AutoMigrate(&models.BusiGroup{}))
	require.NoError(t, rt.Ctx.DB.Create(&models.BusiGroup{Id: bgid, Name: "production"}).Error)
	return &models.User{Id: 1, Username: "admin", RolesLst: []string{models.AdminRole}}
}

// batchGroupRouter seeds one object of every kind in group 1 (id 1) and in
// group 2 (id 2). User 1 has rw on group 1 and ro on group 2.
func batchGroupRouter(t *testing.T) *Router {
	t.Helper()
	rt := ruleBehaviorRouter(t,
		&models.AlertRule{}, &models.RecordingRule{}, &models.AlertMute{}, &models.AlertSubscribe{}, &models.TaskTpl{}, &models.Target{},
		&models.BusiGroup{}, &models.BusiGroupMember{}, &models.UserGroupMember{},
	)
	db := rt.Ctx.DB
	require.NoError(t, db.Table("task_tpl_host").AutoMigrate(&models.TaskTplHost{}))
	seedBoardOwnerMembership(t, rt)
	require.NoError(t, db.Create(&models.BusiGroupMember{BusiGroupId: 2, UserGroupId: 10, PermFlag: "ro"}).Error)

	for _, gid := range []int64{1, 2} {
		seedBehaviorRule(t, rt, "rule", gid)
		require.NoError(t, db.Create(&models.RecordingRule{Id: gid, GroupId: gid, Name: "record"}).Error)
		mute := models.AlertMute{Id: gid, GroupId: gid, Cause: "mute"}
		require.NoError(t, mute.FE2DB())
		require.NoError(t, db.Create(&mute).Error)
		require.NoError(t, db.Create(&models.AlertSubscribe{Id: gid, GroupId: gid, Name: "subscribe"}).Error)
		require.NoError(t, db.Create(&models.TaskTpl{Id: gid, GroupId: gid, Title: "template", Script: "echo ok", Tags: "old "}).Error)
	}
	return rt
}

func batchGroupRequest(t *testing.T, rt *Router, handler gin.HandlerFunc, body interface{}, path string) *httptest.ResponseRecorder {
	t.Helper()
	data, err := json.Marshal(body)
	require.NoError(t, err)
	engine := gin.New()
	engine.Use(aop.Recovery())
	engine.Use(func(c *gin.Context) {
		c.Set("username", "editor")
		c.Set("user", &models.User{Id: 1, Username: "editor"})
	})
	engine.POST("/groups/:id/objects/:tid", rt.bgrw(), handler)
	req := httptest.NewRequest(http.MethodPost, path, bytes.NewReader(data))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Language", "en_US")
	w := httptest.NewRecorder()
	engine.ServeHTTP(w, req)
	return w
}

func tableRows(t *testing.T, rt *Router, table string) []map[string]interface{} {
	t.Helper()
	var rows []map[string]interface{}
	require.NoError(t, rt.Ctx.DB.Table(table).Order("id").Find(&rows).Error)
	return rows
}

func TestBatchWrites_RequireWritePermissionOnEveryObject(t *testing.T) {
	disable := map[string]interface{}{"disabled": 1}
	subscribe := func(id int64) models.AlertSubscribe {
		// group_id in the body claims the writable group.
		return models.AlertSubscribe{Id: id, GroupId: 1, Name: "changed", RuleIds: []int64{6}, SeveritiesJson: []int{2}}
	}
	cases := []struct {
		name    string
		table   string
		handler func(*Router) gin.HandlerFunc
		body    func(ids ...int64) interface{}
	}{
		{"alert rule fields", "alert_rule", func(rt *Router) gin.HandlerFunc { return rt.alertRulePutFields },
			func(ids ...int64) interface{} { return alertRuleFieldForm{Ids: ids, Fields: disable} }},
		{"alert rule callback", "alert_rule", func(rt *Router) gin.HandlerFunc { return rt.alertRulePutFields },
			func(ids ...int64) interface{} {
				return alertRuleFieldForm{Ids: ids, Action: "callback_add", Fields: map[string]interface{}{"callbacks": "http://a.com"}}
			}},
		{"alert rule clone to machine", "alert_rule", func(rt *Router) gin.HandlerFunc { return rt.cloneToMachine },
			func(ids ...int64) interface{} { return identListForm{Ids: ids, IdentList: []string{"host-a"}} }},
		{"recording rule fields", "recording_rule", func(rt *Router) gin.HandlerFunc { return rt.recordingRulePutFields },
			func(ids ...int64) interface{} { return recordRuleFieldForm{Ids: ids, Fields: disable} }},
		{"alert mute fields", "alert_mute", func(rt *Router) gin.HandlerFunc { return rt.alertMutePutFields },
			func(ids ...int64) interface{} { return alertMuteFieldForm{Ids: ids, Fields: disable} }},
		{"alert subscribe update", "alert_subscribe", func(rt *Router) gin.HandlerFunc { return rt.alertSubscribePut },
			func(ids ...int64) interface{} {
				var subs []models.AlertSubscribe
				for _, id := range ids {
					subs = append(subs, subscribe(id))
				}
				return subs
			}},
		{"task template bind tags", "task_tpl", func(rt *Router) gin.HandlerFunc { return rt.taskTplBindTags },
			func(ids ...int64) interface{} { return tplTagsForm{Ids: ids, Tags: []string{"new"}} }},
		{"task template unbind tags", "task_tpl", func(rt *Router) gin.HandlerFunc { return rt.taskTplUnbindTags },
			func(ids ...int64) interface{} { return tplTagsForm{Ids: ids, Tags: []string{"old"}} }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := batchGroupRouter(t)
			before := tableRows(t, rt, tc.table)

			// The writable object comes first: it must stay untouched as well.
			w := batchGroupRequest(t, rt, tc.handler(rt), tc.body(1, 2), "/groups/1/objects/0")
			require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			require.Equal(t, before, tableRows(t, rt, tc.table))

			w = batchGroupRequest(t, rt, tc.handler(rt), tc.body(1), "/groups/1/objects/0")
			require.Empty(t, boardOwnerReply(t, w, nil))
			after := tableRows(t, rt, tc.table)
			require.NotEqual(t, before, after)
			require.Equal(t, before[1], after[1])

			// Objects of several groups can be edited together by a user who may write to all of them.
			require.NoError(t, rt.Ctx.DB.Model(&models.BusiGroupMember{}).Where("busi_group_id = 2").Update("perm_flag", "rw").Error)
			w = batchGroupRequest(t, rt, tc.handler(rt), tc.body(1, 2), "/groups/1/objects/0")
			require.Empty(t, boardOwnerReply(t, w, nil))
			if tc.name != "alert rule clone to machine" { // clones are new rows
				require.NotEqual(t, before[1], tableRows(t, rt, tc.table)[1])
			}
		})
	}
}

func TestBatchDeletes_KeepObjectsOfOtherGroups(t *testing.T) {
	cases := []struct {
		table   string
		handler func(*Router) gin.HandlerFunc
	}{
		{"alert_mute", func(rt *Router) gin.HandlerFunc { return rt.alertMuteDel }},
		{"alert_subscribe", func(rt *Router) gin.HandlerFunc { return rt.alertSubscribeDel }},
	}
	for _, tc := range cases {
		t.Run(tc.table, func(t *testing.T) {
			rt := batchGroupRouter(t)
			before := tableRows(t, rt, tc.table)

			w := batchGroupRequest(t, rt, tc.handler(rt), idsForm{Ids: []int64{1, 2}}, "/groups/1/objects/0")

			require.Empty(t, boardOwnerReply(t, w, nil))
			require.Equal(t, before[1:], tableRows(t, rt, tc.table))
		})
	}
}

func TestServiceAlertMuteDelete_UsesIDsWithoutGroupParam(t *testing.T) {
	rt := batchGroupRouter(t)
	rt.HTTP.A2A.Disable = true
	rt.HTTP.APIForService.Enable = true
	engine := mountedRouterEngine(t, rt)
	before := tableRows(t, rt, "alert_mute")
	req := httptest.NewRequest(http.MethodDelete, "/v1/n9e/alert-mutes", bytes.NewBufferString(`{"ids":[2]}`))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()

	engine.ServeHTTP(w, req)

	require.Empty(t, boardOwnerReply(t, w, nil))
	require.Equal(t, before[:1], tableRows(t, rt, "alert_mute"))
}

func TestTaskTplWrites_CheckGroupOfTemplate(t *testing.T) {
	form := taskTplForm{Title: "changed", Script: "echo changed"}
	cases := []struct {
		name    string
		handler func(*Router) gin.HandlerFunc
	}{
		{"update", func(rt *Router) gin.HandlerFunc { return rt.taskTplPut }},
		{"delete", func(rt *Router) gin.HandlerFunc { return rt.taskTplDel }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := batchGroupRouter(t)
			before := tableRows(t, rt, "task_tpl")

			w := batchGroupRequest(t, rt, tc.handler(rt), form, "/groups/1/objects/2")
			require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
			require.Equal(t, before, tableRows(t, rt, "task_tpl"))

			w = batchGroupRequest(t, rt, tc.handler(rt), form, "/groups/1/objects/1")
			require.Empty(t, boardOwnerReply(t, w, nil))
			require.NotEqual(t, before, tableRows(t, rt, "task_tpl"))
		})
	}
}

func TestAlertMuteGet_ChecksGroupOfMute(t *testing.T) {
	rt := batchGroupRouter(t)
	get := func(id string) *httptest.ResponseRecorder {
		handler := func(c *gin.Context) {
			c.Params = append(c.Params, gin.Param{Key: "amid", Value: c.Param("tid")})
			rt.alertMuteGet(c)
		}
		return batchGroupRequest(t, rt, handler, nil, "/groups/1/objects/"+id)
	}

	// Read permission on the group of the mute is enough.
	var got models.AlertMute
	require.Empty(t, boardOwnerReply(t, get("2"), &got))
	require.Equal(t, int64(2), got.GroupId)
	require.Equal(t, "mute", got.Cause)

	// The group in the URL does not give access to mutes of another group.
	require.NoError(t, rt.Ctx.DB.Where("busi_group_id = 2").Delete(&models.BusiGroupMember{}).Error)
	w := get("2")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "cause")

	require.Empty(t, boardOwnerReply(t, get("1"), &got))
	require.Equal(t, int64(1), got.GroupId)

	w = get("404")
	require.Equal(t, http.StatusNotFound, w.Code, w.Body.String())
	require.Contains(t, w.Body.String(), "No such AlertMute")
}

func TestTaskTplGet_ChecksGroupOfTemplate(t *testing.T) {
	rt := batchGroupRouter(t)
	db := rt.Ctx.DB
	// Hosts are sorted by the primary key ii, which the model does not declare.
	require.NoError(t, db.Exec("ALTER TABLE task_tpl_host ADD COLUMN ii integer").Error)
	require.NoError(t, db.Table("task_tpl_host").Create(&models.TaskTplHost{Id: 2, Host: "host-b"}).Error)

	// Read permission on the group of the template is enough.
	w := batchGroupRequest(t, rt, rt.taskTplGet, nil, "/groups/1/objects/2")
	var got struct {
		Tpl   models.TaskTpl `json:"tpl"`
		Hosts []string       `json:"hosts"`
	}
	require.Empty(t, boardOwnerReply(t, w, &got))
	require.Equal(t, int64(2), got.Tpl.GroupId)
	require.Equal(t, "echo ok", got.Tpl.Script)
	require.Equal(t, []string{"host-b"}, got.Hosts)

	// The group in the URL does not give access to templates of another group.
	require.NoError(t, db.Where("busi_group_id = 2").Delete(&models.BusiGroupMember{}).Error)
	w = batchGroupRequest(t, rt, rt.taskTplGet, nil, "/groups/1/objects/2")
	require.Equal(t, http.StatusForbidden, w.Code, w.Body.String())
	require.NotContains(t, w.Body.String(), "echo ok")
	require.NotContains(t, w.Body.String(), "host-b")

	w = batchGroupRequest(t, rt, rt.taskTplGet, nil, "/groups/1/objects/1")
	require.Empty(t, boardOwnerReply(t, w, &got))
	require.Equal(t, int64(1), got.Tpl.GroupId)
}

func TestBatchFields_RejectOwnershipAndUnknownColumns(t *testing.T) {
	cases := []struct {
		table   string
		handler func(*Router) gin.HandlerFunc
	}{
		{"alert_rule", func(rt *Router) gin.HandlerFunc { return rt.alertRulePutFields }},
		{"recording_rule", func(rt *Router) gin.HandlerFunc { return rt.recordingRulePutFields }},
		{"alert_mute", func(rt *Router) gin.HandlerFunc { return rt.alertMutePutFields }},
	}
	for _, tc := range cases {
		for _, field := range []string{"id", "group_id", "GroupId", "GROUP_ID", tc.table + ".group_id", "`group_id`", "create_by", "create_at", "no_such_column"} {
			t.Run(tc.table+" "+field, func(t *testing.T) {
				rt := batchGroupRouter(t)
				before := tableRows(t, rt, tc.table)
				body := map[string]interface{}{"ids": []int64{1}, "fields": map[string]interface{}{"disabled": 1, field: 2}}

				w := batchGroupRequest(t, rt, tc.handler(rt), body, "/groups/1/objects/0")

				require.Equal(t, http.StatusBadRequest, w.Code, w.Body.String())
				require.Contains(t, w.Body.String(), "can not be updated in batch")
				require.Equal(t, before, tableRows(t, rt, tc.table))
			})
		}
	}
}
