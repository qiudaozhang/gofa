package compiler

import (
	"os/exec"
	"strings"
	"testing"
)

// Calls resolved by the type checker (local methods, Go functions and Go
// methods) keep the same receiver substitution, argument conversion and error
// propagation when lowering consumes the recorded plan.
func TestResolvedMethodAndGoCallPlanRuntime(t *testing.T) {
	src := `import "bufio"
import "os"
import "strings"
import "strconv"

struct Box<T> {
    value: T
    fn get() -> T => self.value
    mut fn set(next: T) { self.value = next }
}

fn parse(text: string) -> int throws {
    let n = strconv.Atoi(text)
    return n * 2
}

fn main() throws {
    var box = Box<int> { value: 1 }
    box.set(9)
    println(box.get())

    let reader = strings.NewReader("hello") ?? throw error("missing Go value")
    println(reader.Len())

    let writer = bufio.NewWriter(os.Stdout) ?? throw error("missing Go value")
    let doubled = parse("21")
    let (written, writeErr) = raw writer.WriteString("method=${doubled}\n")
    println(written, writeErr == nil)
    writer.Flush()

    let (head, tail, found) = strings.Cut("a|b", "|")
    let (parsed, parseErr) = raw strconv.Atoi("7")
    println(head, tail, found, parsed, parseErr == nil)
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "9\n5\n10 true\nmethod=42\na b true 7 true\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}

// Callback adaptation reuses the same top-level function identity that the
// type checker recorded, and throws functions keep their error propagation.
func TestResolvedCallbackIdentifier(t *testing.T) {
	root := t.TempDir()
	put(t, root+"/helper/go.mod", "module example.org/callbacktarget\n\ngo 1.23\n")
	put(t, root+"/helper/helper.go", `package callbacktarget
type Handler interface{ Handle(v int) string }
func Run(h Handler, v int) string { return h.Handle(v) }
`)
	put(t, root+"/go.mod", `module example.org/callbackmain

go 1.23

require example.org/callbacktarget v0.0.0

replace example.org/callbacktarget => ./helper
`)
	put(t, root+"/main.gofa", `import "example.org/callbacktarget" as target

fn label(value: int) -> string {
    println("called")
    return "v=${value}"
}

fn main() {
    println(target.Run(label, 7))
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // called
 // v=7
}
`})
}

func TestResolvedCallDiagnosticsRetained(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`import "strconv" fn main() { strconv.Atoi("x") }`, "gofa.unhandled-error"},
		{`struct B { n: int mut fn set(v: int) { self.n = v } } fn main() { let b = B { n: 1 } b.set(2) }`, "expected mutable target"},
		{`struct B { fn fail() throws {} } fn main() { let b = B {} b.fail() }`, "gofa.unhandled-error"},
	} {
		_, err := Compile("bad.gofa", strings.NewReader(tc.src))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: got %v, want %q", tc.src, err, tc.want)
		}
	}
}

// Enum constructors and match patterns are resolved once during type checking;
// lowering consumes the stored enum and variant plans for guards, payloads,
// nested matches and literal patterns.
func TestResolvedEnumAndMatchPlanRuntime(t *testing.T) {
	src := `enum Shape {
    Point
    Circle(r: int)
    Rect(w: int, h: int)
}

fn area(s: Shape) -> int {
    return match s {
        Shape.Point => 0,
        Shape.Circle(r) if r > 5 => 100,
        Shape.Circle(r) => r * r,
        Shape.Rect(w, h) => w * h,
    }
}

fn label(n: int) -> string {
    return match n {
        0 => "zero",
        1 | 2 => "small",
        _ => "other",
    }
}

fn main() {
    let shapes = [Shape.Point, Shape.Circle(3), Shape.Circle(6), Shape.Rect(2, 4)]
    for s in shapes {
        println(area(s))
    }
    println(label(0), label(2), label(9))
    let nested = match Shape.Rect(1, 2) {
        Shape.Rect(w, h) if w + h == 3 => match Shape.Circle(h) {
            Shape.Circle(r) => r,
            _ => 0,
        },
        _ => -1,
    }
    println(nested)
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "0\n9\n100\n8\nzero small other\n2\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}

// Record literal field lookup, generic substitution and defaults are resolved
// during type checking; lowering consumes the recorded field/default plan.
func TestResolvedRecordLiteralPlanRuntime(t *testing.T) {
	src := `struct Defaults {
    name: string
    count: int = 3
    label: string = "ready"
}

struct Pair<T> {
    left: T
    right: T
}

fn next() -> int {
    println("default")
    return 9
}

struct Lazy {
    value: int = next()
}

fn main() {
    let a = Defaults { name: "first", count: 5 }
    let b = Defaults { name: "second" }
    let p = Pair<string> { right: "R", left: "L" }
    let lazy = Lazy {}
    println(a.name, a.count, a.label)
    println(b.name, b.count, b.label)
    println(p.left, p.right, lazy.value)
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "default\nfirst 5 ready\nsecond 3 ready\nL R 9\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}

// Field selectors reuse the branch and substituted field type selected by type
// checking, including optional receiver `?.` unwrapping for record fields.
func TestResolvedFieldSelectionPlanRuntime(t *testing.T) {
	src := `struct Box<T> {
    value: T
    label: string = "box"
}

struct Maybe {
    count: int?
}

fn main() {
    let b = Box<int> { value: 41 }
    let opt: Box<int>? = b
    let none: Box<int>? = nil
    println(b.value, b.label)
    println(opt?.value ?? 0, opt?.label ?? "none")
    println(none?.value ?? 7, none?.label ?? "missing")
    let some: Maybe? = Maybe { count: 5 }
    let empty: Maybe? = Maybe { count: nil }
    println(some?.count ?? -1, empty?.count ?? -2)
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "41 box\n41 box\n7 missing\n5 -2\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}
