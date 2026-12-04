package doris

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/datasource"
	"github.com/ccfos/nightingale/v6/dskit/doris"
	"github.com/ccfos/nightingale/v6/dskit/sqlbase"
	"github.com/ccfos/nightingale/v6/dskit/types"
	"github.com/ccfos/nightingale/v6/models"
	"github.com/ccfos/nightingale/v6/pkg/macros"

	"github.com/mitchellh/mapstructure"
	"github.com/prometheus/common/model"
	"github.com/toolkits/pkg/logger"

	"github.com/ccfos/nightingale/v6/pkg/logx"
)

const (
	DorisType = "doris"
)

func init() {
	datasource.RegisterDatasource(DorisType, new(Doris))
}

type Doris struct {
	doris.Doris `json:",inline" mapstructure:",squash"`
}

var _ datasource.ReadAddrApplier = (*Doris)(nil)

type QueryParam struct {
	Ref        string          `json:"ref" mapstructure:"ref"`
	Database   string          `json:"database" mapstructure:"database"`
	Table      string          `json:"table" mapstructure:"table"`
	SQL        string          `json:"sql" mapstructure:"sql"`
	Keys       datasource.Keys `json:"keys" mapstructure:"keys"`
	Limit      int             `json:"limit" mapstructure:"limit"`
	From       int64           `json:"from" mapstructure:"from"`
	To         int64           `json:"to" mapstructure:"to"`
	TimeField  string          `json:"time_field" mapstructure:"time_field"`
	TimeFormat string          `json:"time_format" mapstructure:"time_format"`
	Interval   int64           `json:"interval" mapstructure:"interval"` // 查询时间间隔（秒）
	Offset     int             `json:"offset" mapstructure:"offset"`     // 延迟计算，不在使用通用配置delay
}

func (d *Doris) InitClient() error {
	if len(d.Addr) == 0 {
		return fmt.Errorf("not found doris addr, please check datasource config")
	}
	if _, err := d.NewConn(context.TODO(), ""); err != nil {
		return err
	}
	return nil
}

func (d *Doris) Init(settings map[string]interface{}) (datasource.Datasource, error) {
	newest := new(Doris)
	err := mapstructure.Decode(settings, newest)
	return newest, err
}

func (d *Doris) Validate(ctx context.Context) error {
	if len(d.Addr) == 0 || len(strings.TrimSpace(d.Addr)) == 0 {
		return fmt.Errorf("doris addr is invalid, please check datasource setting")
	}

	if len(strings.TrimSpace(d.User)) == 0 {
		return fmt.Errorf("doris user is invalid, please check datasource setting")
	}

	return nil
}

// Equal compares whether two objects are the same, used for caching
func (d *Doris) Equal(p datasource.Datasource) bool {
	newest, ok := p.(*Doris)
	if !ok {
		logger.Errorf("unexpected plugin type, expected is doris")
		return false
	}

	return d.Addr == newest.Addr &&
		d.InternalAddr == newest.InternalAddr &&
		d.FeAddr == newest.FeAddr &&
		d.User == newest.User &&
		d.Password == newest.Password &&
		d.EnableWrite == newest.EnableWrite &&
		d.UserWrite == newest.UserWrite &&
		d.PasswordWrite == newest.PasswordWrite &&
		d.MaxQueryRows == newest.MaxQueryRows &&
		d.Timeout == newest.Timeout &&
		d.MaxIdleConns == newest.MaxIdleConns &&
		d.MaxOpenConns == newest.MaxOpenConns &&
		d.ConnMaxLifetime == newest.ConnMaxLifetime &&
		d.ClusterName == newest.ClusterName
}

func (d *Doris) MakeLogQuery(ctx context.Context, query interface{}, eventTags []string, start, end int64) (interface{}, error) {
	return nil, nil
}

func (d *Doris) MakeTSQuery(ctx context.Context, query interface{}, eventTags []string, start, end int64) (interface{}, error) {
	return nil, nil
}

func (d *Doris) QueryMapData(ctx context.Context, query interface{}) ([]map[string]string, error) {
	items, _, err := d.QueryLog(ctx, query)
	if err != nil {
		return nil, err
	}

	logs := make([]map[string]string, 0, len(items))
	for _, item := range items {
		row, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		m := make(map[string]string, len(row))
		for k, v := range row {
			if v == nil {
				continue
			}
			switch val := v.(type) {
			case string:
				m[k] = val
			case []byte:
				m[k] = string(val)
			default:
				b, err := json.Marshal(v)
				if err != nil {
					m[k] = fmt.Sprintf("%v", v)
				} else {
					m[k] = string(b)
				}
			}
		}
		if len(m) > 0 {
			logs = append(logs, m)
		}
	}
	return logs, nil
}

