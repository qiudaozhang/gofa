package compiler

import (
	"path/filepath"
	"strings"
	"testing"
)

// Inject a database/sql driver into the generated program so CI can exercise
// failures without a live server or a timing-sensitive network race.
func TestSQLRecovery(t *testing.T) {
	p, err := CompileStandalone(filepath.Join(t.TempDir(), "main.gofa"), strings.NewReader(`import std "sql"
import "context"
import "database/sql" as dbsql
import "fmt"

fn outcome(db: *dbsql.DB) -> string throws {
    let tx = sql.begin(context.Background() ?? throw error("missing context"), db)
    defer discard tx.Rollback()
    return match sql.commit(tx) {
        sql.CommitOutcome.Committed => "ok",
        sql.CommitOutcome.Unknown(cause) => fmt.Sprint(cause),
    }
}

fn stop(cancel: context.CancelFunc, value: any) -> any {
    cancel()
    return value
}

fn main() throws {
    let db = dbsql.Open("probe", "") ?? throw error("missing db")
    defer discard db.Close()
    db.SetMaxOpenConns(1)
    println(outcome(db), outcome(db))
    let ctx = context.Background() ?? throw error("missing context")
    let rows = db.QueryContext(ctx, "probe") ?? throw error("missing rows")
    let (childCtx, stopFn) = context.WithCancel(ctx)
    let child = childCtx ?? throw error("missing context")
    let cancel = stopFn ?? throw error("missing cancel function")
    defer cancel()
    let empty: List<Map<string, any>> = []
    let result = sql.scanContextWith(child, rows, value => stop(cancel, value)) catch err {
        println(err)
        empty
    }
    let next = sql.query(ctx, db, "probe", [])
    println(result.len(), next.len())
}`))
	if err != nil {
		t.Fatal(err)
	}
	out := runGenerated(t, p, map[string]string{"driver_test.go": `package main

import (
	"context"
	"database/sql"
	"database/sql/driver"
	"errors"
	"io"
	"testing"
)

type probe struct{ driver.Conn }
type cursor struct{ remaining int }

var commits, closed int

func (probe) Open(string) (driver.Conn, error) { return probe{}, nil }
func (probe) Close() error                     { return nil }
func (probe) Begin() (driver.Tx, error)        { return probe{}, nil }
func (probe) Rollback() error                  { return nil }
func (probe) Commit() error {
	commits++
	if commits == 1 {
		return errors.New("lost acknowledgement")
	}
	return nil
}
func (probe) QueryContext(context.Context, string, []driver.NamedValue) (driver.Rows, error) {
	return &cursor{2}, nil
}
func (*cursor) Columns() []string { return []string{"id"} }
func (*cursor) Close() error      { closed++; return nil }
func (c *cursor) Next(dest []driver.Value) error {
	if c.remaining == 0 {
		return io.EOF
	}
	dest[0] = int64(c.remaining)
	c.remaining--
	return nil
}
func TestProgram(t *testing.T) {
	sql.Register("probe", probe{})
	main()
	if commits != 2 || closed != 2 {
		t.Fatal(commits, closed)
	}
}
`})
	if !strings.Contains(out, "lost acknowledgement ok\ncontext canceled\n0 2") {
		t.Fatal(out)
	}
}
