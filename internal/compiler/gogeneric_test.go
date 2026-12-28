package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoGenericStdlibRuntime(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/gogenericstdlib\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `import "slices"
import "maps"
fn main() {
    var xs = [3, 1, 2]
    slices.Sort(xs)
    println(xs, slices.Contains(xs, 2), slices.Index(xs, 3))
    let a = [1, 2]
    let b = [3, 4]
    println(slices.Concat(a, b))
    slices.SortFunc(xs, (x, y) => y - x)
    println(xs)
    slices.Sort<List<int>, int>(xs)
    let m = {"a": 1, "b": 2}
    let c = maps.Clone<Map<string, int>, string, int>(m)
    println(c["b"] ?? 0, xs)
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // [1 2 3] true 2
 // [1 2 3 4]
 // [3 2 1]
 // 2 [1 2 3]
}
`})
}

func TestGoGenericInferenceContextRuntime(t *testing.T) {
	src := `import "slices"
fn main() {
    let xs: List<uint> = [1, 2, 3]
    println(slices.Contains(xs, 2))
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "true\n" {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestGoGenericDiagnostics(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{
			"inferred constraint failure",
			`import "slices"
fn main() {
    let xs = [true, false]
    slices.Sort(xs)
}`,
			"cannot instantiate Go function slices.Sort",
		},
		{
			"explicit constraint failure",
			`import "slices"
fn main() { slices.Sort<List<bool>, bool>([true]) }`,
			"does not satisfy cmp.Ordered",
		},
		{
			"inferred argument mismatch",
			`import "slices"
fn main() { println(slices.Contains([1, 2], "x")) }`,
			"cannot use string as int in argument to slices.Contains",
		},
		{
			"wrong explicit type argument count",
			`import "slices"
fn main() { let xs = [2, 1] slices.Sort<int>(xs) }`,
			"wrong type argument count for slices.Sort: got 1, want 2",
		},
		{
			"missing arguments",
			`import "slices"
fn main() { slices.Sort() }`,
			"expected 1 arguments for slices.Sort",
		},
		{
			"explicit args on non generic Go function",
			`import "fmt"
fn main() { fmt.Println<int>(1) }`,
			"not a generic function",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile("check.gofa", strings.NewReader(tc.src))
			if err == nil {
				t.Fatalf("expected %q", tc.want)
			}
			found := false
			for _, p := range Diagnostics(err) {
				if !strings.Contains(p.Message, tc.want) {
					continue
				}
				found = true
				if p.Code != "E0103" {
					t.Fatalf("diagnostic %q code = %q, want E0103", p.Message, p.Code)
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

func TestGoGenericLocalTypeArgsRuntime(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "helper/go.mod"), "module example.org/localhelper\n\ngo 1.23\n")
	put(t, filepath.Join(root, "helper/helper.go"), `package localhelper

import "fmt"

func Twice[T any](v T) []T { return []T{v, v} }
func Describe[T fmt.Stringer](v T) string { return "value=" + v.String() }
func Same[T comparable](a, b T) bool { return a == b }

type Wrapper[T any] struct{ V T }
func MakeWrapper[T any](v T) Wrapper[T] { return Wrapper[T]{V: v} }
func (w Wrapper[T]) Unwrap() T { return w.V }
`)
	put(t, filepath.Join(root, "go.mod"), `module example.org/localgeneric

go 1.23

require example.org/localhelper v0.0.0

replace example.org/localhelper => ./helper
`)
	put(t, filepath.Join(root, "main.gofa"), `import "example.org/localhelper" as h

struct User {
    name: string
    pub fn string() -> string => self.name
}
struct Point { x: int y: int }
enum Color { Red Green }
struct Box<T> { value: T }

fn main() {
    let u = User{name: "Ada"}
    let users = h.Twice(u)
    println(len(users), users[1].name)
    println(h.Describe<User>(u))
    println(h.Same<Point>(Point{x: 1, y: 2}, Point{x: 1, y: 2}))
    println(h.Same<Color>(Color.Red, Color.Red))
    let bx: Box<User> = Box<User>{value: u}
    println(h.Twice<Box<User>>(bx)[0].value.name)
    let w = h.MakeWrapper(bx)
    println(w.Unwrap().value.name)
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 2 Ada
 // value=Ada
 // true
 // true
 // Ada
 // Ada
}
`})
}

func TestGoGenericHelperModuleRuntime(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "helper/go.mod"), "module example.org/helper\n\ngo 1.23\n")
	put(t, filepath.Join(root, "helper/helper.go"), `package helper

import "errors"

type Pair[A, B any] struct {
	First  A
	Second B
}

func MakePair[A, B any](a A, b B) Pair[A, B] {
	return Pair[A, B]{First: a, Second: b}
}

func (p Pair[A, B]) Swap() Pair[B, A] {
	return Pair[B, A]{First: p.Second, Second: p.First}
}

func Split[T any](v T) (T, bool) {
	return v, true
}

func Fail[T any](v T) (T, error) {
	var zero T
	return zero, errors.New("boom")
}
`)
	put(t, filepath.Join(root, "go.mod"), `module example.org/gogenericheck

go 1.23

require example.org/helper v0.0.0

replace example.org/helper => ./helper
`)
	put(t, filepath.Join(root, "main.gofa"), `import "example.org/helper" as h
fn first(p: h.Pair<int, string>) -> int => p.First
fn main() {
    let p = h.MakePair(1, "a")
    let q = p.Swap()
    println(q.First, q.Second, first(h.MakePair<int, string>(2, "b")))
    let (v, ok) = h.Split(7)
    println(v, ok)
    let (rawv, err) = raw h.Fail(9)
    if let e = err {
        println(rawv, e)
    } else {
        println("missing")
    }
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // a 1 2
 // 7 true
 // 0 boom
}
`})
}
