// @Author: Ciusyan 5/20/24

package sqlbase

import (
	"context"
	"crypto/md5"
	"encoding/json"
	"fmt"
	"math"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/dskit/types"

	"github.com/prometheus/common/model"
	"gorm.io/gorm"
)

type QueryParam struct {
	Sql  string     `json:"sql"`
	Keys types.Keys `json:"keys" mapstructure:"keys"`
}

var (
	BannedOp = map[string]struct{}{
		"CREATE":   {},
		"INSERT":   {},
		"UPDATE":   {},
		"DELETE":   {},
		"ALTER":    {},
		"REVOKE":   {},
		"DROP":     {},
		"RENAME":   {},
		"TRUNCATE": {},
		"SET":      {},
	}
)

// Query executes a given SQL query and returns the results
func Query(ctx context.Context, db *gorm.DB, query *QueryParam) ([]map[string]interface{}, error) {
	// Untrusted callers (anonymous dashboard share tokens) additionally go
	// through the strict read-only check: the blacklist below splits on
	// spaces and is not a security boundary.
	if types.ReadOnlyEnforced(ctx) {
		if err := ValidateReadOnly(query.Sql); err != nil {
			return nil, err
		}
	}

	// Validate SQL to prevent write operations if needed
	sqlItem := strings.Split(strings.ToUpper(query.Sql), " ")
	for _, item := range sqlItem {
		if _, ok := BannedOp[item]; ok {
			return nil, fmt.Errorf("operation %s is forbidden, only read operations are allowed, please check your SQL", item)
		}
	}

	return ExecQuery(ctx, db, query.Sql)
}

// QueryTimeseries executes a time series data query using the given parameters
func QueryTimeseries(ctx context.Context, db *gorm.DB, query *QueryParam, ignoreDefault ...bool) ([]types.MetricValues, error) {
	rows, err := Query(ctx, db, query)
	if err != nil {
		return nil, err
	}

	return FormatMetricValues(query.Keys, rows, ignoreDefault...), nil
}

// PointStorageBudget accounts for temporary label keys and retained point storage.
// The caller releases remaining reservations when it discards the result.
type PointStorageBudget interface {
	ReserveBytes(int64) error
	Release(int64)
}

// MetricValuesBuilder incrementally aggregates query rows into sorted time-series metrics.
type MetricValuesBuilder struct {
	PointBudget      PointStorageBudget
	keys             types.Keys
	ignore           bool
	keyMap           map[string]string
	dataMap          map[[md5.Size]byte]*types.MetricValues
	rowsMaterialized bool
	hasMissingTime   bool
}

// NewMetricValuesBuilder creates an incremental builder matching FormatMetricValues semantics.
func NewMetricValuesBuilder(keys types.Keys, ignoreDefault ...bool) *MetricValuesBuilder {
	ignore := false
	if len(ignoreDefault) > 0 {
		ignore = ignoreDefault[0]
	}

	keyMap := make(map[string]string)
	for _, valueMetric := range strings.Split(keys.ValueKey, " ") {
		keyMap[valueMetric] = "value"
	}

	for _, labelMetric := range strings.Split(keys.LabelKey, " ") {
		keyMap[labelMetric] = "label"
	}

	if keys.TimeKey == "" {
		// 默认支持 __time__ 和 time 作为时间字段
		// 用户可以使用 as __time__ 来避免与表中已有的 time 字段冲突
		keyMap["__time__"] = "time"
		keyMap["time"] = "time"
	} else {
		keyMap[keys.TimeKey] = "time"
	}

	return &MetricValuesBuilder{
		keys:    keys,
		ignore:  ignore,
		keyMap:  keyMap,
		dataMap: make(map[[md5.Size]byte]*types.MetricValues),
	}
}

