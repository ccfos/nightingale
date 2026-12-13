package router

import (
	"time"

	"github.com/gin-gonic/gin"
)

func nativeReportingAbnormal(beatTime, now int64) bool {
	return now-beatTime >= 180
}

func collectionReportingAbnormal(health string) bool {
	return health == "failed" || health == "interrupted"
}

func reportingGroupSet(groups []int64) map[int64]struct{} {
	result := make(map[int64]struct{}, len(groups))
	for _, group := range groups {
		result[group] = struct{}{}
	}
	return result
}

func targetInReportingGroups(targetGroups []int64, requestedGroups map[int64]struct{}) bool {
	if len(requestedGroups) == 0 {
		return true
	}
	if len(targetGroups) == 0 {
		_, includesUngrouped := requestedGroups[0]
		return includesUngrouped
	}
	for _, group := range targetGroups {
		if _, included := requestedGroups[group]; included {
			return true
		}
	}
	return false
}

// Match the abnormal count in targetStats, including managed devices that do
// not report native agent heartbeats. The normal target query applies its
// database authorization and list filters to these candidates.
func (rt *Router) abnormalReportingTargetIdents(c *gin.Context, bgids []int64) []string {
	managed, states := rt.collectionStatistics(c, bgids)
	now := time.Now().Unix()
	reportingGroups := reportingGroupSet(bgids)
	var idents []string
	for _, target := range rt.TargetCache.GetAll() {
		if !managed[target.Ident] && targetInReportingGroups(target.GroupIds, reportingGroups) && nativeReportingAbnormal(target.BeatTime, now) {
			idents = append(idents, target.Ident)
		}
	}
	for ident, state := range states {
		if collectionReportingAbnormal(state.Health) {
			idents = append(idents, ident)
		}
	}
	return idents
}
