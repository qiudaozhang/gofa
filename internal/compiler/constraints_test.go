package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGenericConstraintValidation(t *testing.T) {
	cases := []struct {
		name, src, want, code string
	}{
		{
			"function parameter record constraint",
			`interface Named { fn name() -> string }
struct Box<T: Named> { value: T }
fn use(b: Box<int>) {}
fn main() {}`,
			"int does not satisfy Named", "gofa.semantic-error",
		},
		{
			"comparable record constraint",
			`struct Pair<T: comparable> { first: T second: T }
fn use(p: Pair<List<int>>) {}
fn main() {}`,
			"[]int does not satisfy comparable", "gofa.semantic-error",
		},
		{
			"record field propagates constraint",
			`interface Named { fn name() -> string }
struct Box<T: Named> { value: T }
struct Wrap<T> { box: Box<T> }
fn main() {}`,
			"T does not satisfy Named", "gofa.semantic-error",
		},
		{
			"generic result record constraint",
			`interface Named { fn name() -> string }
struct Box<T: Named> { value: T }
fn make<T>(x: T) -> Box<T> => Box<T> { value: x }
fn main() {}`,
			"T does not satisfy Named", "gofa.semantic-error",
		},
		{
			"local annotation record constraint",
			`interface Named { fn name() -> string }
struct Box<T: Named> { value: T }
fn main() { let b: Box<int> = Box<int> { value: 1 } }`,
			"int does not satisfy Named", "gofa.semantic-error",
		},
		{
			"enum payload record constraint",
			`interface Named { fn name() -> string }
struct Box<T: Named> { value: T }
enum Bad { Value(box: Box<int>) }
fn main() {}`,
			"int does not satisfy Named", "gofa.semantic-error",
		},
		{
			"interface signature record constraint",
			`interface Named { fn name() -> string }
struct Box<T: Named> { value: T }
interface Holder { fn box(b: Box<int>) -> Box<int> }
fn main() {}`,
			"int does not satisfy Named", "gofa.semantic-error",
		},
		{
			"channel type argument constraint",
			`interface Named { fn name() -> string }
struct Box<T: Named> { value: T }
fn main() { let ch = channel<Box<int>>(1) println(ch) }`,
			"int does not satisfy Named", "gofa.semantic-error",
		},
		{
			"nested generic argument constraint",
			`interface Named { fn name() -> string }
struct Box<T: Named> { value: T }
struct Pair<T: comparable> { first: T second: T }
fn use(p: Pair<Box<int>>) {}
fn main() {}`,
			"int does not satisfy Named", "gofa.semantic-error",
		},
		{
			"interface constrained type parameter is not comparable",
			`interface Named { fn name() -> string }
struct Pair<T: comparable> { first: T second: T }
fn use<T: Named>(p: Pair<T>) {}
fn main() {}`,
			"T does not satisfy comparable", "gofa.semantic-error",
		},
		{
			"interface constrained generic map key",
			`interface Named { fn name() -> string }
fn use<T: Named>(m: Map<T, string>) {}
fn main() {}`,
			"map key type T is not comparable", "gofa.semantic-error",
		},
		{
			"concrete interface type is comparable",
			`interface Named { fn name() -> string }
struct Pair<T: comparable> { first: T second: T }
fn use(p: Pair<Named>) {}
fn main() {}`,
			"", "",
		},
		{
			"transitive interface constraint is valid",
			`interface Named { fn name() -> string }
interface Person { fn name() -> string fn age() -> int }
struct Box<T: Named> { value: T }
fn use<T: Person>(b: Box<T>) {}
fn main() {}`,
			"", "",
		},
		{
			"comparable parameter is valid numeric record",
			`struct Pair<T: comparable> { first: T second: T }
fn use(p: Pair<int>) {}
fn main() {}`,
			"", "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile("check.gofa", strings.NewReader(tc.src))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected %q", tc.want)
			}
			found := false
			for _, p := range Diagnostics(err) {
				if !strings.Contains(p.Message, tc.want) {
					continue
				}
				found = true
				if p.Code != tc.code {
					t.Fatalf("diagnostic %q code = %q, want %q", p.Message, p.Code, tc.code)
				}
				if p.Line == 0 || p.Column == 0 {
					t.Fatalf("diagnostic %q has no source position: %+v", p.Message, p)
				}
			}
			if !found {
				t.Fatalf("got %v, want diagnostic containing %q", err, tc.want)
			}
		})
	}
}

