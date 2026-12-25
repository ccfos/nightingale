package models

import (
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/pkg/ctx"
	"github.com/ccfos/nightingale/v6/pkg/ormx"
	"github.com/ccfos/nightingale/v6/pkg/poster"
	"github.com/toolkits/pkg/logger"

	"github.com/pkg/errors"
)

type TagFilter struct {
	Key    string              `json:"key"`   // tag key
	Func   string              `json:"func"`  // `==` | `=~` | `in` | `!=` | `!~` | `not in`
	Op     string              `json:"op"`    // `==` | `=~` | `in` | `!=` | `!~` | `not in`
	Value  interface{}         `json:"value"` // tag value
	Regexp *regexp.Regexp      // parse value to regexp if func = '=~' or '!~'
	Vset   map[string]struct{} // parse value to regexp if func = 'in' or 'not in'
}

func (t *TagFilter) Verify() error {
	if t.Key == "" {
		return errors.New("tag key cannot be empty")
	}

	if t.Func == "" {
		t.Func = t.Op
	}

	if t.Func != "==" && t.Func != "!=" && t.Func != "in" && t.Func != "not in" &&
		t.Func != "=~" && t.Func != "!~" {
		return errors.New("invalid operation")
	}

	return nil
}

func ParseTagFilter(bFilters []TagFilter) ([]TagFilter, error) {
	var err error
	for i := 0; i < len(bFilters); i++ {
		if bFilters[i].Func == "=~" || bFilters[i].Func == "!~" {
			// 这里存在两个情况，一个是 string 一个是 int
			var pattern string
			switch v := bFilters[i].Value.(type) {
			case string:
				pattern = v
			case int:
				pattern = strconv.Itoa(v)
			default:
				return nil, fmt.Errorf("unsupported value type for regex: %T", v)
			}
			bFilters[i].Regexp, err = regexp.Compile(pattern)
			if err != nil {
				return nil, err
			}
		} else if bFilters[i].Func == "in" || bFilters[i].Func == "not in" {
			// 这里存在两个情况，一个是 string 一个是[]int
			bFilters[i].Vset = make(map[string]struct{})

			switch v := bFilters[i].Value.(type) {
			case string:
				// 处理字符串情况
				arr := strings.Fields(v)
				for j := 0; j < len(arr); j++ {
					bFilters[i].Vset[arr[j]] = struct{}{}
				}
			case []int:
				// 处理[]int情况
				for j := 0; j < len(v); j++ {
					bFilters[i].Vset[strconv.Itoa(v[j])] = struct{}{}
				}
			case []string:
				for j := 0; j < len(v); j++ {
					bFilters[i].Vset[v[j]] = struct{}{}
				}
			case []interface{}:
				// 处理[]interface{}情况（JSON解析可能产生）
				for j := 0; j < len(v); j++ {
					switch item := v[j].(type) {
					case string:
						bFilters[i].Vset[item] = struct{}{}
					case int:
						bFilters[i].Vset[strconv.Itoa(item)] = struct{}{}
					case float64:
						bFilters[i].Vset[strconv.Itoa(int(item))] = struct{}{}
					}
				}
			default:
				// 兜底处理，转为字符串
				str := fmt.Sprintf("%v", v)
				arr := strings.Fields(str)
				for j := 0; j < len(arr); j++ {
					bFilters[i].Vset[arr[j]] = struct{}{}
				}
			}
		}
	}
	return bFilters, nil
}

