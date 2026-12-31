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
    println(slices.Concat(a, b) ?? [])
    slices.SortFunc(xs, (x, y) => y - x)
    println(xs)
    slices.Sort<List<int>, int>(xs)
    let m = {"a": 1, "b": 2}
    let c = maps.Clone<Map<string, int>, string, int>(m) ?? {}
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
				if p.Code != "gofa.semantic-error" {
					t.Fatalf("diagnostic %q code = %q, want gofa.semantic-error", p.Message, p.Code)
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
    let users = h.Twice(u) ?? []
    println(len(users), users[1].name)
    println(h.Describe<User>(u))
    println(h.Same<Point>(Point{x: 1, y: 2}, Point{x: 1, y: 2}))
    println(h.Same<Color>(Color.Red, Color.Red))
    let bx: Box<User> = Box<User>{value: u}
    println((h.Twice<Box<User>>(bx) ?? [bx])[0].value.name)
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

func TestGoGenericOptionalTypeArgsRuntime(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "helper/go.mod"), "module example.org/optionalhelper\n\ngo 1.23\n")
	put(t, filepath.Join(root, "helper/helper.go"), `package optionalhelper

type Box[T any] struct{ V T }

func (b Box[T]) Get() T { return b.V }
func Wrap[T any](v T) Box[T] { return Box[T]{V: v} }
func Identity[T any](v T) T { return v }
func Same[T comparable](a, b T) bool { return a == b }
func SliceOf[T any](values ...T) []T { return values }
func First[T any](values []T) (T, bool) {
	if len(values) == 0 {
		var zero T
		return zero, false
	}
	return values[0], true
}
func Apply[T any](v T, f func(T) T) T { return f(v) }
func Transform[T, U any](xs []T, f func(T) U) []U {
	out := make([]U, len(xs))
	for i, v := range xs {
		out[i] = f(v)
	}
	return out
}
func Flip[T, U any](f func(T) U, xs []T) []U {
	out := make([]U, len(xs))
	for i, v := range xs {
		out[i] = f(v)
	}
	return out
}
func Project[T, U any](v T, f func(T) []U) []U { return f(v) }
`)
	put(t, filepath.Join(root, "go.mod"), `module example.org/optionalgeneric

go 1.23

require example.org/optionalhelper v0.0.0

replace example.org/optionalhelper => ./helper
`)
	put(t, filepath.Join(root, "main.gofa"), `import "example.org/optionalhelper" as h

struct User {
    name: string
}

fn maybe(ok: bool, value: int) -> int? {
    if ok {
        return value
    }
    return nil
}
fn userMaybe(ok: bool) -> User? {
    if ok {
        return User { name: "Ada" }
    }
    return nil
}

fn main() {
    let a = maybe(true, 7)
    let b = maybe(false, 0)
    println(a ?? 0, b ?? 9)
    println(h.Identity(a) ?? 0, h.Same<int?>(a, maybe(true, 7)), h.Same(a, b))
    let box = h.Wrap<int?>(a)
    println(box.V ?? 0, box.Get() ?? 0, h.Wrap(b).V ?? 4)
    let list = h.SliceOf<int?>(a, b, nil) ?? []
    println(list.len(), list[0] ?? 0, list[1] ?? -1, list[2] ?? 8)
    let u = h.Identity<User?>(userMaybe(true))
    println(u?.name ?? "none", h.Identity(userMaybe(false))?.name ?? "missing")
    if let v = h.Identity(a) {
        println(v + 1)
    }
    let (head, ok) = h.First(list)
    println(ok, head ?? 0)
    println(h.Apply<int?>(a, (v) => h.Identity(v)) ?? 0)
    let doubled = h.Transform([1, 2, 3], (v) => v * 2) ?? []
    let labels = h.Transform(doubled, (v) => "${v}!") ?? []
    println(doubled, labels)
    let flipped = h.Flip((v) => v + 1, [4, 5]) ?? []
    println(flipped)
    let opts = h.Transform([1, 2], (v) => maybe(v == 1, v)) ?? []
    println(opts[0] ?? 0, opts[1] ?? 7)
    let projected = h.Project(5, (v) => [v, v + 1]) ?? []
    println(projected)
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 7 9
 // 7 true false
 // 7 7 4
 // 3 7 -1 8
 // Ada missing
 // 8
 // true 7
 // 7
 // [2 4 6] [2! 4! 6!]
 // [5 6]
 // 1 7
 // [5 6]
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

func Tail[T any](v T) (int, T) { return 42, v }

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
    number, flag := h.Tail<bool>(false)
    println(number, flag, h.Tail<error>(error("bad")) catch err { 13 })
    inferred, firstErr := h.Fail(9)
    explicit, secondErr := h.Fail<string>("x")
    println(inferred, firstErr != nil, explicit == "", secondErr != nil, h.Fail(1) catch err { 5 })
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
 // 42 false 13
 // 0 true true true 5
 // 0 boom
}
`})
}
