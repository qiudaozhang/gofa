package compiler

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func put(t *testing.T, path, src string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
}
func runProject(t *testing.T, root string, tests bool) *Project {
	t.Helper()
	p, err := NewProject(root, tests)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Load(p.Target); err != nil {
		t.Fatal(err)
	}
	return p
}
func runGenerated(t *testing.T, p *Project, extra map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if err := p.Write(dir); err != nil {
		t.Fatal(err)
	}
	for name, src := range extra {
		put(t, filepath.Join(dir, name), src)
	}
	args := []string{"test", "-v", "./..."}
	env := withEnv(os.Environ(), "GOWORK=off")
	if info, err := os.Stat(filepath.Join(dir, "vendor", "modules.txt")); err == nil && !info.IsDir() {
		args = []string{"test", "-mod=vendor", "-v", "./..."}
	}
	if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
		work := canonicalPath(filepath.Join(dir, "go.work"))
		env = withEnv(os.Environ(), "GOWORK="+work)
		if len(args) == 3 {
			args = []string{"test", "-mod=readonly", "-v", "./..."}
		}
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = canonicalPath(dir)
	cmd.Env = env
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return string(out)
}
func TestM3HTTP(t *testing.T) {
	root := "../../examples/api"
	doc := readFixture(t, "../../docs/Gofa-Design-v0.1.md")
	_, rest, _ := strings.Cut(doc, "### 一个 HTTP 处理函数")
	_, rest, _ = strings.Cut(rest, "```gofa\n")
	source, _, _ := strings.Cut(rest, "```")
	if source != readFixture(t, root+"/handler.gofa") {
		t.Fatal("handler must match section 11")
	}
	p := runProject(t, root, true)
	out := runGenerated(t, p, nil)
	if !strings.Contains(out, "GET_/tasks") || !strings.Contains(out, "优先级边界") {
		t.Fatal(out)
	}
	p = runProject(t, root, false)
	if bytes.Contains(p.Files["gofa.go"], []byte("httptest")) {
		t.Fatal("test leaked into build")
	}
	runGenerated(t, p, map[string]string{"handler_test.go": `package main
import ("net/http"; "net/http/httptest"; "testing"; "os")
func TestRoutes(t *testing.T){
 register()
 for _,tc:=range []struct{file string;status int}{
 {"",500},{"wrong",500},{"# empty",200},{"1|entry",200},
 }{
 if tc.file!=""{if err:=os.WriteFile("tasks.txt",[]byte(tc.file),0600);err!=nil{t.Fatal(err)}}
 w:=httptest.NewRecorder()
 http.DefaultServeMux.ServeHTTP(w,httptest.NewRequest("GET","/tasks",nil))
 if w.Code!=tc.status{t.Fatalf("%s: %d",tc.file,w.Code)}
 }
}
`})
}
func TestM3GoCallerAndPartialRead(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/bridge\n\ngo 1.23\n")
	put(t, filepath.Join(root, "reader.gofa"), `package bridge
import "io"
import "errors"
pub fn readChunk(reader: io.Reader) -> string throws {
    let buf: List<byte> = [0, 0, 0, 0]
    let (n, err) = raw reader.Read(buf)
    let text = string(buf[0..<n])
    if let cause = err {
        if !errors.Is(cause, io.EOF) { throw cause }
    }
    return text
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"consumer_test.go": `package bridge_test
import ("example.org/bridge"; "io"; "testing")
type partial struct{err error}
func (p partial) Read(b []byte)(int,error){return copy(b,"end"),p.err}
func TestExport(t *testing.T){
 got,err:=bridge.ReadChunk(partial{io.EOF})
 if got!="end"||err!=nil{t.Fatal(got,err)}
 _,err=bridge.ReadChunk(partial{io.ErrUnexpectedEOF})
 if err!=io.ErrUnexpectedEOF{t.Fatal(err)}
}
`})
}
func TestM3Functions(t *testing.T) {
	src := `
pub interface Named {
    fn display() -> string
}
struct User {
    name: string
    pub fn display() -> string => self.name
}
fn describe(item: Named) => item.display()
fn apply(n: int, f: fn(int) -> int) => f(n)
fn makeAdder(base: int) -> fn(int) -> int {
    return x => x + base
}
fn finish(n: int) throws {
    println(n)
    throw error("cleanup")
}
fn main() {
    println(describe(User { name: "Ada" }))
    var n = 10
    let add: fn(int, int) -> int = (a,b) => a + b + n
    defer println(n)
    defer try finish(n) catch err { println(err) }
    n += 1
    let plus = makeAdder(2)
    println(add(1,2), apply(3, plus), apply(4, x => x * n))
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "Ada\n14 5 44\n10\ncleanup\n10\n" {
		t.Fatalf("%v %s", err, out)
	}
}
func TestM3Formatting(t *testing.T) {
	data := []byte("fn main() {   \nprintln(\"{ keep }\" ) // }\nif true {\nprintln(1)\n}\n}")
	want := "fn main() {\n    println(\"{ keep }\" ) // }\n    if true {\n        println(1)\n    }\n}\n"
	for i := 0; i < 2; i++ {
		out, err := Format("test.gofa", data)
		if err != nil || string(out) != want {
			t.Fatalf("%v %q", err, out)
		}
		data = out
	}
}
func TestM3Cycle(t *testing.T) {
	d := t.TempDir()
	put(t, filepath.Join(d, "go.mod"), "module demo\n")
	put(t, filepath.Join(d, "a/a.gofa"), "package a\nimport gofa \"b\"")
	put(t, filepath.Join(d, "b/b.gofa"), "package b\nimport gofa \"a\"")
	p, err := NewProject(d, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Load("a"); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatal(err)
	}
}

func TestM3Negative(t *testing.T) {
	for src, want := range map[string]string{
		"fn main(){assert true}":                                                                             "assert outside test",
		"fn f() throws {} fn main() throws {defer try f()}":                                                  "catch",
		"fn f() throws {} fn main(){defer try f() catch e {return}}":                                         "return inside",
		"fn main(){let (a,b) = raw local()}":                                                                 "direct Go call",
		"fn main(){let f: fn(int) -> int = (a,b) => a+b}":                                                    "matching fn type",
		"interface Readable { fn read() -> int } fn use(r: Readable) => r.read() fn main(){println(use(1))}": "does not implement",
	} {
		_, err := Compile("bad.gofa", strings.NewReader(src))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: expected %q, got %v", src, want, err)
		}
	}
}
func TestM3References(t *testing.T) {
	src := `
import "encoding/json"
import "os"
struct Config { pub port: int = 8080 }
fn main() throws {
    var c = Config {}
    let data = try os.ReadFile("data")
    try json.Unmarshal(data, mut c)
    println(c.port)
    let file = try os.Open("data") ?? throw error("missing file")
    defer try file.Close() catch err { println(err) }
    let info = try file.Stat() ?? throw error("missing info")
    println(info.Name())
}
`
	bin := compileBinary(t, src)
	dir := t.TempDir()
	put(t, filepath.Join(dir, "data"), `{"port":3030}`)
	cmd := exec.Command(bin)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "3030\ndata\n" {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestM3AssertionFailure(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/assertions\n")
	put(t, filepath.Join(root, "example_test.gofa"), `package assertions
test "reports expression" {
    assert (2 + 2) == 5
}
`)
	p := runProject(t, root, true)
	tmp := t.TempDir()
	if err := p.Write(tmp); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", ".")
	cmd.Dir = tmp
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err == nil || !bytes.Contains(out, []byte("example_test.gofa:3:5: assertion failed: (2 + 2) == 5")) {
		t.Fatalf("%v: %s", err, out)
	}
}
