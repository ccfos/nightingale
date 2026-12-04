package doris

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/ccfos/nightingale/v6/dskit/pool"
	"github.com/ccfos/nightingale/v6/dskit/sqlbase"
	"github.com/ccfos/nightingale/v6/dskit/types"

	_ "github.com/go-sql-driver/mysql" // MySQL driver
	"github.com/mitchellh/mapstructure"
)

const (
	ShowIndexFieldIndexType  = "index_type"
	ShowIndexFieldColumnName = "column_name"
	ShowIndexKeyName         = "key_name"

	SQLShowIndex     = "SHOW INDEX FROM "
	sqlShowDatabases = "SHOW DATABASES"
)

// Doris struct to hold connection details and the connection object
type Doris struct {
	Addr            string `json:"doris.addr" mapstructure:"doris.addr"`                   // fe mysql endpoint (center-reachable)
	InternalAddr    string `json:"doris.internal_addr" mapstructure:"doris.internal_addr"` // fe mysql endpoint for edge process
	FeAddr          string `json:"doris.fe_addr" mapstructure:"doris.fe_addr"`             // fe http endpoint
	User            string `json:"doris.user" mapstructure:"doris.user"`                   //
	Password        string `json:"doris.password" mapstructure:"doris.password"`           //
	Timeout         int    `json:"doris.timeout" mapstructure:"doris.timeout"`             // ms
	MaxIdleConns    int    `json:"doris.max_idle_conns" mapstructure:"doris.max_idle_conns"`
	MaxOpenConns    int    `json:"doris.max_open_conns" mapstructure:"doris.max_open_conns"`
	ConnMaxLifetime int    `json:"doris.conn_max_lifetime" mapstructure:"doris.conn_max_lifetime"`
	MaxQueryRows    int    `json:"doris.max_query_rows" mapstructure:"doris.max_query_rows"`
	ClusterName     string `json:"doris.cluster_name" mapstructure:"doris.cluster_name"`
	EnableWrite     bool   `json:"doris.enable_write" mapstructure:"doris.enable_write"`
	// 写用户，用来区分读写用户，减少数据源
	UserWrite     string `json:"doris.user_write" mapstructure:"doris.user_write"`
	PasswordWrite string `json:"doris.password_write" mapstructure:"doris.password_write"`
}

// ResolveReadAddr returns the effective FE MySQL read address for the current process.
// Edge (isCenter=false) prefers localAddr when non-empty; otherwise falls back to centerAddr.
// Write path (FeAddr) is independent and never selected here.
func ResolveReadAddr(isCenter bool, centerAddr, localAddr string) string {
	if !isCenter {
		if la := strings.TrimSpace(localAddr); la != "" {
			return la
		}
	}
	return strings.TrimSpace(centerAddr)
}

// ApplyReadAddr rewrites Addr in-process to the effective read address for edge/center identity.
// Does not persist settings; call once at datasource init before opening connections.
func (d *Doris) ApplyReadAddr(isCenter bool) (usedLocal bool) {
	if d == nil {
		return false
	}
	local := strings.TrimSpace(d.InternalAddr)
	resolved := ResolveReadAddr(isCenter, d.Addr, local)
	usedLocal = !isCenter && local != ""
	d.Addr = resolved
	return usedLocal
}

// NewDorisWithSettings initializes a new Doris instance with the given settings
func NewDorisWithSettings(ctx context.Context, settings interface{}) (*Doris, error) {
	newest := new(Doris)
	settingsMap := map[string]interface{}{}
	if reflect.TypeOf(settings).Kind() == reflect.String {
		if err := json.Unmarshal([]byte(settings.(string)), &settingsMap); err != nil {
			return nil, err
		}
	} else {
		var assert bool
		settingsMap, assert = settings.(map[string]interface{})
		if !assert {
			return nil, errors.New("settings type invalid")
		}
	}
	if err := mapstructure.Decode(settingsMap, newest); err != nil {
		return nil, err
	}
	newest.ApplyDefaults()

	return newest, nil
}

// ApplyDefaults populates zero-valued runtime defaults before the Doris client is shared concurrently.
func (d *Doris) ApplyDefaults() {
	if d == nil {
		return
	}
	if d.Timeout == 0 {
		d.Timeout = 60000
	}
	d.MaxIdleConns, d.MaxOpenConns, d.ConnMaxLifetime = d.effectivePoolConfig()
	if d.MaxQueryRows == 0 {
		d.MaxQueryRows = 500
	}
}

