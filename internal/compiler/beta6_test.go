package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBeta6Language(t *testing.T) {
	src := `import std "errors"
import "net/http/httptest"
import "context"

fn checked(x: int?) -> int throws => x!
fn widen(x: int) -> i64 => x
fn main() throws {
    let n = 5
    let x: i64 = n
    let base: i64 = 1000
    let title = "订单"
    let payload = """
        {
          "title": "${title}",
          "total": ${base + n * 60}
        }
        """
    println(payload)
    println("""no "escaping" here""")
    println(x, n < base, n == x, widen(n), n + base)
    let w = httptest.NewRecorder()
    println(w.Body!.String() == "")
    let ctx = context.Background()
    let old = ctx ?? throw error("missing context")
    println(old.Err() == nil)
    println(checked(0))
    checked(nil) catch err { println("missing") }
    let root = error("root")
    let coded = errors.wrapCode(42, "busy", root)
    let outer = wrap(coded, "request")
    if let business = errors.asBusiness(outer) { println(business.code, business.message) }
    println(errors.hasCode(outer, 42), errors.hasCode(outer, 7), errors.is(outer, root), errors.code(root) == nil)
}`
	formatted, err := Format("program.gofa", []byte(strings.ReplaceAll(src, "\n", "\r\n")))
	if err != nil {
		t.Fatal(err)
	}
	again, err := Format("program.gofa", formatted)
	if err != nil || string(formatted) != string(again) {
		t.Fatalf("unstable formatter: %v", err)
	}
	bin := compileStandaloneBinary(t, string(formatted))
	out, err := exec.Command(bin).CombinedOutput()
	want := "{\n  \"title\": \"订单\",\n  \"total\": 1300\n}\nno \"escaping\" here\n5 true true 5 1005\ntrue\ntrue\n0\nmissing\n42 busy\ntrue false true true\n"
	if err != nil || strings.ReplaceAll(string(out), "\r\n", "\n") != want {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestBeta6Diagnostics(t *testing.T) {
	for src, want := range map[string]string{
		`fn main() { let x: int? = nil println(x!) }`:                     "throw requires",
		`fn main() throws { let x = 5 println(x!) }`:                      "requires optional",
		`fn main() { let x: i64 = 5 let n: int = x println(n) }`:          "cannot use",
		`fn f(mut n: i64) {} fn main() { var n = 5 f(mut n) }`:            "cannot use",
		`fn main() { println("""broken) }`:                                "unterminated string",
		`struct Item { id: int @db("id") } fn main() {}`:                  "requires a pub field",
		`struct Item { pub id: int @db("id") @db("other") } fn main() {}`: "duplicate @db",
	} {
		if _, err := Compile("bad.gofa", strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %s got %v", src, want, err)
		}
	}
}

func TestBeta6SQL(t *testing.T) {
	src := `import "database/sql" as dbsql
import "context"
import std "sql"
struct Item {
    pub id: i64 @json("id") @db("user_id")
    pub note: string?
    pub ignored: int @db("-")
}
fn main() throws {
    let db = dbsql.Open("probe", "")
    defer discard db.Close()
    let ctx = context.Background()
    var items = sql.queryAs<Item>(ctx, db, "good", [])
    println(items.len(), items[0].id, items[0].note == nil, items[1].note ?? "missing")
    for query in ["duplicate", "missing", "unknown", "null", "invalid", "cursor"] {
        sql.scanInto<Item>(db.Query(query), mut items) catch err { println(query, items.len(), items[0].id) }
    }
}`
	p, err := CompileStandalone(filepath.Join(t.TempDir(), "main.gofa"), strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	out := runGenerated(t, p, map[string]string{"sql_test.go": `package main
import ("context"; "database/sql"; "database/sql/driver"; "errors"; "io"; "testing")
type probe struct{driver.Conn}
type cursor struct{kind string; n int}
func(probe) Open(string)(driver.Conn,error){return probe{},nil}
func(probe) Close()error{return nil}
func(probe) QueryContext(_ context.Context,q string,_ []driver.NamedValue)(driver.Rows,error){return &cursor{kind:q},nil}
func(c *cursor) Columns()[]string{
 switch c.kind{
 case "duplicate":return []string{"note","NOTE"}
 case "missing":return []string{"user_id"}
 case "unknown":return []string{"extra","user_id"}
 }
 return []string{"note","user_id"}
}
func(c *cursor) Close()error{return nil}
func(c *cursor) Next(v []driver.Value)error{
 if c.n==2{return io.EOF}
 c.n++
 v[0],v[1]=nil,int64(7)
 if c.kind!="good"{v[1]=int64(99)}
 if c.n==2 {
   v[0]=[]byte("hello")
   switch c.kind {
   case "null":v[1]=nil
   case "invalid":v[1]="wrong"
   case "cursor":return errors.New("cursor error")
   }
 }
 return nil
}
func TestRows(t *testing.T){sql.Register("probe",probe{});main()}
`})
	if !strings.Contains(out, "2 7 true hello") {
		t.Fatal(out)
	}
	for _, q := range []string{"duplicate", "missing", "unknown", "null", "invalid", "cursor"} {
		if !strings.Contains(out, q+" 2 7") {
			t.Fatal(out)
		}
	}
}
