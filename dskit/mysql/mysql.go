// @Author: Ciusyan 5/10/24

package mysql

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/ccfos/nightingale/v6/dskit/pool"
	"github.com/ccfos/nightingale/v6/dskit/sqlbase"
	"github.com/ccfos/nightingale/v6/dskit/types"

	_ "github.com/go-sql-driver/mysql" // MySQL driver
	"github.com/mitchellh/mapstructure"
	"gorm.io/driver/mysql"
	"gorm.io/gorm"
)

type MySQL struct {
	Shards []Shard `json:"mysql.shards" mapstructure:"mysql.shards"`
}

type Shard struct {
	Addr            string `json:"mysql.addr" mapstructure:"mysql.addr"`
	DB              string `json:"mysql.db" mapstructure:"mysql.db"`
	User            string `json:"mysql.user" mapstructure:"mysql.user"`
	Password        string `json:"mysql.password" mapstructure:"mysql.password"`
	Timeout         int    `json:"mysql.timeout" mapstructure:"mysql.timeout"`
	MaxIdleConns    int    `json:"mysql.max_idle_conns" mapstructure:"mysql.max_idle_conns"`
	MaxOpenConns    int    `json:"mysql.max_open_conns" mapstructure:"mysql.max_open_conns"`
	ConnMaxLifetime int    `json:"mysql.conn_max_lifetime" mapstructure:"mysql.conn_max_lifetime"`
	MaxQueryRows    int    `json:"mysql.max_query_rows" mapstructure:"mysql.max_query_rows"`
	DsnExtraParams  string `json:"mysql.dsn_extra_params" mapstructure:"mysql.dsn_extra_params"`
}

func NewMySQLWithSettings(ctx context.Context, settings interface{}) (*MySQL, error) {
	newest := new(MySQL)
	settingsMap := map[string]interface{}{}

	switch s := settings.(type) {
	case string:
		if err := json.Unmarshal([]byte(s), &settingsMap); err != nil {
			return nil, err
		}
	case map[string]interface{}:
		settingsMap = s
	default:
		return nil, errors.New("unsupported settings type")
	}

	if err := mapstructure.Decode(settingsMap, newest); err != nil {
		return nil, err
	}

	return newest, nil
}

// NewConn establishes a new connection to MySQL
func (m *MySQL) NewConn(ctx context.Context, database string) (*gorm.DB, error) {
	if database != "" {
		if err := sqlbase.ValidateIdentifier(database); err != nil {
			return nil, fmt.Errorf("mysql connect: %w", err)
		}
	}
	if len(m.Shards) == 0 {
		return nil, errors.New("empty mysql shards")
	}

	shard := m.Shards[0]

	if shard.Timeout == 0 {
		shard.Timeout = 300
	}

	if shard.MaxIdleConns == 0 {
		shard.MaxIdleConns = 10
	}

	if shard.MaxOpenConns == 0 {
		shard.MaxOpenConns = 100
	}

	if shard.ConnMaxLifetime == 0 {
		shard.ConnMaxLifetime = 300
	}

	if shard.MaxQueryRows == 0 {
		shard.MaxQueryRows = 100
	}

	if len(shard.Addr) == 0 {
		return nil, errors.New("empty addr")
	}

	extraParams, err := NormalizeDSNExtraParams(shard.DsnExtraParams)
	if err != nil {
		return nil, fmt.Errorf("mysql connect: invalid mysql.dsn_extra_params: %w", err)
	}

	var keys []string
	keys = append(keys, shard.Addr)

	keys = append(keys, shard.Password, shard.User)
	if len(database) > 0 {
		keys = append(keys, database)
	}
	if extraParams != "" {
		keys = append(keys, extraParams)
	}
	cachedKey := strings.Join(keys, ":")
	// cache conn with database
	conn, ok := pool.PoolClient.Load(cachedKey)
	if ok {
		return conn.(*gorm.DB), nil
	}
	var db *gorm.DB
	defer func() {
		if db != nil && err == nil {
			pool.PoolClient.Store(cachedKey, db)
		}
	}()

	db, err = sqlbase.NewDB(
		ctx,
		mysql.Open(buildDSN(shard, database, extraParams)),
		shard.MaxIdleConns,
		shard.MaxOpenConns,
		time.Duration(shard.ConnMaxLifetime)*time.Second,
	)
	return db, err
}

