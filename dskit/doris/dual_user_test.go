package doris

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"io"
	"math"
	"sync"
	"testing"

	"github.com/ccfos/nightingale/v6/dskit/pool"
	"github.com/ccfos/nightingale/v6/dskit/types"
	"github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
)

func cleanupPoolKey(t *testing.T, key string) {
	t.Helper()
	previous, existed := pool.PoolClient.Load(key)
	t.Cleanup(func() {
		pool.PoolClient.Delete(key)
		if existed {
			pool.PoolClient.Store(key, previous)
		}
	})
}

func TestDualUser_ConnRoutingAndPoolLimits(t *testing.T) {
	t.Run("routes system ctx to UserWrite even when EnableWrite is false", func(t *testing.T) {
		d := &Doris{
			Addr:          "127.0.0.1:1",
			User:          "query_" + t.Name(),
			Password:      "qpass",
			EnableWrite:   false,
			UserWrite:     "sys_" + t.Name(),
			PasswordWrite: "spass",
		}
		qKey := d.Addr + ":" + d.User + ":" + d.Password + ":metrics"
		sKey := d.Addr + ":" + d.UserWrite + ":" + d.PasswordWrite + ":metrics"
		cleanupPoolKey(t, qKey)
		cleanupPoolKey(t, sKey)

		humanCtx := types.WithCallContext(context.Background(), types.CallContext{Operator: "alice"})
		sysCtx := types.WithCallContext(context.Background(), types.CallContext{Operator: "alert_rule", UseSystemUser: true})

		qDB, err := d.connForCtx(humanCtx, "metrics")
		require.NoError(t, err)
		t.Cleanup(func() { _ = qDB.Close() })

		sDB, err := d.connForCtx(sysCtx, "metrics")
		require.NoError(t, err)
		t.Cleanup(func() { _ = sDB.Close() })

		wDB, err := d.NewWriteConn(context.Background(), "metrics")
		require.NoError(t, err)

		require.NotSame(t, qDB, sDB)
		require.Same(t, sDB, wDB)
		require.Equal(t, 100, qDB.Stats().MaxOpenConnections)
		require.Equal(t, 100, sDB.Stats().MaxOpenConnections)
	})

	t.Run("system pool uses configured MaxOpenConns directly", func(t *testing.T) {
		d := &Doris{
			Addr:         "127.0.0.1:1",
			User:         "query_" + t.Name(),
			UserWrite:    "sys_" + t.Name(),
			MaxOpenConns: 20,
			MaxIdleConns: 4,
		}
		sKey := d.Addr + ":" + d.UserWrite + "::logs"
		cleanupPoolKey(t, sKey)

		sysCtx := types.WithCallContext(context.Background(), types.CallContext{UseSystemUser: true})
		sDB, err := d.connForCtx(sysCtx, "logs")
		require.NoError(t, err)
		t.Cleanup(func() { _ = sDB.Close() })

		require.Equal(t, 20, sDB.Stats().MaxOpenConnections)
	})

	t.Run("system pool does not exceed small configured MaxOpenConns", func(t *testing.T) {
		d := &Doris{
			Addr:         "127.0.0.1:1",
			User:         "query_" + t.Name(),
			UserWrite:    "sys_" + t.Name(),
			MaxOpenConns: 10,
			MaxIdleConns: 4,
		}
		sKey := d.Addr + ":" + d.UserWrite + "::logs"
		cleanupPoolKey(t, sKey)

		sysCtx := types.WithCallContext(context.Background(), types.CallContext{UseSystemUser: true})
		sDB, err := d.connForCtx(sysCtx, "logs")
		require.NoError(t, err)
		t.Cleanup(func() { _ = sDB.Close() })

		require.Equal(t, 10, sDB.Stats().MaxOpenConnections)
	})

	t.Run("same credentials share full query pool capacity", func(t *testing.T) {
		d := &Doris{
			Addr:          "127.0.0.1:1",
			User:          "shared_" + t.Name(),
			Password:      "samepass",
			UserWrite:     "  shared_" + t.Name() + "  ",
			PasswordWrite: "samepass",
		}
		key := d.Addr + ":" + d.User + ":" + d.Password + ":metrics"
		cleanupPoolKey(t, key)

		sysCtx := types.WithCallContext(context.Background(), types.CallContext{UseSystemUser: true})
		sDB, err := d.connForCtx(sysCtx, "metrics")
		require.NoError(t, err)
		t.Cleanup(func() { _ = sDB.Close() })

		qDB, err := d.NewConn(context.Background(), "metrics")
		require.NoError(t, err)

		require.Same(t, qDB, sDB)
		require.Equal(t, 100, sDB.Stats().MaxOpenConnections)
	})

	t.Run("falls back to query user when UserWrite is blank", func(t *testing.T) {
		d := &Doris{
			Addr:        "127.0.0.1:1",
			User:        "query_" + t.Name(),
			Password:    "qpass",
			EnableWrite: true,
			UserWrite:   "   ",
		}
		qKey := d.Addr + ":" + d.User + ":" + d.Password + ":logs"
		cleanupPoolKey(t, qKey)

		qDB, err := d.NewConn(context.Background(), "logs")
		require.NoError(t, err)
		t.Cleanup(func() { _ = qDB.Close() })

		sysCtx := types.WithCallContext(context.Background(), types.CallContext{UseSystemUser: true})
		sDB, err := d.connForCtx(sysCtx, "logs")
		require.NoError(t, err)

		require.Same(t, qDB, sDB)
	})
}