func GetTagFilters(jsonArr ormx.JSONArr) ([]TagFilter, error) {
	if jsonArr == nil || len([]byte(jsonArr)) == 0 {
		return []TagFilter{}, nil
	}

	bFilters := make([]TagFilter, 0)
	err := json.Unmarshal(jsonArr, &bFilters)
	if err != nil {
		return nil, err
	}
	for i := 0; i < len(bFilters); i++ {
		if bFilters[i].Func == "=~" || bFilters[i].Func == "!~" {
			var pattern string
			switch v := bFilters[i].Value.(type) {
			case string:
				pattern = v
			case int:
				pattern = strconv.Itoa(v)
			default:
				return nil, fmt.Errorf("unsupported value type for regex: %T", v)
			}
			bFilters[i].Regexp, err = regexp.Compile(pattern)
			if err != nil {
				return nil, err
			}
		} else if bFilters[i].Func == "in" || bFilters[i].Func == "not in" {
			bFilters[i].Vset = make(map[string]struct{})

			// 在GetTagFilters中，Value通常是string类型，但也要处理其他可能的类型
			switch v := bFilters[i].Value.(type) {
			case string:
				// 处理字符串情况
				arr := strings.Fields(v)
				for j := 0; j < len(arr); j++ {
					bFilters[i].Vset[arr[j]] = struct{}{}
				}
			case []int:
				// 处理[]int情况
				for j := 0; j < len(v); j++ {
					bFilters[i].Vset[strconv.Itoa(v[j])] = struct{}{}
				}
			case []interface{}:
				// 处理[]interface{}情况（JSON解析可能产生）
				for j := 0; j < len(v); j++ {
					switch item := v[j].(type) {
					case string:
						bFilters[i].Vset[item] = struct{}{}
					case int:
						bFilters[i].Vset[strconv.Itoa(item)] = struct{}{}
					case float64:
						bFilters[i].Vset[strconv.Itoa(int(item))] = struct{}{}
					}
				}
			default:
				// 兜底处理，转为字符串
				str := fmt.Sprintf("%v", v)
				arr := strings.Fields(str)
				for j := 0; j < len(arr); j++ {
					bFilters[i].Vset[arr[j]] = struct{}{}
				}
			}
		}
	}

	return bFilters, nil
}

const TimeRange int = 0
const Periodic int = 1

// MuteType 屏蔽方式
const (
	// MuteTypeAll 屏蔽事件与通知：命中后事件不产生、也不通知（默认，兼容存量）
	MuteTypeAll int = 0
	// MuteTypeNotifyOnly 只屏蔽通知：命中后事件照常产生并记录，仅不发送通知
	MuteTypeNotifyOnly int = 1
)

type AlertMute struct {
	Id                int64          `json:"id" gorm:"primaryKey"`
	GroupId           int64          `json:"group_id"`
	Note              string         `json:"note"`
	Cate              string         `json:"cate"`
	Prod              string         `json:"prod"`
	DatasourceIds     string         `json:"-" gorm:"datasource_ids"` // datasource ids
	DatasourceIdsJson []int64        `json:"datasource_ids" gorm:"-"` // for fe
	Cluster           string         `json:"cluster"`                 // take effect by clusters, separated by space
	Tags              ormx.JSONArr   `json:"tags"`
	Cause             string         `json:"cause"`
	Btime             int64          `json:"btime"`
	Etime             int64          `json:"etime"`
	Disabled          int            `json:"disabled"`           // 0: enabled, 1: disabled
	Activated         int            `json:"activated" gorm:"-"` // 0: not activated, 1: activated
	CreateBy          string         `json:"create_by"`
	UpdateBy          string         `json:"update_by"`
	UpdateByNickname  string         `json:"update_by_nickname" gorm:"-"`
	CreateAt          int64          `json:"create_at"`
	UpdateAt          int64          `json:"update_at"`
	ITags             []TagFilter    `json:"-" gorm:"-"`     // inner tags
	MuteTimeType      int            `json:"mute_time_type"` //  0: mute by time range, 1: mute by periodic time
	PeriodicMutes     string         `json:"-" gorm:"periodic_mutes"`
	PeriodicMutesJson []PeriodicMute `json:"periodic_mutes" gorm:"-"`
	Severities        string         `json:"-" gorm:"severities"`
	SeveritiesJson    []int          `json:"severities" gorm:"-"`
	MuteType          int            `json:"mute_type"` // 0: 屏蔽事件与通知（默认）; 1: 只屏蔽通知
}

// PeriodicMute cycles
const (
	PeriodicCycleWeek  = "week"  // match by days of week, also used when Cycle is empty
	PeriodicCycleMonth = "month" // match by days of month
)

// LastDayOfMonth in EnableDaysOfMonth matches the last day of every month.
const LastDayOfMonth = -1

type PeriodicMute struct {
	Cycle             string `json:"cycle"`
	EnableStime       string `json:"enable_stime"`         // split by space: "00:00 10:00 12:00"
	EnableEtime       string `json:"enable_etime"`         // split by space: "00:00 10:00 12:00"
	EnableDaysOfWeek  string `json:"enable_days_of_week"`  // eg: "0 1 2 3 4 5 6"
	EnableDaysOfMonth []int  `json:"enable_days_of_month"` // 1-31, or LastDayOfMonth
}

