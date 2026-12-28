package compiler

import (
	"os/exec"
	"strings"
	"testing"
)

func TestIfExpressionRuntime(t *testing.T) {
	src := `fn grade(score: int) -> string {
    return if score >= 60 { "pass" } else { "retry" }
}

fn choose(flag: bool) -> int {
    let value = if flag { 1 } else { 2 }
    return value
}

fn withReturn(flag: bool) -> int {
    let value = if flag { return 10 } else { 20 }
    return value
}

fn withThrow(flag: bool) -> int throws {
    let value = if flag { throw error("bad") } else { 7 }
    return value
}

fn label(a: bool, b: bool) -> string {
    return if a { "a" } else if b { "b" } else { "c" }
}

fn side(flag: bool) -> int {
    let result = if flag {
        println("then")
        1
    } else {
        println("else")
        2
    }
    return result
}

fn main() {
    println(grade(70), grade(50))
    println(choose(true), choose(false))
    println(withReturn(true), withReturn(false))
    let handled = try withThrow(true) catch err { -1 }
    let ok = try withThrow(false) catch err { -1 }
    println(handled, ok)
    println(label(true, false), label(false, true), label(false, false))
    println(side(true), side(false))
    let typed: i32 = if true { 1 } else { 2 }
    let optional: int? = if true { 3 } else { 4 }
    println(typed, optional ?? 0)
    let scoped = if true {
        let temp = 5
        temp * 2
    } else {
        let temp = 9
        temp * 3
    }
    println(scoped)
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "pass retry\n1 2\n10 20\n-1 7\na b c\nthen\nelse\n1 2\n1 3\n10\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}

func TestIfExpressionDiagnosticsAndFormat(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`fn main() { let x = if true { 1 } else { "bad" } println(x) }`, "cannot use string as int in if expression"},
		{`fn main() { let x = if 1 { 2 } else { 3 } println(x) }`, "cannot use int as bool in if condition"},
		{`fn main() { let x = if true { let y = 1 } else { 2 } println(x) }`, "if expression branch must yield a value"},
		{`fn main() throws { let x = if true { 1 } println(x) }`, "expected \"else\""},
	} {
		msg := compileErrorMessage(t, tc.src)
		if !strings.Contains(msg, tc.want) {
			t.Fatalf("%s: got %v, want %q", tc.src, msg, tc.want)
		}
	}
	code := "fn main() {\n    let x = if true { 1 } else { 2 }\n    println(x)\n}\n"
	out, err := Format("if.gofa", []byte(code))
	if err != nil || string(out) != code {
		t.Fatalf("format = %q, %v", out, err)
	}
}

func TestRecordDestructuringRuntime(t *testing.T) {
	src := `struct Point {
    x: int
    y: int
}

struct Box<T> {
    value: T
    label: string = "box"
}

fn makePoint() -> Point {
    println("make")
    return Point { x: 1, y: 2 }
}

fn main() {
    let { x, y } = makePoint()
    println(x, y)

    let { y: py, x: px } = Point { x: 3, y: 4 }
    println(px, py)

    var { x: mx, y: my } = Point { x: 5, y: 6 }
    mx += 1
    println(mx, my)

    let { x: _ } = Point { x: 7, y: 8 }
    println("skip")

    let boxed = Box<int> { value: 41 }
    let { value } = boxed
    println(value)

    let { value: text } = Box<string> { value: "hi" }
    println(text)

    let { x: typedX }: Point = Point { x: 9, y: 10 }
    println(typedX)
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "make\n1 2\n3 4\n6 6\nskip\n41\nhi\n9\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}

func TestRecordDestructuringDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`struct P { x: int y: int } fn main() { let { z } = P { x: 1, y: 2 } println(z) }`, "unknown or repeated field z on P"},
		{`struct P { x: int y: int } fn main() { let { x, x: other } = P { x: 1, y: 2 } println(x, other) }`, "unknown or repeated field x on P"},
		{`fn main() { let { x } = 1 println(x) }`, "record destructuring requires struct"},
		{`struct P { x: int } fn main() { let { x } = P { x: 1 } x = 2 }`, "expected mutable target"},
		{`struct P { x: int } fn main() { let { x }: string = P { x: 1 } println(x) }`, "cannot use P as string"},
	} {
		msg := compileErrorMessage(t, tc.src)
		if !strings.Contains(msg, tc.want) {
			t.Fatalf("%s: got %v, want %q", tc.src, msg, tc.want)
		}
	}
}