func TestDSNForCtx_FormatsSpecialPasswordCharacters(t *testing.T) {
	d := &Doris{
		Addr:          "10.0.0.1:9030",
		User:          "q_user",
		Password:      "q@p:a/s?s#1%2&3",
		UserWrite:     "sys_user",
		PasswordWrite: "s@p:a/s?s#9%8&7",
	}

	qDSN := d.dsnForCtx(context.Background(), "app_logs")
	require.Contains(t, qDSN, "charset=utf8")
	qCfg, err := mysql.ParseDSN(qDSN)
	require.NoError(t, err)
	require.Equal(t, "q_user", qCfg.User)
	require.Equal(t, "q@p:a/s?s#1%2&3", qCfg.Passwd)
	require.Equal(t, "10.0.0.1:9030", qCfg.Addr)
	require.Equal(t, "app_logs", qCfg.DBName)

	sysCtx := types.WithCallContext(context.Background(), types.CallContext{UseSystemUser: true})
	sDSN := d.dsnForCtx(sysCtx, "app_logs")
	require.Contains(t, sDSN, "charset=utf8")
	sCfg, err := mysql.ParseDSN(sDSN)
	require.NoError(t, err)
	require.Equal(t, "sys_user", sCfg.User)
	require.Equal(t, "s@p:a/s?s#9%8&7", sCfg.Passwd)
	require.Equal(t, "10.0.0.1:9030", sCfg.Addr)
	require.Equal(t, "app_logs", sCfg.DBName)
}

type dsnCaptureDriver struct {
	mu       sync.Mutex
	dsns     []string
	failOnce bool
	attempts int
}

func (d *dsnCaptureDriver) Open(string) (driver.Conn, error) { return &dsnCaptureConn{drv: d}, nil }
func (d *dsnCaptureDriver) OpenConnector(dsn string) (driver.Connector, error) {
	d.mu.Lock()
	d.dsns = append(d.dsns, dsn)
	d.mu.Unlock()
	return &dsnCaptureConnector{drv: d}, nil
}

type dsnCaptureConnector struct{ drv *dsnCaptureDriver }

func (c *dsnCaptureConnector) Connect(context.Context) (driver.Conn, error) {
	return &dsnCaptureConn{drv: c.drv}, nil
}
func (c *dsnCaptureConnector) Driver() driver.Driver { return c.drv }

type dsnCaptureConn struct {
	driver.Conn
	drv *dsnCaptureDriver
}

func (*dsnCaptureConn) Close() error { return nil }
func (c *dsnCaptureConn) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	c.drv.mu.Lock()
	c.drv.attempts++
	attempt := c.drv.attempts
	failOnce := c.drv.failOnce
	c.drv.mu.Unlock()
	if failOnce && attempt == 1 {
		return nil, driver.ErrBadConn
	}
	return &dsnCaptureRows{}, nil
}

type dsnCaptureRows struct{ done bool }

func (*dsnCaptureRows) Columns() []string { return []string{"v"} }
func (*dsnCaptureRows) Close() error      { return nil }
func (r *dsnCaptureRows) Next(dest []driver.Value) error {
	if r.done {
		return io.EOF
	}
	r.done = true
	dest[0] = int64(1)
	return nil
}