// Match reports whether t falls in this periodic window, using t's location.
func (p *PeriodicMute) Match(t time.Time) bool {
	if !p.matchDay(t) {
		return false
	}

	if p.EnableStime == p.EnableEtime || (p.EnableStime == "00:00" && p.EnableEtime == "23:59") {
		return true
	}

	hm := t.Format("15:04")
	if p.EnableStime < p.EnableEtime {
		return hm >= p.EnableStime && hm < p.EnableEtime
	}
	return hm >= p.EnableStime || hm < p.EnableEtime
}

func (p *PeriodicMute) matchDay(t time.Time) bool {
	if p.Cycle != PeriodicCycleMonth {
		return strings.Contains(p.EnableDaysOfWeek, strconv.Itoa(int(t.Weekday())))
	}

	day := t.Day()
	lastDay := time.Date(t.Year(), t.Month()+1, 0, 0, 0, 0, 0, t.Location()).Day()
	for _, d := range p.EnableDaysOfMonth {
		if d == day || (d == LastDayOfMonth && day == lastDay) {
			return true
		}
	}
	return false
}

func (p *PeriodicMute) Verify() error {
	switch p.Cycle {
	case "", PeriodicCycleWeek:
		return nil
	case PeriodicCycleMonth:
	default:
		return errors.New("invalid periodic mute cycle")
	}

	if len(p.EnableDaysOfMonth) == 0 {
		return errors.New("monthly periodic mute requires at least one day of month")
	}
	for _, d := range p.EnableDaysOfMonth {
		if d != LastDayOfMonth && (d < 1 || d > 31) {
			return errors.New("day of month must be between 1 and 31, or -1 for the last day")
		}
	}

	if !isHHMM(p.EnableStime) || !isHHMM(p.EnableEtime) {
		return errors.New("invalid periodic mute time, expected HH:MM")
	}
	// An end of 00:00 means midnight: Match then covers stime until the end of
	// that day, so a split window like 23:00-00:00 + 00:00-03:00 leaves no gap.
	if p.EnableStime > p.EnableEtime && p.EnableEtime != "00:00" {
		return errors.New("monthly periodic mute cannot span midnight, split it into two rows")
	}

	// Nodes that predate monthly mutes only read EnableDaysOfWeek; leaving it
	// empty makes them skip the row (no mute) instead of muting the wrong days.
	p.EnableDaysOfWeek = ""
	return nil
}

func (m *AlertMute) TableName() string {
	return "alert_mute"
}

func AlertMuteGetById(ctx *ctx.Context, id int64) (*AlertMute, error) {
	return AlertMuteGet(ctx, "id=?", id)
}

func AlertMuteGet(ctx *ctx.Context, where string, args ...interface{}) (*AlertMute, error) {
	var lst []*AlertMute
	err := DB(ctx).Where(where, args...).Find(&lst).Error
	if err != nil {
		return nil, err
	}

	if len(lst) == 0 {
		return nil, nil
	}
	err = lst[0].DB2FE()
	return lst[0], err
}

func AlertMuteGets(ctx *ctx.Context, prods []string, bgid int64, disabled int, expired int, query string) (lst []AlertMute, err error) {
	session := DB(ctx)

	if bgid != -1 {
		session = session.Where("group_id = ?", bgid)
	}

	if len(prods) > 0 {
		session = session.Where("prod in (?)", prods)
	}

	if disabled != -1 {
		if disabled == 0 {
			session = session.Where("disabled = 0")
		} else {
			session = session.Where("disabled = 1")
		}
	}

	if expired != -1 {
		now := time.Now().Unix()
		if expired == 1 {
			session = session.Where("mute_time_type = ? AND etime < ?", TimeRange, now)
		} else {
			session = session.Where("(mute_time_type = ? AND etime >= ?) OR mute_time_type = ?", TimeRange, now, Periodic)
		}
	}

	if query != "" {
		arr := strings.Fields(query)
		for i := 0; i < len(arr); i++ {
			qarg := "%" + arr[i] + "%"
			session = session.Where("cause like ?", qarg)
		}
	}

	err = session.Order("id desc").Find(&lst).Error
	for i := 0; i < len(lst); i++ {
		lst[i].DB2FE()
	}
	return
}

func AlertMuteGetsByBG(ctx *ctx.Context, groupId int64) (lst []AlertMute, err error) {
	err = DB(ctx).Where("group_id=?", groupId).Order("id desc").Find(&lst).Error
	for i := 0; i < len(lst); i++ {
		lst[i].DB2FE()
	}
	return
}

