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
