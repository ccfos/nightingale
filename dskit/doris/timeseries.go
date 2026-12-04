package doris

import (
	"context"
	"fmt"
	"math"
	"strings"

	"github.com/ccfos/nightingale/v6/dskit/sqlbase"
	"github.com/ccfos/nightingale/v6/dskit/types"
	"github.com/prometheus/common/model"
)

const (
	TimeFieldFormatEpochMilli  = "epoch_millis"
	TimeFieldFormatEpochSecond = "epoch_second"
	TimeFieldFormatDateTime    = "datetime"
)

// 不再拼接SQL, 完全信赖用户的输入
type QueryParam struct {
	Database    string                     `json:"database"`
	Sql         string                     `json:"sql"`
	Keys        types.Keys                 `json:"keys" mapstructure:"keys"`
	PointBudget sqlbase.PointStorageBudget `json:"-" mapstructure:"-"`
}

var (
	DorisBannedOp = map[string]struct{}{
		"CREATE":   {},
		"INSERT":   {},
		"ALTER":    {},
		"REVOKE":   {},
		"DROP":     {},
		"RENAME":   {},
		"ATTACH":   {},
		"DETACH":   {},
		"OPTIMIZE": {},
		"TRUNCATE": {},
		"SET":      {},
	}
)

// Query executes a given SQL query in Doris and returns the results with MaxQueryRows check
func (d *Doris) Query(ctx context.Context, query *QueryParam) ([]map[string]interface{}, error) {
	if err := d.checkQuery(ctx, query); err != nil {
		return nil, err
	}
	rows, err := d.ExecQuery(ctx, query.Database, query.Sql)
	if err != nil {
		return nil, err
	}
	return rows, nil
}

// QueryStream applies the same SQL validation and row-count probe as Query.
func (d *Doris) QueryStream(ctx context.Context, query *QueryParam, limit int64, consume func(map[string]any) error) (int64, error) {
	if err := d.checkQuery(ctx, query); err != nil {
		return 0, err
	}
	return d.ExecQueryStream(ctx, query.Database, query.Sql, limit, consume)
}

func (d *Doris) checkQuery(ctx context.Context, query *QueryParam) error {
	// 不可信调用方（仪表盘匿名分享 token）额外走严格只读校验：
	// 下面的黑名单按空格切词，不构成安全边界
	if types.ReadOnlyEnforced(ctx) {
		if err := sqlbase.ValidateReadOnly(query.Sql); err != nil {
			return err
		}
	}

	// 校验SQL的合法性, 过滤掉 write请求
	sqlItem := strings.Split(strings.ToUpper(query.Sql), " ")
	for _, item := range sqlItem {
		if _, ok := DorisBannedOp[item]; ok {
			return fmt.Errorf("operation %s is forbid, only read db, please check your sql", item)
		}
	}

	// 检查查询结果行数
	err := d.CheckMaxQueryRows(ctx, query.Database, query.Sql)
	if err != nil {
		return err
	}

	return nil
}

// QueryTimeseries executes a time series data query using the given parameters with MaxQueryRows check
func (d *Doris) QueryTimeseries(ctx context.Context, query *QueryParam) ([]types.MetricValues, error) {
	// 使用 Query 方法执行查询，Query方法内部已包含MaxQueryRows检查
	rows, err := d.Query(ctx, query)
	if err != nil {
		return nil, err
	}

	return sqlbase.FormatMetricValues(query.Keys, rows), nil
}

// QueryTimeseriesStream streams SQL rows into a time series builder so callers can enforce
// series, point, and memory budgets before accumulating all rows.
func (d *Doris) QueryTimeseriesStream(ctx context.Context, query *QueryParam, onPoint func(newSeries bool, metric model.Metric) error) ([]types.MetricValues, error) {
	builder := sqlbase.NewMetricValuesBuilder(query.Keys)
	builder.PointBudget = query.PointBudget
	if _, err := d.QueryStream(ctx, query, math.MaxInt64, func(row map[string]any) error {
		return builder.AddRow(row, onPoint)
	}); err != nil {
		return nil, err
	}
	return builder.Build(), nil
}

// CheckMaxQueryRows checks if the query result exceeds the maximum allowed rows
// It uses SQL analysis to skip unnecessary checks for aggregate queries or queries with LIMIT <= maxRows
// For queries that need checking, it uses probe approach (LIMIT maxRows+1) instead of COUNT(*) for better performance
func (d *Doris) CheckMaxQueryRows(ctx context.Context, database, sql string) error {
	maxQueryRows := d.MaxQueryRows
	if maxQueryRows == 0 {
		maxQueryRows = 500
	}

	cleanedSQL := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(sql), ";"))

	// Step 1: Analyze SQL to determine if check is needed
	needsCheck, _, _ := NeedsRowCountCheck(cleanedSQL, maxQueryRows)
	if !needsCheck {
		return nil
	}

	// Step 2: Execute probe query (more efficient than COUNT(*))
	return d.probeRowCount(ctx, database, cleanedSQL, maxQueryRows)
}

// probeRowCount uses threshold probing to check row count
// It reads at most maxRows+1 rows, which is O(maxRows) instead of O(totalRows) for COUNT(*)
// Doris optimizes LIMIT queries by stopping scan early once limit is reached
func (d *Doris) probeRowCount(ctx context.Context, database, sql string, maxRows int) error {
	timeoutCtx, cancel := d.createTimeoutContext(ctx)
	defer cancel()

	// Probe SQL: only need to check if exceeds threshold, not actual data
	probeSQL := fmt.Sprintf("SELECT 1 FROM (%s) AS __probe_chk LIMIT %d", sql, maxRows+1)

	// The probe only needs a count. Read one row at a time using the same
	// temporary row budget as the subsequent stream, before its ordered turn.
	budget, _ := timeoutCtx.Value(streamRowBudgetKey{}).(rowBudget)
	count, err := d.readRows(timeoutCtx, database, probeSQL, math.MaxInt64, true, budget, func(map[string]any) error { return nil })
	if err != nil {
		return err
	}

	// If returned rows > maxRows, it exceeds the limit
	if count > int64(maxRows) {
		return fmt.Errorf("query result rows count exceeds the maximum limit %d", maxRows)
	}

	return nil
}