func prepareDataQuery(query interface{}) (*QueryParam, *doris.QueryParam, error) {
	dorisQueryParam := new(QueryParam)
	if err := mapstructure.Decode(query, dorisQueryParam); err != nil {
		return nil, nil, err
	}

	if dorisQueryParam.Keys.ValueKey == "" {
		return nil, nil, fmt.Errorf("valueKey is required")
	}

	// 设置默认 interval
	if dorisQueryParam.Interval == 0 {
		dorisQueryParam.Interval = 60
	}

	// 计算时间范围
	now := time.Now().Unix()
	var start, end int64
	if dorisQueryParam.To != 0 && dorisQueryParam.From != 0 {
		end = dorisQueryParam.To
		start = dorisQueryParam.From
	} else {
		end = now
		start = end - dorisQueryParam.Interval
	}

	if dorisQueryParam.Offset != 0 {
		end -= int64(dorisQueryParam.Offset)
		start -= int64(dorisQueryParam.Offset)
	}

	dorisQueryParam.From = start
	dorisQueryParam.To = end

	if strings.Contains(dorisQueryParam.SQL, "$__") {
		var err error
		dorisQueryParam.SQL, err = macros.Macro(dorisQueryParam.SQL, dorisQueryParam.From, dorisQueryParam.To, DorisType)
		if err != nil {
			return nil, nil, err
		}
	}

	return dorisQueryParam, &doris.QueryParam{
		Database: dorisQueryParam.Database,
		Sql:      dorisQueryParam.SQL,
		Keys: types.Keys{
			ValueKey: dorisQueryParam.Keys.ValueKey,
			LabelKey: dorisQueryParam.Keys.LabelKey,
			TimeKey:  dorisQueryParam.Keys.TimeKey,
			Offset:   dorisQueryParam.Offset,
		},
	}, nil
}

func (d *Doris) QueryData(ctx context.Context, query interface{}) ([]models.DataResp, error) {
	// Local alerts return the SQL connection before formatting the time series.
	return d.queryData(ctx, query, d.QueryTimeseries)
}

// QueryDataBounded streams Doris SQL rows into time series and invokes onPoint on each
// emitted point so callers can enforce series, point, and byte budgets mid-scan.
func (d *Doris) QueryDataBounded(ctx context.Context, query interface{}, onPoint func(newSeries bool, metric model.Metric) error) ([]models.DataResp, error) {
	return d.QueryDataWithPointBudget(ctx, query, nil, onPoint)
}

// QueryDataWithPointBudget reserves point and index storage before growing each series.
// The caller owns these reservations until the result is encoded or discarded.
func (d *Doris) QueryDataWithPointBudget(ctx context.Context, query interface{}, budget sqlbase.PointStorageBudget, onPoint func(newSeries bool, metric model.Metric) error) ([]models.DataResp, error) {
	return d.queryData(ctx, query, func(ctx context.Context, param *doris.QueryParam) ([]types.MetricValues, error) {
		param.PointBudget = budget
		return d.QueryTimeseriesStream(ctx, param, onPoint)
	})
}

func (d *Doris) queryData(ctx context.Context, query interface{}, fetch func(context.Context, *doris.QueryParam) ([]types.MetricValues, error)) ([]models.DataResp, error) {
	dorisQueryParam, param, err := prepareDataQuery(query)
	if err != nil {
		return nil, err
	}

	items, err := fetch(ctx, param)
	if err != nil {
		logx.Warningf(ctx, "query:%+v get data err:%v", dorisQueryParam, err)
		return []models.DataResp{}, err
	}
	data := make([]models.DataResp, 0, len(items))
	for i := range items {
		data = append(data, models.DataResp{
			Ref:    dorisQueryParam.Ref,
			Metric: items[i].Metric,
			Values: items[i].Values,
		})
	}

	// parse resp to time series data
	logx.Infof(ctx, "req:%+v keys:%+v \n data:%v", dorisQueryParam, dorisQueryParam.Keys, data)

	return data, nil
}

func (d *Doris) QueryLog(ctx context.Context, query interface{}) ([]interface{}, int64, error) {
	param, err := prepareLogQuery(query)
	if err != nil {
		return nil, 0, err
	}
	items, err := d.Query(ctx, param)
	if err != nil {
		return []interface{}{}, 0, err
	}
	logs := make([]interface{}, 0, len(items))
	for _, row := range items {
		logs = append(logs, row)
	}
	return logs, int64(len(logs)), nil
}

// QueryLogStream shares QueryLog's decoding, time macros, SQL validation and
// row-count check without collecting the returned rows.
func (d *Doris) QueryLogStream(ctx context.Context, query interface{}, limit int64, consume func(map[string]any) error) (int64, error) {
	param, err := prepareLogQuery(query)
	if err != nil {
		return 0, err
	}
	return d.QueryStream(ctx, param, limit, consume)
}

func prepareLogQuery(query interface{}) (*doris.QueryParam, error) {
	dorisQueryParam := new(QueryParam)
	if err := mapstructure.Decode(query, dorisQueryParam); err != nil {
		return nil, err
	}

	// 记录规则预览场景下，只传了interval, 没有传From和To
	now := time.Now().Unix()
	if dorisQueryParam.To == 0 && dorisQueryParam.From == 0 && dorisQueryParam.Interval != 0 {
		dorisQueryParam.To = now
		dorisQueryParam.From = now - dorisQueryParam.Interval
	}

	if dorisQueryParam.Offset != 0 {
		dorisQueryParam.To -= int64(dorisQueryParam.Offset)
		dorisQueryParam.From -= int64(dorisQueryParam.Offset)
	}

	if strings.Contains(dorisQueryParam.SQL, "$__") {
		var err error
		dorisQueryParam.SQL, err = macros.Macro(dorisQueryParam.SQL, dorisQueryParam.From, dorisQueryParam.To, DorisType)
		if err != nil {
			return nil, err
		}
	}

	return &doris.QueryParam{Database: dorisQueryParam.Database, Sql: dorisQueryParam.SQL}, nil
}

func (d *Doris) DescribeTable(ctx context.Context, query interface{}) ([]*types.ColumnProperty, error) {
	dorisQueryParam := new(QueryParam)
	if err := mapstructure.Decode(query, dorisQueryParam); err != nil {
		return nil, err
	}
	return d.DescTable(ctx, dorisQueryParam.Database, dorisQueryParam.Table)
}
