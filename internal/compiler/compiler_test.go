package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestPropagation(t *testing.T) {
	data, err := os.ReadFile("../../examples/hello.gofa")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		input, want string
		status      int
	}{{"21", "你好，Gofa！ 42", 0}, {"bad", "invalid syntax", 1}} {
		t.Run(tc.input, func(t *testing.T) {
			src := strings.Replace(string(data), "21", tc.input, 1)
			code, err := Compile("hello.gofa", strings.NewReader(src))
			if err != nil {
				t.Fatal(err)
			}
			dir := t.TempDir()
			path := filepath.Join(dir, "main.go")
			bin := testExe(dir, "app")
			if err = os.WriteFile(path, code, 0600); err != nil {
				t.Fatal(err)
			}
			if out, err := exec.Command("go", "build", "-o", bin, path).CombinedOutput(); err != nil {
				t.Fatalf("%v %s", err, out)
			}
			cmd := exec.Command(bin)
			out, err := cmd.CombinedOutput()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != tc.status || !strings.Contains(string(out), tc.want) {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}
func TestDiagnostics(t *testing.T) {
	for src, want := range map[string]string{
		"fn main() {\nlet x = foo()?\n}": "bad.gofa:2:1:",
		"fn main() {":                    "expected expression",
		"fn main() {} fn main() {}":      "duplicate function",
		"fn main() { let x = 1 } ?":      "expected \"fn\"",
		"fn main(a: int) {}":             "no parameters",
		"fn empty() {}":                  "missing fn main",
	} {
		_, err := Compile("bad.gofa", strings.NewReader(src))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
}
func TestArithmetic(t *testing.T) {
	prog, err := parse("math.gofa", strings.NewReader("fn main() { println(2 + 3 * 4) }"))
	if err != nil {
		t.Fatal(err)
	}
	e := prog.funcs[0].body[0].value.args[0]
	if e.atom != "+" || e.left.atom != "2" || e.right.atom != "*" || e.right.left.atom != "3" || e.right.right.atom != "4" {
		t.Errorf("unexpected precedence: %+v", e)
	}
}

func TestM1Diagnostics(t *testing.T) {
	cases := []struct{ src, want string }{
		{"pub fn foo() {} fn main() {}", "explicit return type"},
		{"fn main()! {}", "replace !"},
		{"fn main() { throw error(\"oops\") }", "throw requires throws"},
		{"fn main() { try println(1) }", "does not throw"},
		{"fn f() throws {} fn main() { try f() }", "or a catch"},
		{"fn main() { f() } fn f() throws {}", "gofa.unhandled-error"},
		{"import \"fmt\"\nfn main() {\n    fmt.Println(1)\n}", "bad.gofa:3:5: gofa.unhandled-error"},
		{"fn f() => f() fn main() {}", "recursive inference"},
		{"fn f(b: bool) { if b { return 1 } } fn main() {}", "missing return"},
		{"fn f(b: bool) { if b { return 1 } return false } fn main() {}", "cannot use"},
		{"fn main() {\n println(1 + false)\n}", "bad.gofa:2:"},
		{"fn main() { let x = try f() catch e {} } fn f() -> int throws { return 1 }", "catch must yield"},
		{"fn main() { try f() catch e { return } } fn f() throws { throw 42 }", "cannot use"},
	}
	for _, tc := range cases {
		_, err := Compile("bad.gofa", strings.NewReader(tc.src))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %s", tc.src, err, tc.want)
		}
	}
}

func TestM1Execution(t *testing.T) {
	src := `
import "strconv"
fn main() throws {
    if false && try check() { println("unexpected") }
    if true || try check() { println("short") }
    if try check() && true { println(double(try number("6"))) }
    let fallback = try number("bad") catch err {
        println("fallback")
        42
    }
    try display(fallback)
    try broken() catch err { println(err) }
    discard broken()
    try stop() catch err { println(err) }
}
fn check() throws { println("once") return true }
pub fn double(n: int) -> int => n * 2
fn number(text: string) throws => try strconv.Atoi(text)
pub fn display(n: int) -> () throws { println(n) }
fn broken() throws { throw error("broken") }
fn stop() throws {
    try broken() catch err { throw wrap(err, "reason") }
}
`
	code, err := Compile("test.gofa", strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "func Double(n int) int") {
		t.Fatal(string(code))
	}
	file := filepath.Join(t.TempDir(), "main.go")
	if err := os.WriteFile(file, code, 0600); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("go", "run", file).CombinedOutput()
	if err != nil || string(out) != "short\nonce\n12\nfallback\n42\nbroken\nreason: broken\n" {
		t.Fatalf("%v %s\n%s", err, out, code)
	}
}
