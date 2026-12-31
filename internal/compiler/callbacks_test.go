package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoInterfaceCallbackAdaptersRuntime(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "helper/go.mod"), "module example.org/callbacks\n\ngo 1.23\n")
	put(t, filepath.Join(root, "helper/callbacks.go"), `package callbacks

type Handler interface{ Handle(value int) string }
type Writer interface{ Write(data []byte) (int, error) }
type Notifier interface{ Notify() }
type Guard interface{ Check() error }
type Pairer interface{ Pair() (string, error) }
type Multi interface {
	A()
	B()
}

func Run(h Handler, value int) string          { return h.Handle(value) }
func Consume(w Writer, text string) (int, error) { return w.Write([]byte(text)) }
func NotifyAll(n Notifier)                     { n.Notify() }
func GuardIt(g Guard) error                    { return g.Check() }
func PairIt(p Pairer) (string, error)          { return p.Pair() }
func Many(m Multi)                             { m.A(); m.B() }
`)
	put(t, filepath.Join(root, "go.mod"), `module example.org/callbacksmain

go 1.23

require example.org/callbacks v0.0.0

replace example.org/callbacks => ./helper
`)
	put(t, filepath.Join(root, "main.gofa"), `import "example.org/callbacks" as cb

fn label(value: int) -> string => "v=${value}"

fn writeText(data: List<byte>?) -> int throws {
    let text = string(data ?? [])
    println("write=${text}")
    return len(text)
}

fn notify() {
    println("notified")
}

fn verify() throws {
    println("verify")
    if false {
        throw error("never")
    }
}

fn pairValue() -> string throws {
    return "paired"
}

fn main() throws {
    println(cb.Run(label, 7))
    println(cb.Run((v) => "lambda=${v}", 8))
    let prefix = "cap"
    let handler: cb.Handler = (v) => "${prefix}:${v}"
    println(cb.Run(handler, 9))
    println(cb.Consume(writeText, "hi"))
    cb.NotifyAll(notify)
    cb.NotifyAll(() => println("inline-notify"))
    cb.GuardIt(verify)
    println("guarded")
    println(cb.PairIt(pairValue))
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // v=7
 // lambda=8
 // cap:9
 // write=hi
 // 2
 // notified
 // inline-notify
 // verify
 // guarded
 // paired
}
`})
}

func TestHTTPHandlerInterfaceCallbackRuntime(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/httpcallback\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `import "net/http"

fn handle(w: http.ResponseWriter, r: http.Request) {
    var path = ""
    if r.URL != nil {
        path = r.URL.Path
    }
    let data = bytes("ok:" + path)
    w.Write(data) catch err {
        println(err)
        0
    }
}

fn handleOptional(w: http.ResponseWriter?, r: *http.Request?) {
    if let writer = w {
        if let req = r { handle(writer, req) }
    }
}

fn register() {
    http.Handle("/direct", handleOptional)
    http.Handle("/lambda", (w, r) => handleOptional(w, r))
}

fn main() {
    register()
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"handler_test.go": `package main
import (
 "net/http"
 "net/http/httptest"
 "testing"
)
func TestHandlerAdapters(t *testing.T) {
 register()
 for _, path := range []string{"/direct", "/lambda"} {
  w := httptest.NewRecorder()
  http.DefaultServeMux.ServeHTTP(w, httptest.NewRequest("GET", path, nil))
  if w.Code != 200 || w.Body.String() != "ok:"+path {
   t.Fatalf("%s: %d %q", path, w.Code, w.Body.String())
  }
 }
}
`})
}

func TestGoInterfaceCallbackDiagnostics(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{
			"multi-method interface",
			`import "io"
fn main() { let rw: io.ReadWriter = (n) => n }`,
			"callback adaptation requires exactly one",
		},
		{
			"lambda cannot satisfy throwing method",
			`import "io"
fn main() { let w: io.Writer = (data) => 1 }`,
			"use a named throws function",
		},
		{
			"non-throwing callback for error result",
			`import "io"
fn write(data: List<byte>?) -> int => len(data ?? [])
fn main() { let w: io.Writer = write }`,
			"callback must declare throws",
		},
		{
			"result type mismatch",
			`import "fmt"
fn label() -> int => 1
fn main() { let s: fmt.Stringer = label }`,
			"is not assignable to string",
		},
		{
			"parameter count mismatch",
			`import "fmt"
fn label(x: int) -> string => "x"
fn main() { let s: fmt.Stringer = label }`,
			"callback expects 1 parameters",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile("bad.gofa", strings.NewReader(tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestGoInterfaceCallbackCompileAndRun(t *testing.T) {
	src := `import "fmt"
import "strings"
fn shout() -> string => "hello"
fn main() {
    let s: fmt.Stringer = shout
    println(s.String(), strings.ToUpper(s.String()))
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "hello HELLO\n" {
		t.Fatalf("%v: %q", err, out)
	}
}