func AlertMuteGetsByBGIds(ctx *ctx.Context, bgids []int64) (lst []AlertMute, err error) {
	session := DB(ctx)
	if len(bgids) > 0 {
		session = session.Where("group_id in (?)", bgids)
	}

	err = session.Order("id desc").Find(&lst).Error
	for i := 0; i < len(lst); i++ {
		lst[i].DB2FE()
	}
	return
}

// isHHMM requires the zero-padded form, since Match compares times as strings.
func isHHMM(s string) bool {
	_, err := time.Parse("15:04", s)
	return err == nil && len(s) == 5
}

func (m *AlertMute) Verify() error {
	if m.GroupId < 0 {
		return errors.New("group_id invalid")
	}

	if IsAllDatasource(m.DatasourceIdsJson) {
		m.DatasourceIdsJson = []int64{0}
	}

	if m.Etime <= m.Btime {
		return fmt.Errorf("oops... etime(%d) <= btime(%d)", m.Etime, m.Btime)
	}

	if m.MuteTimeType == Periodic {
		for i := range m.PeriodicMutesJson {
			if err := m.PeriodicMutesJson[i].Verify(); err != nil {
				return err
			}
		}
	}

	if err := m.Parse(); err != nil {
		return err
	}

	return nil
}

func (m *AlertMute) Parse() error {
	var err error
	m.ITags, err = GetTagFilters(m.Tags)
	if err != nil {
		return err
	}

	return nil
}

func (m *AlertMute) Add(ctx *ctx.Context) error {
	if err := m.Verify(); err != nil {
		return err
	}

	if err := m.FE2DB(); err != nil {
		return err
	}

	now := time.Now().Unix()
	m.CreateAt = now
	m.UpdateAt = now
	return Insert(ctx, m)
}

func (m *AlertMute) Update(ctx *ctx.Context, arm AlertMute) error {

	arm.Id = m.Id
	arm.GroupId = m.GroupId
	arm.CreateAt = m.CreateAt
	arm.CreateBy = m.CreateBy
	arm.UpdateAt = time.Now().Unix()

	err := arm.Verify()
	if err != nil {
		return err
	}

	if err := arm.FE2DB(); err != nil {
		return err
	}

	return DB(ctx).Model(m).Select("*").Updates(arm).Error
}

func (m *AlertMute) normalizeEmptyTags() {
	// Omitted or null tags mean no tag filtering. Keep the API field an array,
	// including for legacy rows, so clients can safely iterate over it.
	if len(m.Tags) == 0 || strings.TrimSpace(string(m.Tags)) == "null" {
		m.Tags = ormx.JSONArr("[]")
	}
}

func (m *AlertMute) FE2DB() error {
	m.normalizeEmptyTags()

	idsBytes, err := json.Marshal(m.DatasourceIdsJson)
	if err != nil {
		return err
	}
	m.DatasourceIds = string(idsBytes)

	periodicMutesBytes, err := json.Marshal(m.PeriodicMutesJson)
	if err != nil {
		return err
	}
	m.PeriodicMutes = string(periodicMutesBytes)

	if len(m.SeveritiesJson) > 0 {
		severitiesBytes, err := json.Marshal(m.SeveritiesJson)
		if err != nil {
			return err
		}
		m.Severities = string(severitiesBytes)
	}

	return nil
}

func (m *AlertMute) DB2FE() error {
	m.normalizeEmptyTags()

	err := json.Unmarshal([]byte(m.DatasourceIds), &m.DatasourceIdsJson)
	if err != nil {
		return err
	}

	if m.DatasourceIdsJson == nil {
		m.DatasourceIdsJson = []int64{}
	}

	err = json.Unmarshal([]byte(m.PeriodicMutes), &m.PeriodicMutesJson)
	if err != nil {
		return err
	}

	for i := range m.PeriodicMutesJson {
		if m.PeriodicMutesJson[i].EnableDaysOfMonth == nil {
			m.PeriodicMutesJson[i].EnableDaysOfMonth = []int{}
		}
	}

	if m.Severities != "" {
		err = json.Unmarshal([]byte(m.Severities), &m.SeveritiesJson)
		if err != nil {
			return err
		}
	}

	// 检查时间范围
	isWithinTime := false
	if m.MuteTimeType == TimeRange {
		isWithinTime = m.IsWithinTimeRange(time.Now().Unix())
	} else if m.MuteTimeType == Periodic {
		isWithinTime = m.IsWithinPeriodicMute(time.Now().Unix())
	} else {
		logger.Warningf("mute time type invalid, %d", m.MuteTimeType)
	}

	if isWithinTime {
		m.Activated = 1
	} else {
		m.Activated = 0
	}

	return err
}