func TestOpenFreshConnection_UsesContextCredentialsOnRetry(t *testing.T) {
	for _, tc := range []struct {
		name      string
		useSystem bool
		wantUser  string
		wantPass  string
	}{
		{name: "query user retry", useSystem: false, wantUser: "q_user", wantPass: "q@pass/1"},
		{name: "system user retry", useSystem: true, wantUser: "sys_user", wantPass: "s@pass/2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			drv := &dsnCaptureDriver{failOnce: true}
			db := sql.OpenDB(&dsnCaptureConnector{drv: drv})
			t.Cleanup(func() { _ = db.Close() })

			d := &Doris{
				Addr:          "retry-" + t.Name() + ":9030",
				User:          "q_user",
				Password:      "q@pass/1",
				UserWrite:     "sys_user",
				PasswordWrite: "s@pass/2",
				Timeout:       5000,
			}
			key := d.Addr + ":" + tc.wantUser + ":" + tc.wantPass + ":logs"
			cleanupPoolKey(t, key)
			pool.PoolClient.Store(key, db)

			ctx := context.Background()
			if tc.useSystem {
				ctx = types.WithCallContext(ctx, types.CallContext{UseSystemUser: true})
			}

			n, err := d.ExecQueryStream(ctx, "logs", "SELECT 1", math.MaxInt64, func(map[string]any) error { return nil })
			require.NoError(t, err)
			require.Equal(t, int64(1), n)
			require.Len(t, drv.dsns, 1)

			cfg, err := mysql.ParseDSN(drv.dsns[0])
			require.NoError(t, err)
			require.Equal(t, tc.wantUser, cfg.User)
			require.Equal(t, tc.wantPass, cfg.Passwd)
			require.Equal(t, "logs", cfg.DBName)
		})
	}
}

func TestMetadataQueries_RespectUseSystemUser(t *testing.T) {
	qScript := &metadataConnector{
		columns: []string{"Database"},
		rows:    [][]driver.Value{{"from_query"}},
	}
	sScript := &metadataConnector{
		columns: []string{"Database"},
		rows:    [][]driver.Value{{"from_system"}},
	}
	qDB := sql.OpenDB(qScript)
	sDB := sql.OpenDB(sScript)
	t.Cleanup(func() {
		_ = qDB.Close()
		_ = sDB.Close()
	})

	d := &Doris{
		Addr:          "meta-dual-" + t.Name(),
		User:          "reader",
		Password:      "qpass",
		EnableWrite:   false,
		UserWrite:     "sys",
		PasswordWrite: "spass",
		Timeout:       5000,
	}
	for _, dbName := range []string{"", "metrics"} {
		qKey := d.Addr + ":reader:qpass"
		sKey := d.Addr + ":sys:spass"
		if dbName != "" {
			qKey += ":" + dbName
			sKey += ":" + dbName
		}
		cleanupPoolKey(t, qKey)
		cleanupPoolKey(t, sKey)
		pool.PoolClient.Store(qKey, qDB)
		pool.PoolClient.Store(sKey, sDB)
	}

	sysCtx := types.WithCallContext(context.Background(), types.CallContext{UseSystemUser: true})

	dbs, err := d.ShowDatabases(sysCtx)
	require.NoError(t, err)
	require.Equal(t, []string{"from_system"}, dbs)

	_, err = d.ShowResources(sysCtx, "S3")
	require.NoError(t, err)

	_, err = d.ShowTables(sysCtx, "metrics")
	require.NoError(t, err)

	_, err = d.DescTable(sysCtx, "metrics", "events")
	require.NoError(t, err)

	_, err = d.ShowIndexes(sysCtx, "metrics", "events")
	require.NoError(t, err)

	require.Empty(t, qScript.queries)
	require.Len(t, sScript.queries, 5)
}

func TestDualUser_ConcurrentZeroDefaultsNoRace(t *testing.T) {
	d := &Doris{
		Addr:          "127.0.0.1:1",
		User:          "query_" + t.Name(),
		Password:      "qpass",
		UserWrite:     "sys_" + t.Name(),
		PasswordWrite: "spass",
	}
	qKey := d.Addr + ":" + d.User + ":" + d.Password + ":metrics"
	sKey := d.Addr + ":" + d.UserWrite + ":" + d.PasswordWrite + ":metrics"
	cleanupPoolKey(t, qKey)
	cleanupPoolKey(t, sKey)
	t.Cleanup(func() {
		if v, ok := pool.PoolClient.Load(qKey); ok {
			_ = v.(*sql.DB).Close()
		}
		if v, ok := pool.PoolClient.Load(sKey); ok {
			_ = v.(*sql.DB).Close()
		}
	})

	humanCtx := types.WithCallContext(context.Background(), types.CallContext{Operator: "alice"})
	sysCtx := types.WithCallContext(context.Background(), types.CallContext{Operator: "alert_rule", UseSystemUser: true})

	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		wg.Add(4)
		go func() {
			defer wg.Done()
			_, err := d.connForCtx(humanCtx, "metrics")
			require.NoError(t, err)
		}()
		go func() {
			defer wg.Done()
			_, err := d.connForCtx(sysCtx, "metrics")
			require.NoError(t, err)
		}()
		go func() {
			defer wg.Done()
			_, cancel := d.createTimeoutContext(humanCtx)
			cancel()
		}()
		go func() {
			defer wg.Done()
			err := d.CheckMaxQueryRows(humanCtx, "metrics", "SELECT 1 LIMIT 1")
			require.NoError(t, err)
		}()
	}
	wg.Wait()
}

