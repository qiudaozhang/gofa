package compiler

import (
	"os/exec"
	"strings"
	"testing"
)

func TestTypeAsRuntime(t *testing.T) {
	src := `import "database/sql"
import "context"

fn inspect(raw: any) -> string {
    if let ptr = typeAs<*sql.DB>(raw) {
        if ptr == nil {
            return "typed nil"
        }
    }
    return typeAs<string>(raw) ?? "other"
}

fn read(raw: any) -> int throws {
    let items = typeAs<List<any>>(raw) ?? throw error("expected array")
    let row = typeAs<Map<string, any>>(items[0]) ?? throw error("expected object")
    let id = row["id"] ?? throw error("missing id")
    return typeAs<int>(id) ?? throw error("expected int")
}

fn main() throws {
    let db: *sql.DB = nil
    println(inspect(db), inspect("ok"), inspect(3), inspect(context.Background().Value("absent")))
    let row: Map<string, any> = {"id": 7}
    let rows: List<any> = [row]
    println(try read(rows))
    let value: any = 1.5
    println(typeAs<int>(value) ?? 9, typeAs<f64>(value) ?? 0.0)
}`
	formatted, err := Format("main.gofa", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	bin := compileBinary(t, string(formatted))
	if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != "typed nil ok other other\n7\n9 1.5\n" {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestTypeAsDiagnostics(t *testing.T) {
	for expr, want := range map[string]string{
		"typeAs(raw)":       "expected typeAs<T>",
		"typeAs<int>()":     "expected typeAs<T>",
		"typeAs<int>(1)":    "requires an any value",
		"typeAs<int?>(raw)": "non-optional",
	} {
		src := "fn read(raw: any) { println(" + expr + ") } fn main() {}"
		if _, err := Compile("bad.gofa", strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", expr, want, err)
		}
	}
}

func TestJSONPathRuntime(t *testing.T) {
	bin := compileStandaloneBinary(t, `import std "json"
fn main() throws {
    let root = try json.parse("{\"data\":{\"items\":[{\"id\":8},null],\"0\":true},\"a.b\":42}")
    println(try json.size(try json.at(root, "")), try json.size(try json.at(root, "data.items")))
    println(try json.intValue(try json.at(root, "data.items.0.id")), json.typeName(try json.at(root, "data.items.1")))
    println(try json.boolValue(try json.at(root, "data.0")), try json.intValue(try json.field(root, "a.b")))
    for path in ["data.missing", "data.items.-1", "data.items.-0", "data.items.+0", "data.items.", "data.items.2", "data.items.x", "data.items.1.id", "data.items.9999999999999999999999999999"] {
        let result = try json.at(root, path) catch err {
            println(err);
            json.Value.Null
        }
        if json.typeName(result) != "null" { throw error("unexpected result") }
    }
    let count = try json.size(json.Value.Null) catch err { -1 }
    println(count)
}`)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || !strings.HasPrefix(string(out), "2 2\n8 null\ntrue 42\n") || strings.Count(string(out), "JSON path data.") != 9 || !strings.HasSuffix(string(out), "-1\n") {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestDynamicNumbersAndSQLRows(t *testing.T) {
	bin := compileStandaloneBinary(t, `import std "dynamic"
import std "row"
import "math"
import "context"

fn main() throws {
    println(dynamic.toInt64(" 9223372036854775807 ") ?? 0, dynamic.toInt64("-9223372036854775808") ?? 0)
    let bad: List<any> = ["9223372036854775808", "7.2", 1.5, f32(16777216), u64(18446744073709551615), 9007199254740992.0, math.NaN(), math.Inf(1)]
    for raw in bad {
        if let n = dynamic.toInt64(raw) { throw error("unexpected integer ${n}") }
    }
    println(dynamic.toInt(i16(-7)) ?? 0, dynamic.toInt64(u32(42)) ?? 0, dynamic.toInt64(f32(3)) ?? 0)
    println(dynamic.toFloat64("NaN") ?? -1.0, dynamic.toFloat64("Inf") ?? -1.0, dynamic.toFloat64(i64(9007199254740993)) ?? -1.0)
    if dynamic.toBool("1") != nil || dynamic.toBool(2) != nil || dynamic.toInt64("3.5") != nil {
        throw error("unexpected coercion")
    }
    let missing = context.Background().Value("none")
    let record: Map<string, any> = {"amount": bytes("9007199254740993.10"), "note": missing, "active": i64(1), "qty": bytes("12"), "bad": "12x"}
    println(try row.stringValue(record, "amount"), try row.boolValue(record, "active"), try row.intValue(record, "qty"))
    let note = try row.column(record, "note")
    println(note == nil)
    for key in ["note", "unknown", "bad"] {
        let n = try row.int64Value(record, key) catch err {
            println(err);
            0
        }
        if n != 0 { throw error("unexpected SQL value") }
    }
}`)
	out, err := exec.Command(bin).CombinedOutput()
	want := "9223372036854775807 -9223372036854775808\n-7 42 3\n-1 -1 -1\n9007199254740993.10 true 12\ntrue\nSQL column 'note' is NULL\nmissing SQL column 'unknown'\nexpected integer in SQL column 'bad'\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestJSONStructMapping(t *testing.T) {
	src := `import std "json"
struct Line {
    pub id: i64 @json("product_id")
    pub secret: string @json("-")
}
struct Order {
    pub items: List<Line> @json("items")
}
fn main() throws {
    var order = Order { items: [] }
    try json.unmarshal("{\"items\":[{\"product_id\":9007199254740993,\"secret\":\"hidden\"}]}", mut order)
    println(order.items[0].id, order.items[0].secret == "")
    println(try json.marshal(order))
    try json.unmarshal("{\"items\":1}", mut order) catch err { println("invalid") }
}`
	formatted, err := Format("order.gofa", []byte(src))
	if err != nil {
		t.Fatal(err)
	}
	bin := compileStandaloneBinary(t, string(formatted))
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "9007199254740993 true\n{\"items\":[{\"product_id\":9007199254740993}]}\ninvalid\n" {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestJSONFieldDiagnostics(t *testing.T) {
	for fields, want := range map[string]string{
		`id: int @json("id")`:                              "requires a pub field",
		`pub id: int @json("")`:                            "non-empty",
		`pub id: int @json("a,b")`:                         "invalid JSON field name",
		`pub id: int @json("x") pub count: int @json("x")`: "duplicate JSON field",
		`pub id: int? @json("id")`:                         "optional field",
	} {
		if _, err := Compile("bad.gofa", strings.NewReader("struct Example { "+fields+" } fn main() {}")); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", fields, want, err)
		}
	}
}
