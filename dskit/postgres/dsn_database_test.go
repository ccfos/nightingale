package postgres

import (
	"context"
	"encoding/binary"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"
)

// startupListener reads the startup message of every connection, which holds the
// user and database the client asks for, and then closes the connection.
func startupListener(t *testing.T) (string, <-chan string) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	require.NoError(t, err)
	t.Cleanup(func() { ln.Close() })
	messages := make(chan string, 16)
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
			var size uint32
			if binary.Read(conn, binary.BigEndian, &size) == nil && size > 4 && size < 1<<16 {
				body := make([]byte, size-4)
				// pgx also sends cancel requests here; only protocol 3.0 startups count.
				if _, err := io.ReadFull(conn, body); err == nil && strings.HasPrefix(string(body), "\x00\x03\x00\x00") {
					messages <- string(body)
				}
			}
			conn.Close()
		}
	}()
	return ln.Addr().String(), messages
}

func TestNewConn_DatabaseNameCannotChangeServer(t *testing.T) {
	other, otherMessages := startupListener(t)
	host, port, err := net.SplitHostPort(other)
	require.NoError(t, err)

	for _, database := range []string{
		"appdb",
		"my-app_db.v2",
		"\u8ba2\u5355",
		"100%25",
		"appdb?host=" + host + "&port=" + port + "&sslmode=disable#",
		"a/b#c@d:e&f=g+h",
	} {
		t.Run(database, func(t *testing.T) {
			configured, configuredMessages := startupListener(t)
			p := &PostgreSQL{Shard: Shard{Addr: configured, User: "reader", Password: "secret"}}

			_, err := p.NewConn(context.Background(), database)

			require.Error(t, err)
			require.Empty(t, otherMessages)
			select {
			case message := <-configuredMessages:
				require.True(t, strings.Contains(message, "\x00database\x00"+database+"\x00"), "%q", message)
			default:
				t.Fatal("no connection to the configured server")
			}
		})
	}
}
