package router

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/memsto"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/stretchr/testify/require"
)

func TestNotificationRecordList_MergesRetriesAndResolvesRecipient(t *testing.T) {
	rt := identityRouter(t, &models.NotificationRecord{}, &models.AlertHisEvent{},
		&models.User{}, &models.UserGroupMember{})
	rt.Center.AnonymousAccess.AlertDetail = true
	require.NoError(t, rt.Ctx.DB.Create(&models.AlertHisEvent{Id: 1, NotifyGroups: "10"}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.User{Id: 1, Username: "alice", Email: "alice@example.invalid"}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.UserGroupMember{UserId: 1, GroupId: 10}).Error)
	records := []models.NotificationRecord{
		{EventId: 1, Channel: "email", Target: "alice@example.invalid", Status: 1, Details: "accepted", NotifyRuleID: 9},
		{EventId: 1, Channel: "email", Target: "alice@example.invalid", Status: 2, Details: "retry failed", NotifyRuleID: 9},
		{EventId: 1, Channel: "email", Target: "other@example.invalid", Status: 1, Details: "sent", NotifyRuleID: 9},
		{EventId: 2, Channel: "email", Target: "excluded@example.invalid", Status: 1},
	}
	require.NoError(t, rt.Ctx.DB.Create(&records).Error)

	w := eventListingRequest(t, rt.notificationRecordList, nil, "", nil)

	var got NotificationResponse
	require.Empty(t, eventListingReply(t, w, &got))
	require.Empty(t, got.SubRules)
	require.Len(t, got.Notifies["email"], 2)
	require.Equal(t, Record{
		Target: "alice@example.invalid", Username: "alice", Status: 2, Detail: "accepted, retry failed", NotifyRuleId: 9,
	}, got.Notifies["email"][0])
	require.Equal(t, "other@example.invalid", got.Notifies["email"][1].Target)
	// Rendering must not persist the merged retry status or detail.
	var saved models.NotificationRecord
	require.NoError(t, rt.Ctx.DB.Where("event_id = ? AND target = ? AND details = ?",
		1, "alice@example.invalid", "accepted").First(&saved).Error)
	require.Equal(t, "accepted", saved.Details)
	require.Equal(t, 1, saved.Status)
}

func TestNotificationRecordList_KeepsSubscriptionsAndChannelsSeparate(t *testing.T) {
	rt := identityRouter(t, &models.NotificationRecord{}, &models.AlertSubscribe{},
		&models.User{}, &models.UserGroupMember{})
	rt.Center.AnonymousAccess.AlertDetail = true
	require.NoError(t, rt.Ctx.DB.Create(&models.AlertSubscribe{Id: 3, UserGroupIds: "10"}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.User{Id: 1, Username: "alice", Email: "alice@example.invalid"}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&models.UserGroupMember{UserId: 1, GroupId: 10}).Error)
	require.NoError(t, rt.Ctx.DB.Create(&[]models.NotificationRecord{
		{EventId: 1, SubId: 3, NotifyRuleID: 9, Channel: "email", Target: "alice@example.invalid", Status: 1},
		{EventId: 1, SubId: 3, NotifyRuleID: 9, Channel: "email", Target: "bob@example.invalid", Status: 1},
		{EventId: 1, SubId: 3, NotifyRuleID: 9, Channel: "webhook", Target: "local-hook", Status: 2},
	}).Error)

	w := eventListingRequest(t, rt.notificationRecordList, nil, "", nil)

	var got NotificationResponse
	require.Empty(t, eventListingReply(t, w, &got))
	require.Empty(t, got.Notifies)
	require.Len(t, got.SubRules, 1)
	require.Equal(t, int64(3), got.SubRules[0].SubID)
	require.Equal(t, int64(9), got.SubRules[0].NotifyRuleId)
	require.Len(t, got.SubRules[0].Notifies["email"], 2)
	require.Equal(t, "alice", got.SubRules[0].Notifies["email"][0].Username)
	require.Len(t, got.SubRules[0].Notifies["webhook"], 1)
	require.Equal(t, 2, got.SubRules[0].Notifies["webhook"][0].Status)
}

func TestNotificationRecordList_EmptyEventRendersEmptyCollections(t *testing.T) {
	rt := identityRouter(t, &models.NotificationRecord{}, &models.User{}, &models.UserGroupMember{})
	rt.Center.AnonymousAccess.AlertDetail = true

	w := eventListingRequest(t, rt.notificationRecordList, nil, "", nil)

	var got NotificationResponse
	require.Empty(t, eventListingReply(t, w, &got))
	require.NotNil(t, got.SubRules)
	require.Empty(t, got.SubRules)
	require.NotNil(t, got.Notifies)
	require.Empty(t, got.Notifies)
}