func (d *Doris) effectivePoolConfig() (maxIdleConns, maxOpenConns, connMaxLifetime int) {
	maxIdleConns = d.MaxIdleConns
	if maxIdleConns == 0 {
		maxIdleConns = 10
	}
	maxOpenConns = d.MaxOpenConns
	if maxOpenConns == 0 {
		maxOpenConns = 100
	}
	connMaxLifetime = d.ConnMaxLifetime
	if connMaxLifetime == 0 {
		connMaxLifetime = 14400
	}
	return maxIdleConns, maxOpenConns, connMaxLifetime
}

// NewConn establishes a new connection to Doris
func (d *Doris) NewConn(ctx context.Context, database string) (*sql.DB, error) {
	if len(d.Addr) == 0 {
		return nil, errors.New("empty fe-node addr")
	}
	if database != "" {
		if err := sqlbase.ValidateIdentifier(database); err != nil {
			return nil, fmt.Errorf("doris connect: %w", err)
		}
	}

	maxIdleConns, maxOpenConns, connMaxLifetime := d.effectivePoolConfig()

	var keys []string
	keys = append(keys, d.Addr)
	keys = append(keys, d.User, d.Password)
	if len(database) > 0 {
		keys = append(keys, database)
	}
	cachedKey := strings.Join(keys, ":")
	// cache conn with database
	conn, ok := pool.PoolClient.Load(cachedKey)
	if ok {
		return conn.(*sql.DB), nil
	}

	// Simplified connection logic for Doris using MySQL driver
	dsn := d.readDSN(database)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}

	// Set connection pool configuration
	db.SetMaxIdleConns(maxIdleConns)
	db.SetMaxOpenConns(maxOpenConns)
	db.SetConnMaxLifetime(time.Duration(connMaxLifetime) * time.Second)

	actual, loaded := pool.PoolClient.LoadOrStore(cachedKey, db)
	if loaded {
		_ = db.Close()
		return actual.(*sql.DB), nil
	}
	return db, nil
}

// NewWriteConn establishes a new connection to Doris for write operations
// When EnableWrite is true and UserWrite is configured, it uses the write user credentials
// Otherwise, it reuses the read connection from NewConn
func (d *Doris) NewWriteConn(ctx context.Context, database string) (*sql.DB, error) {
	// If write user is not configured, reuse the read connection
	if !d.EnableWrite || len(d.UserWrite) == 0 {
		return d.NewConn(ctx, database)
	}

	if len(d.Addr) == 0 {
		return nil, errors.New("empty fe-node addr")
	}
	if database != "" {
		if err := sqlbase.ValidateIdentifier(database); err != nil {
			return nil, fmt.Errorf("doris connect: %w", err)
		}
	}

	maxIdleConns, maxOpenConns, connMaxLifetime := d.effectivePoolConfig()

	// Use write user credentials
	user := d.UserWrite
	password := d.PasswordWrite

	var keys []string
	keys = append(keys, d.Addr)
	keys = append(keys, user, password)
	if len(database) > 0 {
		keys = append(keys, database)
	}
	cachedKey := strings.Join(keys, ":")
	// cache conn with database
	conn, ok := pool.PoolClient.Load(cachedKey)
	if ok {
		return conn.(*sql.DB), nil
	}

	// Simplified connection logic for Doris using MySQL driver
	dsn := fmt.Sprintf("%s:%s@tcp(%s)/%s?charset=utf8", user, password, d.Addr, database)
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, err
	}

	// Set connection pool configuration for write connections
	// Use more conservative values since write operations are typically less frequent
	writeMaxIdleConns := max(maxIdleConns/5, 2)
	writeMaxOpenConns := max(maxOpenConns/10, 5)

	db.SetMaxIdleConns(writeMaxIdleConns)
	db.SetMaxOpenConns(writeMaxOpenConns)
	db.SetConnMaxLifetime(time.Duration(connMaxLifetime) * time.Second)

	actual, loaded := pool.PoolClient.LoadOrStore(cachedKey, db)
	if loaded {
		_ = db.Close()
		return actual.(*sql.DB), nil
	}
	return db, nil
}

