package mysql

import (
	"context"
	"net"
	"sync/atomic"
	"testing"

	driver "github.com/go-sql-driver/mysql"
	"github.com/stretchr/testify/require"
)

// countingListener closes every connection right away and counts them.
func countingListener(t *testing.T) (string, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { ln.Close() })
	conns := new(atomic.Int32)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Add(1)
			conn.Close()
		}
	}()
	return ln.Addr().String(), conns
}

func TestBuildDSN_KeepsDatabaseNameLiteral(t *testing.T) {
	shard := Shard{Addr: "db.internal:3306", User: "reader", Password: "p@ss/w:rd"}
	extra, err := NormalizeDSNExtraParams("timeout=5s&loc=Asia%2FShanghai")
	require.NoError(t, err)

	for _, database := range []string{
		"",
		"appdb",
		"my-app_db.v2",
		"\u8ba2\u5355",
		"100%25",
		"@tcp(other.host:3306)/appdb?timeout=9s&charset=utf8mb4,",
		"appdb?timeout=9s",
		"a/b#c@d:e&f=g+h",
	} {
		t.Run(database, func(t *testing.T) {
			cfg, err := driver.ParseDSN(buildDSN(shard, database, extra))
			require.NoError(t, err)
			require.Equal(t, database, cfg.DBName)
			require.Equal(t, shard.Addr, cfg.Addr)
			require.Equal(t, shard.User, cfg.User)
			require.Equal(t, shard.Password, cfg.Passwd)
			require.True(t, cfg.ParseTime)
			require.Equal(t, "5s", cfg.Timeout.String())
			require.Equal(t, "Asia/Shanghai", cfg.Loc.String())
		})
	}
}

func TestNewConn_DatabaseNameCannotChangeServer(t *testing.T) {
	configured, configuredConns := countingListener(t)
	other, otherConns := countingListener(t)
	m := &MySQL{Shards: []Shard{{Addr: configured, User: "reader", Password: "secret"}}}

	_, err := m.NewConn(context.Background(), "@tcp("+other+")/appdb?charset=utf8mb4,")

	require.Error(t, err)
	require.Zero(t, otherConns.Load())
	require.NotZero(t, configuredConns.Load())
}
