package compiler

import (
	"strings"
	"testing"
)

func TestGoSyntaxLoopAndTry(t *testing.T) {
	runSnippet(t, `
fn try(x: int) -> int => x + 1
fn forever() -> int { for { return 9 } }
struct Job { try: int }
fn main() {
    n := 0
    for {
        n = try(n)
        if n < 3 { continue }
        loop { n += 1 break }
        break
    }
    for n < 5 { n += 1 }
    let try = Job { try: n }
    println(try.try, forever())
}`, "5 9\n")
}

func TestGoSyntaxImports(t *testing.T) {
	d := t.TempDir()
	put(t, d+"/go.mod", "module example.org/prefix\n\ngo 1.23\n")
	put(t, d+"/lib/lib.gofa", `package lib
pub fn try() -> string => " ok "`)
	put(t, d+"/main.gofa", `import f "fmt"
import gofa l "lib"
import std txt "text"
import "strings" as old
import _ "image/png"
fn main() {
    println(f.Sprint(old.ToUpper(txt.trimSpace(l.try()))))
}`)
	p := runProject(t, d, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
    main()
    // Output: OK
}`})
}

func TestGoSyntaxResultSelection(t *testing.T) {
	runSnippet(t, `
import conv "strconv"
import "net"
import "strings"
fn parse(s: string) -> int throws => conv.Atoi(s)
fn main() throws {
    n, err := conv.Atoi("42")
    println(n, err == nil)
    n, bad := conv.Atoi("bad")
    println(n, bad != nil)
    let (x, e) = raw conv.Atoi("7")
    println(x, e == nil)
    let (a, b, issue) = net.SplitHostPort("broken")
    println(a == "", b == "", issue != nil)
    host, port := net.SplitHostPort("localhost:81")
    println(host,port)
    h, p := net.SplitHostPort("bad") catch err { ("fallback","0") }
    println(h,p)
    value, _ := conv.Atoi("5")
    println(value, parse("bad") catch err { 10 })
    left, right, ok := strings.Cut("a:b",":")
    println(left, right, ok)
    let (try, problem) = conv.Atoi("3")
    println(try, problem == nil)
}`, "42 true\n0 true\n7 true\ntrue true true\nlocalhost 81\nfallback 0\n5 10\na b true\n3 true\n")
}

func TestGoSyntaxDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`import "net" fn main() { a,b := net.SplitHostPort("x") }`, "unhandled error"},
		{`import "strconv" fn main() { x, y := strconv.Atoi("x"), 2 }`, "unhandled error"},
		{`import "strconv" fn main() { n, e := strconv.Atoi("1") catch err { 0 } }`, "expected multi-result"},
		{`import "strings" fn main() { a,b := strings.Cut("a",":") }`, "wrong number of bindings"},
		{`import f "fmt" as other fn main() {}`, "import alias specified twice"},
		{`import _ "fmt" as f fn main() {}`, "import alias specified twice"},
		{`import f fn main() {}`, "expected quoted import path"},
		{`import f "fmt" import f "strings" fn main() {}`, "conflicting imports"},
		{`import "strconv" fn main() { n := strconv.Atoi("1") }`, "unhandled error"},
		{`import "strconv" fn main() throws { a,b,c := strconv.Atoi("1") }`, "wrong number of bindings"},
		{`fn fail() -> int throws => 1 fn main() { x, err := fail() }`, "unhandled error"},
		{`fn main() { for { break } continue }`, "expected loop"},
	} {
		_, err := Compile("bad.gofa", strings.NewReader(tc.src))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.src, err)
		}
	}
}

func TestGoResultContexts(t *testing.T) {
	runSnippet(t, `
import "strconv"
fn parse(s: string) -> string throws => strconv.Itoa(strconv.Atoi(s))
fn main() {
    let f = strconv.Atoi
    defer f("bad") catch err { println("cleanup") }
    defer f("42") catch err { println("unexpected") }
    defer discard strconv.Atoi("ignored")
    println(parse("bad") catch err { "nested" })
    n, _ := f("bad")
    println(n, f("bad") catch err { 7 })
}`, "nested\n0 7\ncleanup\n")
}

func TestGoResultContextErrors(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{`defer strconv.Atoi("42")`, "deferred cleanup requires"},
		{`go strconv.Atoi("42")`, "go requires a non-throwing function without results"},
		{`go strconv.Itoa(1)`, "go requires a non-throwing function without results"},
		{`let f = strconv.Atoi; println(f("x"))`, "unhandled error"},
		{`a, _ := strconv.Atoi(strconv.Itoa(strconv.Atoi("bad")))`, "unhandled error"},
		{`let (a, b) = raw strconv.Atoi("1") catch err { 0 }`, "raw requires a direct Go call"},
	} {
		_, err := Compile("bad.gofa", strings.NewReader("import \"strconv\"\nfn main() { "+tc.body+" }"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.body, err)
		}
	}
}