func TestCheckQuery_UnifiedReadOnlyValidation(t *testing.T) {
	d, db := sqliteDoris(t, "")
	d.MaxQueryRows = 10
	d.UserWrite = "sys_user"
	d.PasswordWrite = "sys_pass"
	sqlDB, err := db.DB()
	require.NoError(t, err)
	sysPoolKey := d.Addr + ":sys_user:sys_pass"
	prevSys, hadSys := pool.PoolClient.Load(sysPoolKey)
	pool.PoolClient.Store(sysPoolKey, sqlDB)
	t.Cleanup(func() {
		pool.PoolClient.Delete(sysPoolKey)
		if hadSys {
			pool.PoolClient.Store(sysPoolKey, prevSys)
		}
	})
	require.NoError(t, db.Exec("CREATE TABLE host_metrics (load INTEGER, backup INTEGER, lock INTEGER, restore INTEGER, val REAL)").Error)
	require.NoError(t, db.Exec("CREATE TABLE logs (message TEXT, msg TEXT)").Error)

	strictAllowed := []string{
		"SELECT 1 AS value",
		"WITH cte AS (SELECT 1 AS value) SELECT value FROM cte",
		"(SELECT 1 AS value) UNION ALL (SELECT 2 AS value)",
		"SELECT /* regular comment */ 1 AS `use`, 2 AS `set`",
		"SELECT load FROM host_metrics",
		"SELECT TRUNCATE(val, 2) FROM host_metrics LIMIT 1",
		"SELECT * FROM logs WHERE message LIKE '% failed to update %'",
		"SELECT * FROM logs WHERE msg = 'cannot delete key'",
		"SELECT * FROM logs WHERE msg = 'data export failed'",
	}
	strictRejected := []string{
		"DELETE\tFROM users",
		"DROP\nTABLE users",
		"UPDATE users SET name = 'x'",
		"GRANT ALL ON *.* TO 'u'",
		"LOAD DATA INFILE '/tmp/x' INTO TABLE users",
		"EXPORT TABLE users TO 's3://bucket/path'",
		"SELECT * FROM users INTO OUTFILE '/tmp/out'",
		"SELECT 1 /*!50000 INTO OUTFILE '/tmp/out' */",
		"SELECT 1; DROP TABLE users",
		"SELECT 1 --'\n; DROP TABLE x --'",
		"TRUNCATE TABLE users",
	}

	strictCtxs := []struct {
		name string
		ctx  context.Context
	}{
		{name: "system_user_with_user_write", ctx: types.WithCallContext(context.Background(), types.CallContext{UseSystemUser: true})},
		{name: "readonly_enforced", ctx: types.WithCallContext(context.Background(), types.CallContext{EnforceReadOnly: true})},
	}

	for _, c := range strictCtxs {
		t.Run(c.name, func(t *testing.T) {
			for _, q := range strictAllowed {
				require.NoError(t, d.checkQuery(c.ctx, &QueryParam{Sql: q}), "expected allowed: %s", q)
			}
			for _, q := range strictRejected {
				require.Error(t, d.checkQuery(c.ctx, &QueryParam{Sql: q}), "expected rejected: %s", q)
			}
		})
	}

	t.Run("query_user_preserves_legacy_column_names", func(t *testing.T) {
		for _, q := range []string{
			"SELECT backup, lock, restore FROM host_metrics",
			"SELECT TRUNCATE(val, 2) FROM host_metrics LIMIT 1",
		} {
			require.NoError(t, d.checkQuery(context.Background(), &QueryParam{Sql: q}), "expected allowed for query user: %s", q)
		}
		for _, q := range []string{
			"DROP TABLE users",
			"INSERT INTO users VALUES (1)",
			"ALTER TABLE users ADD COLUMN c INT",
		} {
			require.Error(t, d.checkQuery(context.Background(), &QueryParam{Sql: q}), "expected rejected for query user: %s", q)
		}
	})

	t.Run("system_ctx_without_user_write_falls_back_to_legacy_compat", func(t *testing.T) {
		legacyDoris := *d
		legacyDoris.UserWrite = ""
		legacyDoris.PasswordWrite = ""
		sysCtx := types.WithCallContext(context.Background(), types.CallContext{UseSystemUser: true})
		require.NoError(t, legacyDoris.checkQuery(sysCtx, &QueryParam{Sql: "SELECT backup, lock, restore FROM host_metrics"}))
		require.Error(t, legacyDoris.checkQuery(sysCtx, &QueryParam{Sql: "DROP TABLE users"}))
	})
}
