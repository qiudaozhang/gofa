package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPointerTypeSyntaxAndCrossPackageGoIdentity(t *testing.T) {
	bin := compileBinary(t, `import "database/sql"
fn isNil(db: *sql.DB?) -> bool => db == nil
fn main() {
    let missing: *sql.DB? = nil
    println(isNil(missing), isNil(nil))
}
`)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "true true\n" {
		t.Fatalf("%v %s", err, out)
	}

	root := t.TempDir()
	helper := filepath.Join(root, "helper")
	put(t, filepath.Join(helper, "go.mod"), "module example.org/helper\n\ngo 1.23\n")
	put(t, filepath.Join(helper, "helper.go"), `package helper

import "database/sql"

func Open() *sql.DB { return nil }
func Check(db *sql.DB) int {
    if db == nil { return 7 }
    return 1
}
`)
	put(t, filepath.Join(root, "go.mod"), `module example.org/identity

go 1.23

require example.org/helper v0.0.0

replace example.org/helper => ./helper
`)
	put(t, filepath.Join(root, "main.gofa"), `import "example.org/helper"

fn main() throws {
    let db = helper.Open()
    println(helper.Check(db))
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 7
}
`})
}

func TestInferredGoTypeAutoImport(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/autoimport\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `import "net/http"

fn ctxOf(r: http.Request) => r.Context()

fn handle(w: http.ResponseWriter?, r: *http.Request?) {
    if let req = r { println(ctxOf(req) != nil) }
}

fn main() {
    let mux = http.NewServeMux()
    if let router = mux { router.HandleFunc("/", handle) }
    println(mux != nil)
}
`)
	p := runProject(t, root, false)
	if !strings.Contains(string(p.Files["gofa.go"]), `import context "context"`) {
		t.Fatalf("generated Go missing inferred context import:\n%s", p.Files["gofa.go"])
	}
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // true
}
`})
}

func TestSingleErrorGoResultInValueAndThrowContexts(t *testing.T) {
	root := t.TempDir()
	helper := filepath.Join(root, "helper")
	put(t, filepath.Join(helper, "go.mod"), "module example.org/errhelper\n\ngo 1.23\n")
	put(t, filepath.Join(helper, "helper.go"), `package errhelper

import "errors"

func Err(msg string) error { return errors.New(msg) }
func Quiet() error { return nil }
`)
	put(t, filepath.Join(root, "go.mod"), `module example.org/errvalues

go 1.23

require example.org/errhelper v0.0.0

replace example.org/errhelper => ./helper
`)
	put(t, filepath.Join(root, "main.gofa"), `import "example.org/errhelper"

fn fail() throws {
    throw (errhelper.Err("boom") ?? error("missing"))
}

fn main() throws {
    let e = errhelper.Err("from helper") ?? throw error("missing Go value")
    println(e.Error())
    errhelper.Quiet()
    fail() catch err {
        println("caught=${err.Error()}")
    }
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // from helper
 // caught=boom
}
`})
	// A direct statement still uses the throws rule and must be handled.
	if _, err := Compile("bad.gofa", strings.NewReader("import \"fmt\"\nfn main() { fmt.Errorf(\"x\") }\n")); err == nil || !strings.Contains(err.Error(), "gofa.unhandled-error") {
		t.Fatalf("expected unhandled error diagnostic, got %v", err)
	}
}

func TestUnusedGoImportReportsGofaLocation(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/unusedimport\n\ngo 1.23\n")
	file := filepath.Join(root, "main.gofa")
	src := "import \"fmt\"\nfn main() {}\n"
	put(t, file, src)
	_, err := Compile(file, strings.NewReader(src))
	if err == nil {
		t.Fatal("expected unused import diagnostic")
	}
	problems := Diagnostics(err)
	if len(problems) != 1 || !strings.HasSuffix(problems[0].File, "main.gofa") || problems[0].Line != 1 || problems[0].Code != "" {
		t.Fatalf("unused import diagnostic = %+v (%v)", problems, err)
	}
	if !strings.Contains(problems[0].Message, `"fmt" imported and not used`) {
		t.Fatalf("message = %q", problems[0].Message)
	}
}

func TestTestMethodFailureMapsToGofaSource(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/testline\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), "fn main() { println(\"ok\") }\n")
	put(t, filepath.Join(root, "main_test.gofa"), "test \"boom\" {\n    throw error(\"oops\")\n}\n")
	p := runProject(t, root, true)
	dir := t.TempDir()
	if err := p.WriteMapped(dir); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-count=1", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected failing test: %s", out)
	}
	text := string(out)
	if !strings.Contains(text, "main_test.gofa:1") || strings.Contains(text, "gofa_test.go:") {
		t.Fatalf("test failure does not map to Gofa source:\n%s", text)
	}
}

func TestMethodValueAndPointerReceiverParameterRuntime(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/methodvalue\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `import "net/http"

struct App {
    prefix: string
    fn hello(w: http.ResponseWriter?, r: *http.Request?) {
        if let writer = w { http.Error(writer, self.prefix, 404) }
    }
}

fn newMux() -> *http.ServeMux throws {
    let app = App { prefix: "missing" }
    let mux = http.NewServeMux() ?? throw error("missing mux")
    mux.HandleFunc("/hello", app.hello)
    return mux
}

fn register(mux: *http.ServeMux?) {
    println(mux != nil)
}

fn main() throws {
    let app = App { prefix: "missing" }
    http.HandleFunc("/direct", app.hello)
    let mux = newMux()
    register(mux)
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"handler_test.go": `package main

import (
 "net/http"
 "net/http/httptest"
 "testing"
)

func TestMethodValueHandler(t *testing.T) {
 main()
 mux, err := newMux()
 if err != nil {t.Fatal(err)}
 for _, tc := range []struct{ handler http.Handler; path string }{
  {mux, "/hello"},
  {http.DefaultServeMux, "/direct"},
 } {
  rec := httptest.NewRecorder()
  req := httptest.NewRequest("GET", tc.path, nil)
  tc.handler.ServeHTTP(rec, req)
  if rec.Code != 404 || rec.Body.String() != "missing\n" {
   t.Fatalf("%s: %d %q", tc.path, rec.Code, rec.Body.String())
  }
 }
}
`})
}

func TestStdTextCommonFunctions(t *testing.T) {
	bin := compileStandaloneBinary(t, `import std "text"

fn main() {
    let words: List<string> = ["Gofa", "Go"]
    println(text.toLower("AbC"), text.toUpper("AbC"))
    println(text.join(words, "-"))
    println(text.index("abcabc", "bc"), text.index("abc", "z"))
    println(text.trimPrefix("prefix-value", "prefix-"), text.trimSuffix("value.txt", ".txt"))
    println(text.runeCount("你好a"))
}
`)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "abc ABC\nGofa-Go\n1 -1\nvalue value\n3\n" {
		t.Fatalf("%v %q", err, out)
	}
}

func TestGoPointerCoalesce(t *testing.T) {
	runSnippet(t, `import "net/http"
fn requireMux(mux: *http.ServeMux?) -> *http.ServeMux throws {
    return mux ?? throw error("missing")
}
fn main() throws {
    let mux = http.NewServeMux() ?? throw error("unexpected")
    println(requireMux(mux) == mux)
    let fallback = requireMux(nil) catch err {
        println(err)
        mux
    }
    println(fallback == mux)
    let nullable: *http.ServeMux? = mux
    let selected = (if true { nullable } else { nullable }) ?? throw error("unexpected")
    println(selected == mux)
}`, "true\nmissing\ntrue\ntrue\n")
}