func TestNotificationRecordList_FollowsReadPermissionOfEvent(t *testing.T) {
	const (
		event = iota + 1
		otherEvent
		deletedEvent
	)
	rt := identityRouter(t, &models.NotificationRecord{}, &models.AlertHisEvent{}, &models.SourceToken{}, &models.User{},
		&models.BusiGroup{}, &models.BusiGroupMember{}, &models.UserGroupMember{})
	db := rt.Ctx.DB
	seedEventListingMembership(t, rt)
	require.NoError(t, db.Create(&[]models.User{
		{Id: 1, Username: "member"}, {Id: 2, Username: "outsider"}, {Id: 3, Username: "root", Roles: models.AdminRole},
	}).Error)
	require.NoError(t, db.Create(&[]models.AlertHisEvent{{Id: event, GroupId: 1}, {Id: otherEvent, GroupId: 2}}).Error)
	require.NoError(t, db.Create(&[]models.NotificationRecord{
		{EventId: 0, Channel: "email", Target: "unsaved@example.invalid", Status: 1},
		{EventId: event, Channel: "email", Target: "oncall@example.invalid", Status: 1},
		{EventId: deletedEvent, Channel: "email", Target: "deleted@example.invalid", Status: 1},
	}).Error)
	expire := time.Now().Add(time.Hour).Unix()
	require.NoError(t, db.Create(&[]models.SourceToken{
		{SourceType: models.SourceTypeEvent, SourceId: fmt.Sprint(event), Token: "event-token", ExpireAt: expire},
		{SourceType: models.SourceTypeEvent, SourceId: fmt.Sprint(event), Token: "expired-token", ExpireAt: 1},
		{SourceType: models.SourceTypeEvent, SourceId: fmt.Sprint(otherEvent), Token: "other-event-token", ExpireAt: expire},
	}).Error)
	rt.UserCache = &memsto.UserCacheType{}
	rt.HTTP.A2A.Disable = true
	rt.HTTP.ProxyAuth.Enable = true
	rt.HTTP.ProxyAuth.HeaderUserNameKey = "X-Remote-User"
	engine := mountedRouterEngine(t, rt)

	cases := []struct {
		name        string
		alertDetail bool
		event       int
		user        string
		token       string
		status      int
		empty       bool
	}{
		{name: "alert detail open to everyone", alertDetail: true, event: event, status: http.StatusOK},
		{name: "valid token", event: event, token: "event-token", status: http.StatusOK},
		{name: "token of another event", event: event, token: "other-event-token", status: http.StatusUnauthorized},
		{name: "expired token", event: event, token: "expired-token", status: http.StatusUnauthorized},
		{name: "no login", event: event, status: http.StatusUnauthorized},
		{name: "group member", event: event, user: "member", status: http.StatusOK},
		{name: "group member with expired token", event: event, user: "member", token: "expired-token", status: http.StatusOK},
		{name: "outsider", event: event, user: "outsider", status: http.StatusForbidden},
		{name: "outsider with token of another event", event: event, user: "outsider", token: "other-event-token", status: http.StatusForbidden},
		{name: "admin", event: event, user: "root", status: http.StatusOK},
		{name: "deleted event without login", event: deletedEvent, status: http.StatusUnauthorized},
		{name: "deleted event", event: deletedEvent, user: "root", status: http.StatusOK, empty: true},
		{name: "unsaved test event", event: 0, user: "member", status: http.StatusOK, empty: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt.Center.AnonymousAccess.AlertDetail = tc.alertDetail
			req := httptest.NewRequest(http.MethodGet,
				fmt.Sprintf("/api/n9e/event-notify-records/%d?__token=%s", tc.event, tc.token), nil)
			req.Header.Set("X-Remote-User", tc.user)
			w := httptest.NewRecorder()

			engine.ServeHTTP(w, req)

			require.Equal(t, tc.status, w.Code, w.Body.String())
			if tc.status != http.StatusOK || tc.empty {
				require.NotContains(t, w.Body.String(), "@example.invalid")
			}
			if tc.status != http.StatusOK {
				return
			}
			var got NotificationResponse
			require.Empty(t, eventListingReply(t, w, &got))
			require.NotNil(t, got.SubRules)
			require.NotNil(t, got.Notifies)
			if tc.empty {
				require.Empty(t, got.Notifies)
				return
			}
			require.Len(t, got.Notifies["email"], 1)
			require.Equal(t, "oncall@example.invalid", got.Notifies["email"][0].Target)
		})
	}
}

func TestNotificationRecordUsed_ReportsLatestRecordRegardlessOfStatus(t *testing.T) {
	cases := []struct {
		name    string
		records []models.NotificationRecord
		used    bool
		last    int64
	}{
		{name: "unused"},
		{
			name: "failed notification counts", used: true, last: 123,
			records: []models.NotificationRecord{
				{Id: 1, CreatedAt: 100, Status: models.NotiStatusSuccess},
				{Id: 2, CreatedAt: 123, Status: models.NotiStatusFailure},
			},
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rt := identityRouter(t, &models.NotificationRecord{})
			if len(tc.records) > 0 {
				require.NoError(t, rt.Ctx.DB.Create(&tc.records).Error)
			}

			w := identityRequest(t, rt, rt.notificationRecordUsed, nil, "1", nil)

			var got struct {
				Used bool  `json:"used"`
				Last int64 `json:"last_at"`
			}
			require.Empty(t, identityReply(t, w, &got))
			require.Equal(t, tc.used, got.Used)
			require.Equal(t, tc.last, got.Last)
			require.NotContains(t, w.Body.String(), "target")
			require.NotContains(t, w.Body.String(), "details")
		})
	}
}