// createTimeoutContext creates a context with timeout based on Doris configuration
func (d *Doris) createTimeoutContext(ctx context.Context) (context.Context, context.CancelFunc) {
	timeout := d.Timeout
	if timeout == 0 {
		timeout = 60000
	}
	return context.WithTimeout(ctx, time.Duration(timeout)*time.Millisecond)
}

// ShowDatabases lists all databases in Doris
func (d *Doris) ShowDatabases(ctx context.Context) ([]string, error) {
	timeoutCtx, cancel := d.createTimeoutContext(ctx)
	defer cancel()

	db, err := d.NewConn(timeoutCtx, "")
	if err != nil {
		return []string{}, err
	}

	rows, err := db.QueryContext(timeoutCtx, sqlShowDatabases)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	databases := make([]string, 0)
	for rows.Next() {
		var dbName string
		if err := rows.Scan(&dbName); err != nil {
			continue
		}
		databases = append(databases, dbName)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating rows: %w", err)
	}
	return databases, nil
}

// ShowResources lists all resources with type resourceType in Doris
func (d *Doris) ShowResources(ctx context.Context, resourceType string) ([]string, error) {
	timeoutCtx, cancel := d.createTimeoutContext(ctx)
	defer cancel()

	db, err := d.NewConn(timeoutCtx, "")
	if err != nil {
		return []string{}, err
	}

	// Doris 不支持对 SHOW 语句做服务端预编译（DSN 未开 interpolateParams），
	// 无法使用 ? 占位符，故用白名单校验后拼接，防止注入
	validResourceTypes := []string{"ODBC_CATALOG", "S3", "JDBC", "HDFS", "HMS", "ES", "AZURE"}
	if !slices.Contains(validResourceTypes, strings.ToUpper(resourceType)) {
		return nil, fmt.Errorf("invalid resource type: %s", resourceType)
	}

	// 使用 SHOW RESOURCES 命令
	query := fmt.Sprintf("SHOW RESOURCES WHERE RESOURCETYPE = '%s'", resourceType)
	rows, err := db.QueryContext(timeoutCtx, query)
	if err != nil {
		return nil, fmt.Errorf("failed to execute query: %w", err)
	}
	defer rows.Close()

	distinctName := make(map[string]struct{})

	// 获取列信息
	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("failed to get columns: %w", err)
	}

	// 准备接收数据的变量
	values := make([]interface{}, len(columns))
	valuePtrs := make([]interface{}, len(columns))
	for i := range values {
		valuePtrs[i] = &values[i]
	}

	// 遍历结果集
	for rows.Next() {
		err := rows.Scan(valuePtrs...)
		if err != nil {
			return nil, fmt.Errorf("error scanning row: %w", err)
		}
		// 提取资源名称并添加到 map 中（自动去重）
		if name, ok := values[0].([]byte); ok {
			distinctName[string(name)] = struct{}{}
		} else if nameStr, ok := values[0].(string); ok {
			distinctName[nameStr] = struct{}{}
		}
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating rows: %w", err)
	}

	// 将 map 转换为切片
	resources := make([]string, 0)
	for name := range distinctName {
		resources = append(resources, name)
	}

	return resources, nil
}