// buildDSN escapes database, so that it only selects a database and is never read
// as another part of the DSN. The driver unescapes it.
func buildDSN(shard Shard, database, extraParams string) string {
	dsn := fmt.Sprintf("%s:%s@tcp(%s)/%s?charset=utf8&parseTime=True", shard.User, shard.Password, shard.Addr, url.PathEscape(database))
	if extraParams != "" {
		dsn += "&" + extraParams
	}
	return dsn
}

// CheckHealth probes connectivity with a throwaway connection: it bypasses the
// shared pool.PoolClient cache so a save-time check never leaves pools behind,
// and it honors ctx for both dialing and the probe query.
func (m *MySQL) CheckHealth(ctx context.Context) error {
	if len(m.Shards) == 0 {
		return errors.New("empty mysql shards")
	}
	shard := m.Shards[0]
	if len(shard.Addr) == 0 {
		return errors.New("empty addr")
	}
	extraParams, err := NormalizeDSNExtraParams(shard.DsnExtraParams)
	if err != nil {
		return fmt.Errorf("invalid mysql.dsn_extra_params: %w", err)
	}

	db, err := sql.Open("mysql", buildDSN(shard, "", extraParams))
	if err != nil {
		return err
	}
	defer db.Close()
	db.SetMaxOpenConns(1)

	if err := db.PingContext(ctx); err != nil {
		return fmt.Errorf("mysql connect failed: %w", err)
	}
	var one int
	if err := db.QueryRowContext(ctx, "SELECT 1").Scan(&one); err != nil {
		return fmt.Errorf("mysql query test failed: %w", err)
	}
	return nil
}

func (m *MySQL) ShowDatabases(ctx context.Context) ([]string, error) {
	db, err := m.NewConn(ctx, "")
	if err != nil {
		return nil, err
	}

	return sqlbase.ShowDatabases(ctx, db, "SHOW DATABASES")
}

func (m *MySQL) ShowTables(ctx context.Context, database string) ([]string, error) {
	db, err := m.NewConn(ctx, database)
	if err != nil {
		return nil, err
	}

	return sqlbase.ShowTables(ctx, db, "SHOW TABLES")
}

func (m *MySQL) DescTable(ctx context.Context, database, table string) ([]*types.ColumnProperty, error) {
	if err := sqlbase.ValidateIdentifier(table); err != nil {
		return nil, fmt.Errorf("describe table: %w", err)
	}
	// database is validated inside NewConn
	db, err := m.NewConn(ctx, database)
	if err != nil {
		return nil, err
	}

	query := "DESCRIBE " + sqlbase.QuoteBacktick(table)
	return sqlbase.DescTable(ctx, db, query)
}

// SelectRows selects rows from the given table. table is validated as a SQL
// identifier; query is a WHERE clause fragment that callers must validate.
func (m *MySQL) SelectRows(ctx context.Context, database, table, query string) ([]map[string]interface{}, error) {
	if err := sqlbase.ValidateIdentifier(table); err != nil {
		return nil, fmt.Errorf("select rows: %w", err)
	}
	db, err := m.NewConn(ctx, database)
	if err != nil {
		return nil, err
	}

	sql := "SELECT * FROM " + sqlbase.QuoteBacktick(table)
	if query != "" {
		sql += " WHERE " + query
	}
	return sqlbase.ExecQuery(ctx, db, sql)
}

func (m *MySQL) ExecQuery(ctx context.Context, database string, sql string) ([]map[string]interface{}, error) {
	db, err := m.NewConn(ctx, database)
	if err != nil {
		return nil, err
	}

	return sqlbase.ExecQuery(ctx, db, sql)
}