func TestGenericConstraintCollectsMultipleErrors(t *testing.T) {
	src := `interface Named { fn name() -> string }
struct Box<T: Named> { value: T }
struct Pair<T: comparable> { first: T second: T }
fn use(b: Box<int>, p: Pair<List<int>>) {}
fn main() {}`
	_, err := Compile("check.gofa", strings.NewReader(src))
	if err == nil {
		t.Fatal("expected constraint diagnostics")
	}
	problems := Diagnostics(err)
	want := []string{"int does not satisfy Named", "[]int does not satisfy comparable"}
	if len(problems) != len(want) {
		t.Fatalf("got %d problems: %v", len(problems), problems)
	}
	for i, p := range problems {
		if !strings.Contains(p.Message, want[i]) || p.Code != "gofa.semantic-error" || p.Line == 0 {
			t.Errorf("problem %d = %+v, want %q with gofa.semantic-error and position", i, p, want[i])
		}
	}
}

func TestNestedOptionalInstantiation(t *testing.T) {
	cases := []struct {
		name, src string
	}{
		{
			"generic optional result",
			`fn maybe<T>(x: T) -> T? => x
fn main() { let x = maybe<int?>(nil) println(x) }`,
		},
		{
			"generic record field annotation",
			`struct Box<T> { value: T? }
fn use(b: Box<int?>) {}
fn main() {}`,
		},
		{
			"generic record literal",
			`struct Box<T> { value: T? }
fn main() { let b = Box<int?> { value: nil } println(b) }`,
		},
		{
			"generic method signature",
			`struct Box<T> { value: T fn peek() -> T? => self.value }
fn use(b: Box<int?>) {}
fn main() {}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile("check.gofa", strings.NewReader(tc.src))
			if err == nil || !strings.Contains(err.Error(), "nested optional") {
				t.Fatalf("got %v, want nested optional diagnostic", err)
			}
			for _, p := range Diagnostics(err) {
				if p.Code != "gofa.semantic-error" || p.Line == 0 {
					t.Fatalf("unexpected diagnostic metadata: %+v", p)
				}
			}
		})
	}
}

func TestNestedOptionalContainersAreValid(t *testing.T) {
	src := `struct Box<T> { value: T }
fn use(b: Box<List<int?>>, c: List<int?>?) {}
fn main() {}`
	if _, err := Compile("check.gofa", strings.NewReader(src)); err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
}

func TestGenericConstraintRuntime(t *testing.T) {
	src := `interface Named {
    fn name() -> string
}
interface Person {
    fn name() -> string
    fn age() -> int
}
struct Box<T: Named> {
    value: T
}
struct Pair<T: comparable> {
    first: T
    second: T
}
struct User {
    title: string
    years: int
    fn name() -> string => self.title
    fn age() -> int => self.years
}
fn label<T: Named>(b: Box<T>) -> string => b.value.name()
fn newest<T: Person>(b: Box<T>) -> string {
    return "${label<T>(b)}:${b.value.age()}"
}
fn main() {
    let u = User { title: "Ada", years: 36 }
    let b = Box<User> { value: u }
    let p = Pair<User> { first: u, second: u }
    println(newest<User>(b), p.first.name())
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "Ada:36 Ada\n" {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestCrossPackageGenericConstraints(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/genericcheck\n\ngo 1.23\n")
	put(t, filepath.Join(root, "model/model.gofa"), `package model
pub interface Named {
    fn name() -> string
}
pub interface Person {
    fn name() -> string
    fn age() -> int
}
pub struct Box<T: Named> {
    pub value: T
}
pub struct User {
    title: string
    years: int
    pub fn name() -> string => self.title
    pub fn age() -> int => self.years
}
pub fn newUser(name: string, age: int) -> User => User { title: name, years: age }
pub fn label<T: Named>(x: T) -> string => x.name()
`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "model" as m
fn valid<T: m.Person>(b: m.Box<T>) -> string => m.label<T>(b.value)
fn main() {
    let u = m.newUser("Ada", 36)
    let b = m.Box<m.User> { value: u }
    println(valid<m.User>(b))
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
	put(t, filepath.Join(root, "main.gofa"), `import gofa "model" as m
fn invalid<T>(b: m.Box<T>) {}
fn main() {}
`)
	p, err := NewProject(root, false)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Load(".")
	if err == nil || !strings.Contains(err.Error(), "T does not satisfy m.Named") {
		t.Fatalf("got %v, want imported constraint diagnostic", err)
	}
	for _, d := range Diagnostics(err) {
		if d.Code != "gofa.semantic-error" || !strings.Contains(d.File, "main.gofa") {
			t.Fatalf("unexpected diagnostic: %+v", d)
		}
	}
}
