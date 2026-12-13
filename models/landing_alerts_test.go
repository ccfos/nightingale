package models_test

import (
	"testing"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/stretchr/testify/require"
)

func TestLandingCurrentAlertsGroupScopeAndOrdering(t *testing.T) {
	db := newHisEventCtx(t).DB
	require.NoError(t, db.AutoMigrate(&models.AlertCurEvent{}))
	require.NoError(t, db.Create(&[]models.AlertCurEvent{
		{Id: 1, GroupId: 1, Severity: 1, TriggerTime: 200},
		{Id: 2, GroupId: 1, Severity: 1, TriggerTime: 300},
		{Id: 3, GroupId: 1, Severity: 2, TriggerTime: 500},
		{Id: 4, GroupId: 1, Severity: 2, TriggerTime: 550},
		{Id: 5, GroupId: 1, Severity: 3, TriggerTime: 600},
		{Id: 6, GroupId: 1, Severity: 3, TriggerTime: 300, FirstTriggerTime: 50},
		{Id: 7, GroupId: 2, Severity: 1, TriggerTime: 900, FirstTriggerTime: 1},
	}).Error)
	summary, err := models.LandingCurrentAlerts(db, []int64{1})
	require.NoError(t, err)
	require.EqualValues(t, 6, summary.Total)
	require.EqualValues(t, 2, summary.Critical)
	require.EqualValues(t, 50, summary.OldestSince)
	var eventIDs []int64
	for _, event := range summary.Events {
		eventIDs = append(eventIDs, event.ID)
	}
	require.Equal(t, []int64{2, 1, 4, 3, 5}, eventIDs)
	summary, err = models.LandingCurrentAlerts(db, []int64{})
	require.NoError(t, err)
	require.Zero(t, summary.Total)
	require.Zero(t, summary.OldestSince)
	require.NotNil(t, summary.Events)
}

func TestLandingAlertTransitionsDeduplicateLifecycle(t *testing.T) {
	db := newHisEventCtx(t).DB
	require.NoError(t, db.AutoMigrate(&models.AlertCurEvent{}))
	require.NoError(t, db.Create(&[]models.AlertHisEvent{
		{Id: 1, GroupId: 1, Hash: "a", FirstTriggerTime: 1100, TriggerTime: 1100, LastEvalTime: 1100},
		{Id: 2, GroupId: 1, Hash: "a", IncidentID: "first", FirstTriggerTime: 1100, TriggerTime: 1200, LastEvalTime: 1200},
		{Id: 3, GroupId: 1, Hash: "a", IncidentID: "first", FirstTriggerTime: 1100, TriggerTime: 1200, LastEvalTime: 1290, IsRecovered: 1},
		{Id: 4, GroupId: 1, Hash: "a", IncidentID: "first", FirstTriggerTime: 1100, TriggerTime: 1200, LastEvalTime: 1300, IsRecovered: 1},
		{Id: 5, GroupId: 1, Hash: "a", IncidentID: "second", FirstTriggerTime: 1400, TriggerTime: 1400, LastEvalTime: 1400},
		{Id: 6, GroupId: 1, Hash: "old", FirstTriggerTime: 800, TriggerTime: 900, LastEvalTime: 1500, IsRecovered: 1},
		{Id: 7, GroupId: 2, Hash: "other-group", IncidentID: "first", FirstTriggerTime: 1000, TriggerTime: 1000, LastEvalTime: 1000},
		{Id: 8, GroupId: 1, Hash: "legacy", FirstTriggerTime: 1600, TriggerTime: 1600, LastEvalTime: 1600},
		{Id: 9, GroupId: 1, Hash: "legacy", FirstTriggerTime: 1600, TriggerTime: 1700, LastEvalTime: 1700, IsRecovered: 1},
		{Id: 10, GroupId: 1, Hash: "only-recovery", TriggerTime: 1710, LastEvalTime: 1800, IsRecovered: 1},
		{Id: 11, GroupId: 1, Hash: "end-boundary", FirstTriggerTime: 1900, TriggerTime: 1900, LastEvalTime: 1900},
		{Id: 13, GroupId: 1, Hash: "earlier-recovery", IncidentID: "earlier", FirstTriggerTime: 700, LastEvalTime: 990, RecoverTime: 990, IsRecovered: 1},
		{Id: 14, GroupId: 1, Hash: "earlier-recovery", IncidentID: "earlier", FirstTriggerTime: 700, LastEvalTime: 1001, RecoverTime: 990, IsRecovered: 1},
		{Id: 15, GroupId: 1, Hash: "identified-without-first", IncidentID: "partial", IncidentSequence: 1, TriggerTime: 1000, LastEvalTime: 1000},
		{Id: 16, GroupId: 1, Hash: "identified-without-first", IncidentID: "partial", IncidentSequence: 2, TriggerTime: 1050, LastEvalTime: 1050},
	}).Error)
	require.NoError(t, db.Create(&[]models.AlertCurEvent{
		{Id: 5, GroupId: 1, Hash: "a", IncidentID: "second", FirstTriggerTime: 1400, TriggerTime: 1400},
		{Id: 12, GroupId: 1, Hash: "current-only", FirstTriggerTime: 1800, TriggerTime: 1820},
	}).Error)
	opened, recovered, err := models.LandingAlertTransitions(db, []int64{1}, 1000, 1900)
	require.NoError(t, err)
	require.ElementsMatch(t, []models.LandingAlertTransition{
		{ID: 15, Time: 1000, Source: "history"},
		{ID: 1, Time: 1100, Source: "history"},
		{ID: 5, Time: 1400, Source: "current"},
		{ID: 8, Time: 1600, Source: "history"},
		{ID: 12, Time: 1800, Source: "current"},
	}, opened)
	require.ElementsMatch(t, []models.LandingAlertTransition{
		{ID: 3, Time: 1290, Source: "history"},
		{ID: 6, Time: 1500, Source: "history"},
		{ID: 9, Time: 1700, Source: "history"},
		{ID: 10, Time: 1800, Source: "history"},
	}, recovered)
}
