package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBeta5Interop(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/beta\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib/lib.gofa"), `package lib
import "net/http"
pub struct App {}
impl App {
    pub fn serve(w: http.ResponseWriter?, r: *http.Request?) -> () {
        if let writer = w { writer.WriteHeader(204) }
    }
}`)
	put(t, filepath.Join(root, "main.gofa"), `import "net/http"
import "net/http/httptest"
import "strings" as text
import "strconv"
import gofa "lib"
fn number(s: string) -> int throws {
    let (n, err) = raw strconv.Atoi(s)
    if err != nil { throw err }
    return n
}
fn main() throws {
    let app = lib.App {}
    http.HandleFunc("/", app.serve)
    let w = httptest.NewRecorder()
    let mux = http.DefaultServeMux
    if mux == nil {
        throw error("missing mux")
    }
    mux.ServeHTTP(w, httptest.NewRequest("GET", "/", nil))
    let (count, writeErr) = raw httptest.NewRecorder().Write(bytes("ok"))
    if writeErr != nil { throw writeErr }
    println(count)
    println(w.Code, text.Split("a,b", ",").len(), number("42"))
    number("bad") catch err { println("caught") }
}`)
	runGenerated(t, runProject(t, root, false), map[string]string{"main_test.go": `package main
func Example(){
 main()
 // Output:
 // 2
 // 204 2 42
 // caught
}
`})
}

func TestBeta5StrictJSON(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/beta\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `struct Item { pub id: int @json("id") pub note: string? @json("note") }
struct Order { pub items: List<Item> @json("items") }
fn main() {}
`)
	put(t, filepath.Join(root, "main_test.gofa"), `import std "json"
test "strict" {
    var order = Order {items: []}
    json.unmarshalStrict("{\"items\":[{\"id\":7,\"note\":\"ok\"}]}", mut order)
    expectThrow json.unmarshalStrict("{}", mut order) catch err {
        assert "${err}" == "$.items: missing required field"
    }
    expectThrow json.unmarshalStrict("{\"items\":[{}]}", mut order)
    expectThrow json.unmarshalStrict("{\"items\":[{\"id\":null}]}", mut order)
    expectThrow json.unmarshalStrict("{\"items\":[],\"extra\":1}", mut order)
    expectThrow json.unmarshalStrict("{\"items\":[],\"items\":[]}", mut order)
    expectThrow json.unmarshalStrict("{\"items\":[{\"id\":1},{\"id\":false}]}", mut order)
    assert json.marshal(order) == "{\"items\":[{\"id\":7,\"note\":\"ok\"}]}"
    json.unmarshalStrict("{\"items\":[{\"id\":1},{\"id\":2,\"note\":null}]}", mut order)
    assert order.items[0].note == nil
    assert order.items[1].note == nil
    var entries: Map<string, Item> = {}
    json.unmarshalStrict("{\"a\":{\"id\":3}}", mut entries)
    expectThrow json.unmarshalStrict("{\"a\":{}}", mut entries)
    expectThrow json.unmarshalStrict("{\"a\":{\"id\":1},\"a\":{\"id\":2}}", mut entries)
    assert json.marshal(entries) == "{\"a\":{\"id\":3,\"note\":null}}"
}`)
	runGenerated(t, runProject(t, root, true), nil)
}

func TestBeta5ExpectThrowChecksSuccess(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/beta\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), "fn main() {}\nfn ok() -> int throws => 1\n")
	put(t, filepath.Join(root, "main_test.gofa"), `test "unexpected success" { expectThrow ok() }
test "assert unexpected success" { assert throws ok() }`)
	p := runProject(t, root, true)
	dir := t.TempDir()
	if err := p.Write(dir); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", ".")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err == nil || strings.Count(string(out), "expected call to throw") != 2 {
		t.Fatalf("%v %s", err, out)
	}
}
