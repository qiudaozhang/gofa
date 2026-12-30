package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestTypeCheckCollectsMultipleErrors(t *testing.T) {
	src := `fn add(a: int, b: int) -> int => a + b
struct User {
    name: string
    age: int
}
fn maybe() -> int? { return nil }
fn main() {
    let a = 1 + true
    let b = add(1, "two")
    let c = User { name: "Ada" }
    let d = 1 ?? 2
    let e = maybe()
    let f: int = e
    let g = [1, "x"]
}
`
	file := filepath.Join(t.TempDir(), "bad.gofa")
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Compile(file, strings.NewReader(src))
	if err == nil {
		t.Fatal("expected type diagnostics")
	}
	problems := Diagnostics(err)
	if len(problems) != 6 {
		t.Fatalf("got %d problems: %v", len(problems), problems)
	}
	want := []string{
		"cannot use bool as int in +",
		"cannot use string as int in argument to add",
		"missing field age",
		"?? requires optional value",
		"cannot use __gofaOption[int] as int in declaration of f",
		"cannot use string as int in list literal",
	}
	for i, p := range problems {
		if !strings.Contains(p.Message, want[i]) {
			t.Errorf("problem %d = %q, want %q", i, p.Message, want[i])
		}
		if p.Code != "gofa.semantic-error" {
			t.Errorf("problem %d code = %q, want gofa.semantic-error", i, p.Code)
		}
		if p.File == "" || p.Line == 0 {
			t.Errorf("problem %d has no source position: %+v", i, p)
		}
	}
	text := Explain(err)
	for _, phrase := range want {
		if !strings.Contains(text, phrase) || !strings.Contains(text, "^") {
			t.Errorf("Explain missing %q: %s", phrase, text)
		}
	}
}

