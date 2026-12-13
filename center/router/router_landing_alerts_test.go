package router

import (
	"encoding/json"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/stretchr/testify/require"
)

func TestLandingAlertsRequireOperationAndGroup(t *testing.T) {
	r, rt, _, _ := collectionRouterFixture(t)
	const summaryEndpoint = "/api/n9e/landing/alerts"
	const transitionsEndpoint = "/api/n9e/landing/alert-transitions"
	r.GET(summaryEndpoint, rt.auth(), rt.user(), rt.perm("/alert-cur-events"), rt.landingAlerts)
	r.GET(transitionsEndpoint, rt.auth(), rt.user(), rt.perm("/alert-cur-events"), rt.landingAlertTransitions)
	db := rt.Ctx.DB
	require.NoError(t, db.AutoMigrate(&models.AlertCurEvent{}, &models.AlertHisEvent{}))
	now := time.Now().Unix() - 30
	require.NoError(t, db.Create(&[]models.AlertCurEvent{
		{Id: 1, GroupId: 1, RuleName: "permitted", Severity: 2, FirstTriggerTime: now, TriggerTime: now},
		{Id: 2, GroupId: 2, RuleName: "other-group", Severity: 1, TriggerTime: now},
	}).Error)
	call := func(url, user string) int {
		return collectionCall(r, http.MethodGet, url, nil, user).Code
	}
	require.Equal(t, http.StatusUnauthorized, call(summaryEndpoint, ""))
	require.Equal(t, http.StatusForbidden, call(summaryEndpoint, "collection-reader"))
	require.NoError(t, db.Create(&models.RoleOperation{RoleName: "CollectionReader", Operation: "/alert-cur-events"}).Error)
	require.Equal(t, http.StatusForbidden, call(summaryEndpoint+"?bgid=2", "collection-reader"))
	require.Equal(t, http.StatusForbidden, call(transitionsEndpoint+"?bgid=2", "collection-reader"))
	require.Equal(t, http.StatusForbidden, call(transitionsEndpoint, "collection-reader"))
	for _, query := range []string{"?bgid=0", "?bgid=-2", "?bgid=garbage", "?hours=7"} {
		require.Equal(t, http.StatusBadRequest, call(summaryEndpoint+query, "collection-reader"), query)
	}

	response := collectionCall(r, http.MethodGet, summaryEndpoint, nil, "collection-reader")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NotContains(t, response.Body.String(), "other-group")
	require.Contains(t, response.Body.String(), `"trend":null`)
	var summary struct{ Dat landingAlertsResult }
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &summary))
	require.EqualValues(t, 1, summary.Dat.Total)
	require.Zero(t, summary.Dat.Critical)
	require.Equal(t, now, summary.Dat.OldestSince)
	response = collectionCall(r, http.MethodGet, summaryEndpoint, nil, "collection-outsider")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.Contains(t, response.Body.String(), `"events":[]`)
	require.Contains(t, response.Body.String(), `"total":0`)

	require.NoError(t, db.Create(&models.RoleOperation{RoleName: "CollectionReader", Operation: "/alert-his-events"}).Error)
	response = collectionCall(r, http.MethodGet, summaryEndpoint+"?bgid=1&hours=24", nil, "collection-reader")
	require.Equal(t, http.StatusOK, response.Code, response.Body.String())
	require.NoError(t, json.Unmarshal(response.Body.Bytes(), &summary))
	require.Len(t, summary.Dat.Trend, 24)
	until := summary.Dat.Trend[len(summary.Dat.Trend)-1].End
	require.EqualValues(t, 86400, until-summary.Dat.Trend[0].Start)
	var openingBucket landingAlertBucket
	for _, bucket := range summary.Dat.Trend {
		if bucket.Start <= now && now < bucket.End {
			openingBucket = bucket
		} else {
			require.Zero(t, bucket.Opened)
		}
	}
	require.Equal(t, 1, openingBucket.Opened)
	result := collectionCall(r, http.MethodGet, fmt.Sprintf("%s?bgid=1&kind=opened&start=%d&end=%d&hours=24&until=%d", transitionsEndpoint, openingBucket.Start, openingBucket.End, until), nil, "collection-reader")
	require.Equal(t, http.StatusOK, result.Code, result.Body.String())
	require.Contains(t, result.Body.String(), `"source":"current"`)
	require.Contains(t, result.Body.String(), `"total":1`)
}