// ShowTables lists all tables in a given database
func (d *Doris) ShowTables(ctx context.Context, database string) ([]string, error) {
	query, err := showTablesSQL(database)
	if err != nil {
		return nil, err
	}
	timeoutCtx, cancel := d.createTimeoutContext(ctx)
	defer cancel()

	db, err := d.NewConn(timeoutCtx, database)
	if err != nil {
		return nil, err
	}

	rows, err := db.QueryContext(timeoutCtx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	tables := make([]string, 0)
	for rows.Next() {
		var tableName string
		if err := rows.Scan(&tableName); err != nil {
			continue
		}
		tables = append(tables, tableName)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating rows: %w", err)
	}
	return tables, nil
}

func showTablesSQL(database string) (string, error) {
	if err := sqlbase.ValidateIdentifier(database); err != nil {
		return "", fmt.Errorf("show tables: %w", err)
	}
	return "SHOW TABLES IN " + sqlbase.QuoteBacktick(database), nil
}

// ShowDatabasesStream visits names synchronously and stops on the first consumer error.
func (d *Doris) ShowDatabasesStream(ctx context.Context, visit func(string) error) error {
	return d.streamNames(ctx, "", sqlShowDatabases, visit)
}

// ShowTablesStream uses the same database and statement as ShowTables.
func (d *Doris) ShowTablesStream(ctx context.Context, database string, visit func(string) error) error {
	query, err := showTablesSQL(database)
	if err != nil {
		return err
	}
	return d.streamNames(ctx, database, query, visit)
}

func (d *Doris) streamNames(ctx context.Context, database, query string, visit func(string) error) error {
	_, err := d.ExecQueryStream(ctx, database, query, math.MaxInt64, func(row map[string]any) error {
		// SHOW returns a single text column whose label depends on the database.
		if len(row) == 1 {
			for _, value := range row {
				if name, ok := value.(string); ok {
					return visit(name)
				}
			}
		}
		return nil
	})
	return err
}

// DescTable describes the schema of a specified table in Doris
func (d *Doris) DescTable(ctx context.Context, database, table string) ([]*types.ColumnProperty, error) {
	if err := sqlbase.ValidateIdentifier(database); err != nil {
		return nil, fmt.Errorf("describe table: %w", err)
	}
	if err := sqlbase.ValidateIdentifier(table); err != nil {
		return nil, fmt.Errorf("describe table: %w", err)
	}
	timeoutCtx, cancel := d.createTimeoutContext(ctx)
	defer cancel()

	db, err := d.NewConn(timeoutCtx, database)
	if err != nil {
		return nil, err
	}

	query := "DESCRIBE " + sqlbase.QuoteBacktick(database) + "." + sqlbase.QuoteBacktick(table)
	rows, err := db.QueryContext(timeoutCtx, query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	// 日志报表中需要把 .type 转化成内部类型
	// TODO: 是否有复合类型, Array/JSON/Tuple/Nested, 是否有更多的类型
	convertDorisType := func(origin string) (string, bool) {
		lower := strings.ToLower(origin)
		switch lower {
		case "double":
			return types.LogExtractValueTypeFloat, true

		case "datetime", "date":
			return types.LogExtractValueTypeDate, false

		case "text":
			return types.LogExtractValueTypeText, true

		default:
			if strings.Contains(lower, "int") {
				return types.LogExtractValueTypeLong, true
			}
			// 日期类型统一按照.date处理
			if strings.HasPrefix(lower, "date") {
				return types.LogExtractValueTypeDate, false
			}
			if strings.HasPrefix(lower, "varchar") || strings.HasPrefix(lower, "char") {
				return types.LogExtractValueTypeText, true
			}
			if strings.HasPrefix(lower, "decimal") {
				return types.LogExtractValueTypeFloat, true
			}
		}

		return origin, false
	}

	var columns []*types.ColumnProperty
	for rows.Next() {
		var (
			field        string
			typ          string
			null         string
			key          string
			defaultValue sql.NullString
			extra        string
		)
		if err := rows.Scan(&field, &typ, &null, &key, &defaultValue, &extra); err != nil {
			continue
		}
		type2, indexable := convertDorisType(typ)
		columns = append(columns, &types.ColumnProperty{
			Field: field,
			Type:  typ, // You might want to convert MySQL types to your custom types

			Type2:     type2,
			Indexable: indexable,
		})
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating rows: %w", err)
	}
	return columns, nil
}

type TableIndexInfo struct {
	ColumnName string `json:"column_name"`
	IndexName  string `json:"index_name"`
	IndexType  string `json:"index_type"`
}

// ShowIndexes 查询表的所有索引信息
func (d *Doris) ShowIndexes(ctx context.Context, database, table string) ([]TableIndexInfo, error) {
	if database == "" || table == "" {
		return nil, fmt.Errorf("database and table names cannot be empty")
	}
	if err := sqlbase.ValidateIdentifier(database); err != nil {
		return nil, fmt.Errorf("show indexes: %w", err)
	}
	if err := sqlbase.ValidateIdentifier(table); err != nil {
		return nil, fmt.Errorf("show indexes: %w", err)
	}

	tCtx, cancel := d.createTimeoutContext(ctx)
	defer cancel()

	db, err := d.NewConn(tCtx, database)
	if err != nil {
		return nil, err
	}

	querySQL := fmt.Sprintf("%s %s.%s", SQLShowIndex, sqlbase.QuoteBacktick(database), sqlbase.QuoteBacktick(table))
	rows, err := db.QueryContext(tCtx, querySQL)
	if err != nil {
		return nil, fmt.Errorf("failed to query indexes: %w", err)
	}
	defer rows.Close()

	columns, err := rows.Columns()
	if err != nil {
		return nil, fmt.Errorf("failed to get columns: %w", err)
	}
	count := len(columns)

	// 预映射列索引
	colIdx := map[string]int{
		ShowIndexKeyName:         -1,
		ShowIndexFieldColumnName: -1,
		ShowIndexFieldIndexType:  -1,
	}
	for i, col := range columns {
		lCol := strings.ToLower(col)
		if lCol == ShowIndexKeyName || lCol == ShowIndexFieldColumnName || lCol == ShowIndexFieldIndexType {
			colIdx[lCol] = i
		}
	}

	var result []TableIndexInfo
	for rows.Next() {
		// 使用 sql.RawBytes 可以接受任何类型并转为 string，避免复杂的类型断言
		scanArgs := make([]interface{}, count)
		values := make([]sql.RawBytes, count)
		for i := range values {
			scanArgs[i] = &values[i]
		}

		if err = rows.Scan(scanArgs...); err != nil {
			return nil, err
		}

		info := TableIndexInfo{}
		if i := colIdx[ShowIndexFieldColumnName]; i != -1 && i < count {
			info.ColumnName = string(values[i])
		}
		if i := colIdx[ShowIndexKeyName]; i != -1 && i < count {
			info.IndexName = string(values[i])
		}
		if i := colIdx[ShowIndexFieldIndexType]; i != -1 && i < count {
			info.IndexType = string(values[i])
		}

		if info.ColumnName != "" {
			result = append(result, info)
		}
	}

	if err = rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating rows: %w", err)
	}

	return result, nil
}

// SelectRows selects rows from a specified table in Doris based on a given query with MaxQueryRows check
func (d *Doris) SelectRows(ctx context.Context, database, table, query string) ([]map[string]interface{}, error) {
	if err := sqlbase.ValidateIdentifier(database); err != nil {
		return nil, fmt.Errorf("select rows: %w", err)
	}
	if err := sqlbase.ValidateIdentifier(table); err != nil {
		return nil, fmt.Errorf("select rows: %w", err)
	}
	sql := fmt.Sprintf("SELECT * FROM %s.%s", sqlbase.QuoteBacktick(database), sqlbase.QuoteBacktick(table))
	if query != "" {
		sql += " " + query
	}

	// 检查查询结果行数
	err := d.CheckMaxQueryRows(ctx, database, sql)
	if err != nil {
		return nil, err
	}

	return d.ExecQuery(ctx, database, sql)
}

// ExecQuery executes a given SQL query in Doris and returns the results.
//
// On every exit (success or any error) it emits a QueryEvent to OnQuery if
// one is registered. The hook receives the user-supplied ctx so observers can
// pull CallContext (or anything else) attached upstream.
func (d *Doris) ExecQuery(ctx context.Context, database string, sql string) (results []map[string]interface{}, err error) {
	return d.ExecQueryWithRowBudget(ctx, database, sql, nil)
}

// ExecQueryWithRowBudget reserves space for each result row before copying it
// from the driver. The caller owns successful reservations for the result's
// lifetime, including on early return. A reservation error stops the cursor.
func (d *Doris) ExecQueryWithRowBudget(ctx context.Context, database, sql string, reserve func(int64) error) (results []map[string]interface{}, err error) {
	_, err = d.readRows(ctx, database, sql, math.MaxInt64, true, rowBudget{reserve: reserve}, func(row map[string]any) error {
		results = append(results, row)
		return nil
	})
	return results, err
}

// ExecContext executes a given SQL query in Doris and returns the results
func (d *Doris) ExecContext(ctx context.Context, database string, sql string) error {
	timeoutCtx, cancel := d.createTimeoutContext(ctx)
	defer cancel()

	db, err := d.NewWriteConn(timeoutCtx, database)
	if err != nil {
		return err
	}

	_, err = db.ExecContext(timeoutCtx, sql)
	return err
}

// ExecBatchSQL 执行多条 SQL 语句
func (d *Doris) ExecBatchSQL(ctx context.Context, database string, sqlBatch string) error {
	// 分割 SQL 语句
	sqlStatements := SplitSQLStatements(sqlBatch)

	// 逐条执行 SQL 语句
	for _, ql := range sqlStatements {
		// 跳过空语句
		ql = strings.TrimSpace(ql)
		if ql == "" {
			continue
		}

		// 检查是否是 CREATE DATABASE 语句
		isCreateDB := strings.HasPrefix(strings.ToUpper(ql), "CREATE DATABASE")
		// strings.HasPrefix(strings.ToUpper(sql), "CREATE SCHEMA") // 暂时不支持CREATE SCHEMA

		// 对于 CREATE DATABASE 语句，使用空数据库名连接
		currentDB := database
		if isCreateDB {
			currentDB = ""
		}

		// 执行单条 SQL，ExecContext 内部已经包含超时处理
		err := d.ExecContext(ctx, currentDB, ql)
		if err != nil {
			return fmt.Errorf("exec sql failed, sql:%s, err:%w", sqlBatch, err)
		}
	}

	return nil
}

// SplitSQLStatements 将多条 SQL 语句分割成单独的语句
func SplitSQLStatements(sqlBatch string) []string {
	var statements []string
	var currentStatement strings.Builder

	// 状态标记
	var (
		inString           bool // 是否在字符串内
		inComment          bool // 是否在单行注释内
		inMultilineComment bool // 是否在多行注释内
		escaped            bool // 前一个字符是否为转义字符
	)

	for i := 0; i < len(sqlBatch); i++ {
		char := sqlBatch[i]
		currentStatement.WriteByte(char)

		// 处理转义字符
		if inString && char == '\\' {
			escaped = !escaped
			continue
		}

		// 处理字符串
		if char == '\'' && !inComment && !inMultilineComment {
			if !escaped {
				inString = !inString
			}
			escaped = false
			continue
		}

		// 处理单行注释
		if !inString && !inMultilineComment && !inComment && char == '-' && i+1 < len(sqlBatch) && sqlBatch[i+1] == '-' {
			inComment = true
			currentStatement.WriteByte(sqlBatch[i+1]) // 写入第二个'-'
			i++
			continue
		}

		// 处理多行注释开始
		if !inString && !inComment && char == '/' && i+1 < len(sqlBatch) && sqlBatch[i+1] == '*' {
			inMultilineComment = true
			currentStatement.WriteByte(sqlBatch[i+1]) // 写入'*'
			i++
			continue
		}

		// 处理多行注释结束
		if inMultilineComment && char == '*' && i+1 < len(sqlBatch) && sqlBatch[i+1] == '/' {
			inMultilineComment = false
			currentStatement.WriteByte(sqlBatch[i+1]) // 写入'/'
			i++
			continue
		}

		// 处理换行符，结束单行注释
		if inComment && (char == '\n' || char == '\r') {
			inComment = false
		}

		// 分割SQL语句
		if char == ';' && !inString && !inMultilineComment && !inComment {
			// 收集到分号后面的单行注释（如果有）
			for j := i + 1; j < len(sqlBatch); j++ {
				nextChar := sqlBatch[j]

				// 检查是否是注释开始
				if nextChar == '-' && j+1 < len(sqlBatch) && sqlBatch[j+1] == '-' {
					// 找到了注释，添加到当前语句
					currentStatement.WriteByte(nextChar)      // 添加'-'
					currentStatement.WriteByte(sqlBatch[j+1]) // 添加第二个'-'
					j++

					// 读取直到行尾
					for k := j + 1; k < len(sqlBatch); k++ {
						commentChar := sqlBatch[k]
						currentStatement.WriteByte(commentChar)
						j = k

						if commentChar == '\n' || commentChar == '\r' {
							break
						}
					}
					i = j
					break
				} else if !isWhitespace(nextChar) {
					// 非注释且非空白字符，停止收集
					break
				} else {
					// 是空白字符，添加到当前语句
					currentStatement.WriteByte(nextChar)
					i = j
				}
			}

			statements = append(statements, strings.TrimSpace(currentStatement.String()))
			currentStatement.Reset()
			continue
		}

		escaped = false
	}

	// 处理最后一条可能没有分号的语句
	lastStatement := strings.TrimSpace(currentStatement.String())
	if lastStatement != "" {
		statements = append(statements, lastStatement)
	}

	return statements
}

// 判断字符是否为空白字符
func isWhitespace(c byte) bool {
	return unicode.IsSpace(rune(c))
}