func TestTypeCheckDiagnostics(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{"binary operand", `fn main() { println(1 + false) }`, "cannot use bool as int in +"},
		{"string numeric operand", `fn main() { let s = "a" + 1 }`, "cannot use int as string in +"},
		{"call argument", `fn f(a: int) {} fn main() { f("x") }`, "cannot use string as int in argument to f"},
		{"call arity", `fn f(a: int) {} fn main() { f() }`, "expected 1 arguments for f"},
		{"return type", `fn f() -> int { return "x" } fn main() {}`, "cannot use string as int in return statement"},
		{"let annotation", `fn main() { let x: int = "x" }`, "cannot use string as int in declaration of x"},
		{"assignment", `fn main() { var x = 1 x = "x" }`, "cannot use string as int in assignment"},
		{"compound assignment", `fn main() { var x = 1 x += true }`, "cannot use bool as int in assignment"},
		{"missing field", `struct U { name: string age: int } fn main() { let u = U { name: "a" } }`, "missing field age"},
		{"unknown field", `struct U { name: string } fn main() { let u = U { bad: 1 } }`, "unknown or repeated field bad"},
		{"field type", `struct U { name: string } fn main() { let u = U { name: 1 } }`, "cannot use int as string in field name"},
		{"unknown field access", `struct U { name: string } fn main() { let u = U { name: "a" } println(u.missing) }`, "unknown field missing on U"},
		{"nil needs optional", `fn main() { let x = nil }`, "nil requires"},
		{"if let needs optional", `fn main() { if let x = 1 { println(x) } }`, "if let requires optional value"},
		{"safe access needs optional", `struct U { name: string } fn main() { let u = U { name: "a" } println(u?.name) }`, "?. requires optional receiver"},
		{"coalesce needs optional", `fn main() { println(1 ?? 2) }`, "?? requires optional value"},
		{"optional assignment", `fn f() -> int? { return nil } fn main() { var x = 0 x = f() }`, "cannot use __gofaOption[int] as int in assignment"},
		{"optional argument", `fn f() -> int? { return nil } fn need(n: int) {} fn main() { need(f()) }`, "cannot use __gofaOption[int] as int in argument to need"},
		{"list index type", `fn main() { let xs = [1] let x = xs["a"] }`, "cannot use string as int in index"},
		{"map key type", `fn main() { let m: Map<string, int> = {} let x = m[1] }`, "cannot use int as string in map key"},
		{"map optional value", `fn main() { let m: Map<string, int?> = {} let x = m["a"] }`, "use getEntry for optional map values"},
		{"index non-collection", `fn main() { let x = (1)[0] }`, "index requires List or Map"},
		{"slice bound type", `fn main() { let xs = [1] let y = xs[0..<"a"] }`, "cannot use string as int in slice"},
		{"send value type", `fn main() { let ch = channel<int>() ch <- "x" }`, "cannot use string as int in send"},
		{"channel capacity", `fn main() { let ch = channel<int>("x") }`, "cannot use string as int in channel capacity"},
		{"enum unknown variant", `enum E { A } fn main() { let e = E.B() }`, "unknown variant E.B"},
		{"enum arity", `enum E { A(n: int) } fn main() { let e = E.A() }`, "E.A requires 1 values"},
		{"enum field type", `enum E { A(n: int) } fn main() { let e = E.A("x") }`, "cannot use string as int in variant E.A"},
		{"lambda context", `fn main() { let f = x => x + 1 }`, "lambda requires a matching fn type"},
		{"lambda body type", `fn main() { let f: fn(int) -> int = x => x + true }`, "cannot use bool as int in +"},
		{"lambda arity", `fn main() { let f: fn(int) -> int = (a, b) => a + b }`, "lambda requires a matching fn type"},
		{"match arm type", `fn main() { let x = match 1 { 1 => "a", _ => 2 } }`, "cannot use int as string in match arm"},
		{"match guard type", `fn main() { let x = match 1 { n if n => 1, _ => 2 } }`, "cannot use int as bool in match guard"},
		{"match pattern type", `fn main() { let x = match 1 { "a" => 1, _ => 2 } }`, "cannot use string as int in match pattern"},
		{"go argument type", `import "strconv" fn main() { let x = strconv.Atoi(1) }`, "cannot use int as string in argument to strconv.Atoi"},
		{"go nil argument", `import "strconv" fn main() { println(strconv.Itoa(nil)) }`, "cannot use nil as int in argument to strconv.Itoa"},
		{"go interface argument", `import "io" fn main() { let data = io.ReadAll(1) }`, "cannot use int as io.Reader in argument to io.ReadAll"},
		{"catch non-throwing", `fn f() -> int => 1 fn main() { let x = f() catch err { 0 } }`, "does not throw"},
		{"throw non-error", `fn main() throws { throw 42 }`, "cannot use int as error in throw"},
		{"recursive inference", `fn f() => f() fn main() {}`, "recursive inference requires an explicit return type for f"},
		{"cannot infer generic", `fn make<T>() -> T? { return nil } fn main() { let x = make() }`, "cannot infer T; provide explicit type arguments"},
		{"generic constraint", `pub interface Named { fn display() -> string } fn show<T: Named>(x: T) {} fn main() { show(1) }`, "int does not satisfy Named"},
		{"generic type arg count", `fn one<T>(x: T) -> T => x fn main() { let x = one<int, string>(1) }`, "wrong type argument count for one"},
		{"non-generic type args", `fn f(x: int) -> int => x fn main() { let y = f<int>(1) }`, "not a generic function"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile("bad.gofa", strings.NewReader(tc.src))
			if err == nil {
				t.Fatalf("expected error containing %q", tc.want)
			}
			found := false
			for _, p := range Diagnostics(err) {
				if strings.Contains(p.Message, tc.want) {
					found = true
					if p.Code != "gofa.semantic-error" {
						t.Fatalf("diagnostic %q code = %q, want gofa.semantic-error", p.Message, p.Code)
					}
					if p.Line == 0 || p.Column == 0 {
						t.Fatalf("diagnostic %q has no position: %+v", p.Message, p)
					}
				}
			}
			if !found {
				t.Fatalf("got %v, want diagnostic containing %q", err, tc.want)
			}
		})
	}
}

func TestTypeCheckInferenceAccepts(t *testing.T) {
	src := `
struct Box<T> {
    value: T
    fn get() -> T => self.value
}
fn maybe(ok: bool) -> int? {
    if ok { return 1 }
    return nil
}
fn inferred(n: int) {
    return n + 1
}
fn apply(x: int, f: fn(int) -> int) -> int => f(x)
fn main() {
    let box = Box<int> { value: 2 }
    let list = [1, 2, 3]
    let mapped = list.filter(x => x > 1).map(x => x * box.get()).take(1)
    let value = maybe(false) ?? apply(mapped[0], x => inferred(x))
    println(value)
    var m: Map<string, List<int>?> = {}
    m["a"] = nil
    let (item, ok) = m.getEntry("a")
    println(ok, item ?? [])
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "5\ntrue []\n" {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestTypeCheckImportedInterface(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/interfaces\n\ngo 1.23\n")
	put(t, filepath.Join(root, "model/model.gofa"), `package model
pub interface Named {
    fn display() -> string
}
pub fn show(item: Named) -> string => item.display()
`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "model"
struct User {
    name: string
    pub fn display() -> string => self.name
}
fn main() {
    println(model.show(User { name: "Ada" }))
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // Ada
}
`})
	put(t, filepath.Join(root, "main.gofa"), `import gofa "model"
struct Plain { name: string }
fn main() {
    println(model.show(Plain { name: "Ada" }))
}
`)
	p2, err := NewProject(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := p2.Load(p2.Target); err == nil || !strings.Contains(err.Error(), "does not implement") {
		t.Fatalf("got %v, want does not implement", err)
	}
}