// AddRow incorporates one result row into the builder, invoking onPoint before adding a new
// series or point so callers can enforce row/point/memory budgets during streaming scans.
func (b *MetricValuesBuilder) AddRow(row map[string]interface{}, onPoint func(newSeries bool, metric model.Metric) error) error {
	labels := make(map[string]string)
	metricValue := make(map[string]float64)
	metricTs := make(map[string]float64)

	// Process each column based on its designated role (value, label, time)
	for k, v := range row {
		switch b.keyMap[k] {
		case "value":
			val, err := ParseFloat64Value(v)
			if err != nil {
				continue
			}
			metricValue[k] = val
		case "label":
			labels[k] = metricLabelValue(v)
		case "time":
			ts, err := ParseTime(v, b.keys.TimeFormat)
			if err != nil {
				continue
			}
			metricTs[k] = float64(ts.Unix())
		default:
			// Default to labels for any unrecognized columns
			if !b.ignore && b.keys.LabelKey == "" {
				// 只有当 labelKey 为空时，才将剩余的列作为 label
				labels[k] = metricLabelValue(v)
			}
		}
	}

	// Compile and store the metric values
	for metricName, value := range metricValue {
		// NaN 无法执行json.Marshal(), 接口会报错
		if math.IsNaN(value) {
			continue
		}

		key, err := b.seriesKey(metricName, labels)
		if err != nil {
			return err
		}

		// Append new values to the existing metric, if present
		var ts float64
		var exists bool

		if b.keys.TimeKey == "" {
			// 没有配置 timeKey，按优先级查找：__time__ > time
			ts, exists = metricTs["__time__"]
			if !exists {
				ts, exists = metricTs["time"]
			}
		} else {
			// 用户配置了 timeKey，使用用户配置的
			ts, exists = metricTs[b.keys.TimeKey]
		}

		if !exists {
			if b.rowsMaterialized {
				ts = b.defaultTime()
			} else {
				// Parsed timestamps are Unix seconds. Mark missing ones until the scan ends.
				ts = math.NaN()
				b.hasMissingTime = true
			}
		}

		series := b.dataMap[key]
		newSeries := series == nil
		var metrics model.Metric
		if newSeries {
			metrics = make(model.Metric, len(labels)+1)
			for k, v := range labels {
				metrics[model.LabelName(k)] = model.LabelValue(v)
			}
			metrics["__name__"] = model.LabelValue(metricName)
		}
		if onPoint != nil {
			if err := onPoint(newSeries, metrics); err != nil {
				return err
			}
		}
		if newSeries {
			series = &types.MetricValues{Metric: metrics}
		}
		if err := b.appendPoint(series, ts, value); err != nil {
			return err
		}
		if newSeries {
			b.dataMap[key] = series
		}
	}
	return nil
}

func metricLabelValue(value any) string {
	if s, ok := value.(string); ok {
		return s
	}
	return fmt.Sprint(value)
}

func (b *MetricValuesBuilder) seriesKey(metricName string, labels map[string]string) ([md5.Size]byte, error) {
	// Preserve the historical ordering of complete "key=value" strings,
	// including a user-provided __name__ alongside the synthetic metric name.
	partsLen := len("__name__=") + len(metricName)
	for k, v := range labels {
		partsLen += len(k) + 1 + len(v)
	}
	inputLen := partsLen + len(labels) // one comma between adjacent parts
	if b.PointBudget != nil {
		const stringHeaderBytes = 2 * (strconv.IntSize / 8)
		workspace := int64(partsLen) + int64(inputLen) + int64(len(labels)+1)*stringHeaderBytes
		if err := b.PointBudget.ReserveBytes(workspace); err != nil {
			return [md5.Size]byte{}, err
		}
		defer b.PointBudget.Release(workspace)
	}
	parts := make([]string, 0, len(labels)+1)
	for k, v := range labels {
		parts = append(parts, k+"="+v)
	}
	parts = append(parts, "__name__="+metricName)
	sort.Strings(parts)
	input := make([]byte, 0, inputLen)
	for i, part := range parts {
		if i > 0 {
			input = append(input, ',')
		}
		input = append(input, part...)
	}
	return md5.Sum(input), nil
}

func (b *MetricValuesBuilder) appendPoint(series *types.MetricValues, ts, value float64) error {
	if b.PointBudget != nil {
		const pointBytes = 2 * 8
		const headerBytes = 3 * (strconv.IntSize / 8)
		oldCap := cap(series.Values)
		newCap := oldCap
		allocationBytes := int64(pointBytes)
		if len(series.Values) == oldCap {
			newCap = max(1, 2*oldCap)
			allocationBytes += int64(newCap) * headerBytes
		}
		if err := b.PointBudget.ReserveBytes(allocationBytes); err != nil {
			return err
		}
		if newCap != oldCap {
			grown := make([][]float64, len(series.Values), newCap)
			copy(grown, series.Values)
			series.Values = grown
			b.PointBudget.Release(int64(oldCap) * headerBytes)
		}
	}
	series.Values = append(series.Values, []float64{ts, value})
	return nil
}

func (b *MetricValuesBuilder) defaultTime() float64 {
	return float64(time.Now().Unix()) - float64(b.keys.Offset)
}

