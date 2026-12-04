// @Author: Ciusyan 5/17/24

package sqlbase

import (
	"crypto/md5"
	"encoding/json"
	"testing"
	"testing/synctest"
	"time"

	"github.com/ccfos/nightingale/v6/dskit/types"
	"github.com/stretchr/testify/require"
)

func TestMetricSeriesKeyPreservesLabelOrdering(t *testing.T) {
	b := NewMetricValuesBuilder(types.Keys{})
	key, err := b.seriesKey("v", map[string]string{"a": "z", "a=": "first", "__name__": "alias", "x": "a,b"})
	require.NoError(t, err)
	require.Equal(t, md5.Sum([]byte("__name__=alias,__name__=v,a==first,a=z,x=a,b")), key)
}

type slowMetricLabel time.Duration

func (delay slowMetricLabel) String() string {
	time.Sleep(time.Duration(delay))
	return "server1"
}

func TestFormatMetricValuesMaterializedDefaults(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		keys := types.Keys{ValueKey: "v", LabelKey: "host", Offset: 7}
		start := float64(time.Now().Unix() - 7)
		series := FormatMetricValues(keys, []map[string]any{
			{"v": 1, "host": "server1"},
			{"v": 2, "host": slowMetricLabel(2 * time.Second)},
		})
		require.Len(t, series, 1)
		require.Equal(t, [][]float64{{start, 1}, {start + 2, 2}}, series[0].Values)
		require.Nil(t, FormatMetricValues(keys, []map[string]any{{"host": "server1"}}))
	})
}

func TestFormatMetricValues(t *testing.T) {
	tests := []struct {
		name string
		keys types.Keys
		rows []map[string]interface{}
		want []types.MetricValues
	}{
		{
			name: "cases1",
			keys: types.Keys{
				ValueKey:   "grade a_grade",
				LabelKey:   "id student_name",
				TimeKey:    "update_time",
				TimeFormat: "2006-01-02 15:04:05",
			},
			rows: []map[string]interface{}{
				{
					"id":           "10007",
					"grade":        20003,
					"student_name": "邵子韬",
					"a_grade":      69,
					"update_time":  "2024-05-14 10:00:00",
				},
				{
					"id":           "10007",
					"grade":        20003,
					"student_name": "邵子韬",
					"a_grade":      69,
					"update_time":  "2024-05-14 10:05:00",
				},
				{
					"id":           "10007",
					"grade":        20003,
					"student_name": "邵子韬",
					"a_grade":      69,
					"update_time":  "2024-05-14 10:10:00",
				},
				{
					"id":           "10008",
					"grade":        20004,
					"student_name": "Ciusyan",
					"a_grade":      100,
					"update_time":  "2024-05-14 12:00:00",
				},
			},
		},
		{
			name: "test __time__ priority over time",
			keys: types.Keys{
				ValueKey: "value",
				LabelKey: "host",
			},
			rows: []map[string]interface{}{
				{
					"host":     "server1",
					"value":    100,
					"time":     int64(1715642100), // 这个应该被忽略
					"__time__": int64(1715642135), // 这个应该被使用
				},
			},
		},
		{
			name: "test fallback to time when __time__ not exists",
			keys: types.Keys{
				ValueKey: "value",
				LabelKey: "host",
			},
			rows: []map[string]interface{}{
				{
					"host":  "server2",
					"value": 200,
					"time":  int64(1715642200), // 应该使用这个
				},
			},
		},
		{
			name: "test __time__ alone without time field",
			keys: types.Keys{
				ValueKey: "value",
				LabelKey: "host",
			},
			rows: []map[string]interface{}{
				{
					"host":     "server3",
					"value":    300,
					"__time__": int64(1715642300), // 应该使用这个
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := FormatMetricValues(tt.keys, tt.rows)
			for _, g := range got {
				t.Log(g)
			}
		})
	}
}

func TestParseFloat64Value(t *testing.T) {

	ptr := func(val float64) *float64 {
		return &val
	}

	tests := []struct {
		name    string
		input   interface{}
		want    float64
		wantErr bool
	}{
		{"float64", 1.23, 1.23, false},
		{"float32", float32(1.23), float64(float32(1.23)), false},
		{"int", 123, 123, false},
		{"int64", int64(123), 123, false},
		{"uint", uint(123), 123, false},
		{"uint64", uint64(123), 123, false},
		{"string", "1.23", 1.23, false},
		{"[]byte", []byte("1.23"), 1.23, false},
		{"json.Number", json.Number("1.23"), 1.23, false},
		{"interface", interface{}(1.23), 1.23, false},
		{"pointer", ptr(1.23), 1.23, false},
		{"invalid string", "abc", 0, true},
		{"invalid type", struct{}{}, 0, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseFloat64Value(tt.input)
			if (err != nil) != tt.wantErr {
				t.Errorf("parseFloat64Value() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if got != tt.want {
				t.Errorf("parseFloat64Value() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseTime(t *testing.T) {

	ptrTime := func(t time.Time) *time.Time {
		return &t
	}

	tests := []struct {
		name    string
		input   interface{}
		format  string
		want    time.Time
		wantErr bool
	}{
		{"RFC3339", "2024-05-14T12:34:56Z", "", time.Date(2024, 5, 14, 12, 34, 56, 0, time.UTC), false},
		{"RFC3339Nano", "2024-05-14T12:34:56.789Z", "", time.Date(2024, 5, 14, 12, 34, 56, 789000000, time.UTC), false},
		{"Unix timestamp int", int64(1715642135), "", time.Unix(1715642135, 0), false},
		{"Unix timestamp float64", 1715642135.0, "", time.Unix(int64(1715642135), 0), false},
		{"custom format", "14/05/2024", "02/01/2006", time.Date(2024, 5, 14, 0, 0, 0, 0, time.UTC), false},
		{"slice", []byte("2024-05-14T12:34:56Z"), "", time.Date(2024, 5, 14, 12, 34, 56, 0, time.UTC), false},
		{"interface", interface{}("2024-05-14T12:34:56Z"), "", time.Date(2024, 5, 14, 12, 34, 56, 0, time.UTC), false},
		{"pointer", ptrTime(time.Date(2024, 5, 14, 12, 34, 56, 0, time.UTC)), "", time.Date(2024, 5, 14, 12, 34, 56, 0, time.UTC), false},
		{"invalid format", "14-05-2024", "02/01/2006", time.Time{}, true},
		{"invalid type", struct{}{}, "", time.Time{}, true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := ParseTime(tt.input, tt.format)
			if (err != nil) != tt.wantErr {
				t.Errorf("ParseTime() error = %v, wantErr %v", err, tt.wantErr)
				return
			}
			if !got.Equal(tt.want) {
				t.Errorf("ParseTime() = %v, want %v", got, tt.want)
			}
		})
	}
}