func (m *AlertMute) UpdateFieldsMap(ctx *ctx.Context, fields map[string]interface{}) error {
	return DB(ctx).Model(m).Updates(fields).Error
}

func (m *AlertMute) IsWithinTimeRange(checkTime int64) bool {
	if checkTime < m.Btime || checkTime > m.Etime {
		return false
	}
	return true
}

func (m *AlertMute) IsWithinPeriodicMute(checkTime int64) bool {
	tm := time.Unix(checkTime, 0)
	for i := range m.PeriodicMutesJson {
		if m.PeriodicMutesJson[i].Match(tm) {
			return true
		}
	}
	return false
}

func AlertMuteDel(ctx *ctx.Context, ids []int64, bgid ...int64) error {
	if len(ids) == 0 {
		return nil
	}
	session := DB(ctx).Where("id in ?", ids)
	if len(bgid) > 0 {
		session = session.Where("group_id = ?", bgid[0])
	}
	return session.Delete(new(AlertMute)).Error
}

// AlertMuteBatchDelete deletes time-range alert mutes that expired before the
// given timestamp (etime > 0 AND etime < timestamp) and were created before
// the timestamp. Periodic mutes are skipped. Optionally restrict to the
// provided group IDs. Returns the number of rows deleted in this batch.
func AlertMuteBatchDelete(ctx *ctx.Context, timestamp int64, groupIds []int64, limit int) (int64, error) {
	db := DB(ctx).Where("mute_time_type = ? AND etime > 0 AND etime < ? AND create_at < ?", TimeRange, timestamp, timestamp)
	if len(groupIds) > 0 {
		db = db.Where("group_id IN (?)", groupIds)
	}
	res := db.Limit(limit).Delete(&AlertMute{})
	return res.RowsAffected, res.Error
}

func AlertMuteStatistics(ctx *ctx.Context) (*Statistics, error) {
	var stats []*Statistics
	if !ctx.IsCenter {
		s, err := poster.GetByUrls[*Statistics](ctx, "/v1/n9e/statistic?name=alert_mute")
		return s, err
	}

	session := DB(ctx).Model(&AlertMute{}).Select("count(*) as total", "max(update_at) as last_updated")

	err := session.Find(&stats).Error
	if err != nil {
		return nil, err
	}

	return stats[0], nil
}

func AlertMuteGetsAll(ctx *ctx.Context) ([]*AlertMute, error) {
	// get my cluster's mutes
	var lst []*AlertMute
	if !ctx.IsCenter {
		lst, err := poster.GetByUrls[[]*AlertMute](ctx, "/v1/n9e/active-alert-mutes")
		if err != nil {
			return nil, err
		}
		for i := 0; i < len(lst); i++ {
			lst[i].FE2DB()
		}
		return lst, err
	}

	session := DB(ctx).Model(&AlertMute{}).Where("disabled = 0")

	// Keep not-yet-active mutes: the cache only re-syncs on count/max(update_at)
	// change, so a mute reaching its btime would never be picked up if filtered
	// here. MatchMute checks the time window per event; only expired ones are dropped.
	now := time.Now().Unix()
	session = session.Where("(mute_time_type = ? AND etime >= ?) OR mute_time_type = ?", TimeRange, now, Periodic)

	err := session.Find(&lst).Error
	if err != nil {
		return nil, err
	}

	for i := 0; i < len(lst); i++ {
		lst[i].DB2FE()
	}

	return lst, err
}

func AlertMuteUpgradeToV6(ctx *ctx.Context, dsm map[string]Datasource) error {
	var lst []*AlertMute
	err := DB(ctx).Find(&lst).Error
	if err != nil {
		return err
	}

	for i := 0; i < len(lst); i++ {
		var ids []int64
		if lst[i].Cluster == "$all" {
			ids = append(ids, 0)
		} else {
			clusters := strings.Fields(lst[i].Cluster)
			for j := 0; j < len(clusters); j++ {
				if ds, exists := dsm[clusters[j]]; exists {
					ids = append(ids, ds.Id)
				}
			}
		}

		b, err := json.Marshal(ids)
		if err != nil {
			continue
		}
		lst[i].DatasourceIds = string(b)

		err = lst[i].UpdateFieldsMap(ctx, map[string]interface{}{
			"datasource_ids": lst[i].DatasourceIds,
		})
		if err != nil {
			logger.Errorf("update alert rule:%d datasource ids failed, %v", lst[i].Id, err)
		}
	}
	return nil
}