// Build finalizes and returns all series with timestamps sorted ascending.
func (b *MetricValuesBuilder) Build() []types.MetricValues {
	if len(b.dataMap) == 0 {
		return nil
	}
	var defaultTime float64
	if b.hasMissingTime {
		defaultTime = b.defaultTime()
	}
	dataResps := make([]types.MetricValues, 0, len(b.dataMap))
	for _, v := range b.dataMap {
		if b.hasMissingTime {
			for _, point := range v.Values {
				if math.IsNaN(point[0]) {
					point[0] = defaultTime
				}
			}
		}
		sort.Slice(v.Values, func(i, j int) bool { return v.Values[i][0] < v.Values[j][0] }) // Sort by timestamp
		dataResps = append(dataResps, *v)
	}
	b.hasMissingTime = false
	return dataResps
}

func FormatMetricValues(keys types.Keys, rows []map[string]interface{}, ignoreDefault ...bool) []types.MetricValues {
	builder := NewMetricValuesBuilder(keys, ignoreDefault...)
	builder.rowsMaterialized = true
	for _, row := range rows {
		_ = builder.AddRow(row, nil)
	}
	return builder.Build()
}

// ParseFloat64Value attempts to convert an interface{} to float64 using reflection
func ParseFloat64Value(val interface{}) (float64, error) {
	v := reflect.ValueOf(val)
	switch v.Kind() {
	case reflect.Float64, reflect.Float32:
		return v.Float(), nil
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		return float64(v.Int()), nil
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return float64(v.Uint()), nil
	case reflect.String:
		return strconv.ParseFloat(v.String(), 64)
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			return strconv.ParseFloat(string(v.Bytes()), 64)
		}
	case reflect.Interface:
		return ParseFloat64Value(v.Interface())
	case reflect.Ptr:
		if !v.IsNil() {
			return ParseFloat64Value(v.Elem().Interface())
		}
	case reflect.Struct:
		if num, ok := val.(json.Number); ok {
			return num.Float64()
		}
	}
	return 0, fmt.Errorf("cannot convert type %T to float64", val)
}

// ParseTime attempts to parse a time value from an interface{} using a specified format
func ParseTime(val interface{}, format string) (time.Time, error) {
	v := reflect.ValueOf(val)
	switch v.Kind() {
	case reflect.String:
		str := v.String()
		return parseTimeFromString(str, format)
	case reflect.Slice:
		if v.Type().Elem().Kind() == reflect.Uint8 {
			str := string(v.Bytes())
			return parseTimeFromString(str, format)
		}
	case reflect.Int, reflect.Int64:
		return time.Unix(v.Int(), 0), nil
	case reflect.Float64:
		return time.Unix(int64(v.Float()), 0), nil
	case reflect.Interface:
		return ParseTime(v.Interface(), format)
	case reflect.Ptr:
		if !v.IsNil() {
			return ParseTime(v.Elem().Interface(), format)
		}
	case reflect.Struct:
		if t, ok := val.(time.Time); ok {
			return t, nil
		}
	}
	return time.Time{}, fmt.Errorf("invalid time value type: %v", val)
}

func parseTimeFromString(str, format string) (time.Time, error) {
	// If a custom time format is provided, use it to parse the string
	if format != "" {
		parsedTime, err := time.Parse(format, str)
		if err == nil {
			return parsedTime, nil
		}
		return time.Time{}, fmt.Errorf("failed to parse time '%s' with format '%s': %v", str, format, err)
	}

	// Try to parse the string as RFC3339, RFC3339Nano, or Unix timestamp
	if parsedTime, err := time.Parse(time.RFC3339, str); err == nil {
		return parsedTime, nil
	}

	if parsedTime, err := time.Parse(time.DateTime, str); err == nil {
		return parsedTime, nil
	}

	if parsedTime, err := time.Parse("2006-01-02 15:04:05.000000", str); err == nil {
		return parsedTime, nil
	}
	if parsedTime, err := time.Parse(time.RFC3339Nano, str); err == nil {
		return parsedTime, nil
	}
	if timestamp, err := strconv.ParseInt(str, 10, 64); err == nil {
		return time.Unix(timestamp, 0), nil
	}
	if timestamp, err := strconv.ParseFloat(str, 64); err == nil {
		return time.Unix(int64(timestamp), 0), nil
	}

	return time.Time{}, fmt.Errorf("failed to parse time '%s'", str)
}
