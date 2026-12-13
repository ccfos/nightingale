package router

import (
	"net/http"
	"slices"
	"sort"
	"strconv"
	"time"

	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/ginx"
	"github.com/gin-gonic/gin"
)

type landingAlertBucket struct {
	Start     int64 `json:"start"`
	End       int64 `json:"end"`
	Opened    int   `json:"opened"`
	Recovered int   `json:"recovered"`
}

type landingAlertsResult struct {
	models.LandingAlertSnapshot
	Trend []landingAlertBucket `json:"trend"`
}

func landingPositiveQuery(c *gin.Context, name string, fallback int64) int64 {
	raw := c.Query(name)
	if raw == "" && fallback >= 0 {
		return fallback
	}
	value, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || value <= 0 {
		ginx.Bomb(http.StatusBadRequest, "%s must be a positive integer", name)
	}
	return value
}

func (rt *Router) landingAlertsScope(c *gin.Context) []int64 {
	if managedWeb(c) || c.GetBool(lanReadonlyKey) {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}
	group := landingPositiveQuery(c, "bgid", 0)
	user := c.MustGet("user").(*models.User)
	if user.IsAdmin() {
		if group > 0 {
			return []int64{group}
		}
		return nil
	}
	groups, err := models.MyBusiGroupIds(rt.Ctx, user.Id)
	ginx.Dangerous(err)
	if group == 0 {
		return append([]int64{}, groups...)
	}
	if !slices.Contains(groups, group) {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}
	return []int64{group}
}

func (rt *Router) landingHasAlertHistory(c *gin.Context) bool {
	user := c.MustGet("user").(*models.User)
	allowed, err := user.CheckPerm(rt.Ctx, "/alert-his-events")
	ginx.Dangerous(err)
	return allowed
}

func landingAlertBuckets(c *gin.Context, hours, until int64) []landingAlertBucket {
	var size, count int64
	switch hours {
	case 1:
		size, count = 300, 12
	case 24:
		size, count = 3600, 24
	default:
		ginx.Bomb(http.StatusBadRequest, "hours must be 1 or 24")
	}
	start := until - count*size
	buckets := make([]landingAlertBucket, count)
	for i := range buckets {
		buckets[i] = landingAlertBucket{Start: start, End: start + size}
		start += size
	}
	return buckets
}

func (rt *Router) landingAlerts(c *gin.Context) {
	groups := rt.landingAlertsScope(c)
	hours := landingPositiveQuery(c, "hours", 1)
	buckets := landingAlertBuckets(c, hours, time.Now().Unix()+1)
	db := rt.Ctx.DB.WithContext(c.Request.Context())
	snapshot, err := models.LandingCurrentAlerts(db, groups)
	ginx.Dangerous(err)
	result := landingAlertsResult{LandingAlertSnapshot: snapshot}
	if rt.landingHasAlertHistory(c) {
		start, end := buckets[0].Start, buckets[len(buckets)-1].End
		opened, recovered, err := models.LandingAlertTransitions(db, groups, start, end)
		ginx.Dangerous(err)
		step := buckets[0].End - start
		for _, event := range opened {
			buckets[(event.Time-start)/step].Opened++
		}
		for _, event := range recovered {
			buckets[(event.Time-start)/step].Recovered++
		}
		result.Trend = buckets
	}
	ginx.NewRender(c).Data(result, nil)
}

func (rt *Router) landingAlertTransitions(c *gin.Context) {
	groups := rt.landingAlertsScope(c)
	if !rt.landingHasAlertHistory(c) {
		ginx.Bomb(http.StatusForbidden, "forbidden")
	}
	start := landingPositiveQuery(c, "start", -1)
	end := landingPositiveQuery(c, "end", -1)
	if end <= start || end-start > 3600 {
		ginx.Bomb(http.StatusBadRequest, "the transition interval must be positive and at most one hour")
	}
	kind := c.Query("kind")
	if kind != "opened" && kind != "recovered" {
		ginx.Bomb(http.StatusBadRequest, "kind must be opened or recovered")
	}
	page := landingPositiveQuery(c, "p", 1)
	limit := landingPositiveQuery(c, "limit", 20)
	if limit > 100 || page > 100000 {
		ginx.Bomb(http.StatusBadRequest, "page or limit is too large")
	}
	defaultHours := int64(1)
	if end-start > 300 {
		defaultHours = 24
	}
	hours := landingPositiveQuery(c, "hours", defaultHours)
	now := time.Now().Unix() + 1
	until := landingPositiveQuery(c, "until", now)
	if until > now || until < now-24*3600 {
		ginx.Bomb(http.StatusBadRequest, "until is outside the available reporting window")
	}
	buckets := landingAlertBuckets(c, hours, until)
	windowStart := buckets[0].Start
	if start < windowStart || end > until {
		ginx.Bomb(http.StatusBadRequest, "transition interval is outside the reporting window")
	}
	db := rt.Ctx.DB.WithContext(c.Request.Context())
	opened, recovered, err := models.LandingAlertTransitions(db, groups, windowStart, until)
	ginx.Dangerous(err)
	events := opened
	if kind == "recovered" {
		events = recovered
	}
	events = slices.DeleteFunc(events, func(event models.LandingAlertTransition) bool {
		return event.Time < start || event.Time >= end
	})
	sort.Slice(events, func(i, j int) bool {
		if events[i].Time != events[j].Time {
			return events[i].Time > events[j].Time
		}
		return events[i].ID > events[j].ID
	})
	total := int64(len(events))
	offset := min((page-1)*limit, total)
	result := events[offset:min(offset+limit, total)]
	if result == nil {
		result = []models.LandingAlertTransition{}
	}
	ginx.NewRender(c).Data(gin.H{"total": total, "events": result}, nil)
}
