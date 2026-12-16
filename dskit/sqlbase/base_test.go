package sqlbase

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"gorm.io/gorm"
	"gorm.io/gorm/clause"
	gormlogger "gorm.io/gorm/logger"
	"gorm.io/gorm/schema"
)

type failingDialector struct {
	err error
}

func (f failingDialector) Name() string                                          { return "failing" }
func (f failingDialector) Initialize(*gorm.DB) error                             { return f.err }
func (f failingDialector) Migrator(*gorm.DB) gorm.Migrator                       { return nil }
func (f failingDialector) DataTypeOf(*schema.Field) string                       { return "" }
func (f failingDialector) DefaultValueOf(*schema.Field) clause.Expression        { return nil }
func (f failingDialector) BindVarTo(clause.Writer, *gorm.Statement, interface{}) {}
func (f failingDialector) QuoteTo(clause.Writer, string)                         {}
func (f failingDialector) Explain(sql string, _ ...interface{}) string           { return sql }

func TestNewDB_UsesDiscardLoggerOnInitError(t *testing.T) {
	wantErr := errors.New("dial tcp 127.0.0.1:0: connect: connection refused")
	db, err := NewDB(context.Background(), failingDialector{err: wantErr}, 1, 1, time.Minute)
	if !errors.Is(err, wantErr) {
		t.Fatalf("expected error %v, got %v", wantErr, err)
	}
	if db == nil {
		t.Fatalf("expected non-nil gorm.DB on dialector init error")
	}
	if db.Logger != gormlogger.Discard {
		t.Fatalf("expected db.Logger to be gormlogger.Discard, got %T", db.Logger)
	}
}

func TestNewDB_NoStdoutOnInitError(t *testing.T) {
	if os.Getenv("TEST_SQLBASE_NEWDB_HELPER") == "1" {
		_, err := NewDB(context.Background(), failingDialector{err: errors.New("connection refused")}, 1, 1, time.Minute)
		if err == nil {
			os.Exit(2)
		}
		return
	}

	cmd := exec.Command(os.Args[0], "-test.run=^TestNewDB_NoStdoutOnInitError$")
	cmd.Env = append(os.Environ(), "TEST_SQLBASE_NEWDB_HELPER=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("helper failed: %v, output=%q", err, string(out))
	}
	if strings.Contains(string(out), "failed to initialize database") {
		t.Fatalf("unexpected gorm stdout error output: %q", string(out))
	}
}
