package compiler

import (
	"os/exec"
	"strings"
	"testing"
)

func TestControlFlowCollectsMultipleDiagnostics(t *testing.T) {
	src := `fn incomplete(b: bool) -> int {
    if b { return 1 }
}
enum Cmd { A B }
fn uncovered(c: Cmd) -> int {
    return match c { Cmd.A => 1 }
}
fn body() {
    return
    println(1)
    assert true
}
fn risky() -> int throws => 1
fn main() {
    let a = risky()
    let b = try risky()
}
`
	_, err := Compile("bad.gora", strings.NewReader(src))
	if err == nil {
		t.Fatal("expected semantic diagnostics")
	}
	problems := Diagnostics(err)
	want := []struct{ code, message string }{
		{"E0103", "missing return in incomplete"},
		{"E0401", "non-exhaustive match: missing Cmd.B"},
		{"E0103", "unreachable statement"},
		{"E0103", "unreachable statement"},
		{"E0103", "assert outside test"},
		{"E0201", "unhandled error from risky"},
		{"E0103", "try requires throws on main or a catch block"},
	}
	if len(problems) != len(want) {
		t.Fatalf("got %d problems: %v", len(problems), problems)
	}
	for i, w := range want {
		p := problems[i]
		if p.Code != w.code || !strings.Contains(p.Message, w.message) {
			t.Errorf("problem %d = %s: %s, want %s containing %q", i, p.Code, p.Message, w.code, w.message)
		}
		if p.Line == 0 || p.Column == 0 {
			t.Errorf("problem %d has no source position: %+v", i, p)
		}
	}
}

func TestControlFlowDiagnostics(t *testing.T) {
	cases := []struct {
		name, src, want, code string
	}{
		{
			"missing inferred return",
			`fn f(b: bool) { if b { return 1 } } fn main() {}`,
			"missing return in f", "E0103",
		},
		{
			"loop with break still needs return",
			`fn f() -> int { loop { break } } fn main() {}`,
			"missing return in f", "E0103",
		},
		{
			"unreachable after return",
			`fn f() -> int { return 1 println(2) } fn main() {}`,
			"unreachable statement", "E0103",
		},
		{
			"unreachable after complete if",
			`fn f(b: bool) -> int { if b { return 1 } else { return 2 } return 3 } fn main() {}`,
			"unreachable statement", "E0103",
		},
		{
			"unreachable after infinite loop",
			`fn f() -> int { loop {} return 1 } fn main() {}`,
			"unreachable statement", "E0103",
		},
		{
			"unreachable after break",
			`fn main() { loop { break println(1) } }`,
			"unreachable statement", "E0103",
		},
		{
			"unreachable after continue",
			`fn main() { loop { continue println(1) } }`,
			"unreachable statement", "E0103",
		},
		{
			"break outside loop",
			`fn main() { break }`,
			"expected loop", "E0103",
		},
		{
			"continue outside loop",
			`fn main() { continue }`,
			"expected loop", "E0103",
		},
		{
			"break in deferred cleanup",
			`fn f() throws {} fn g() { loop { defer try f() catch e { break } } } fn main() { g() }`,
			"break inside deferred cleanup", "E0103",
		},
		{
			"assert outside test",
			`fn main() { assert true }`,
			"assert outside test", "E0103",
		},
		{
			"throw requires throws",
			`fn main() { throw error("x") }`,
			"throw requires throws on main", "E0103",
		},
		{
			"coalescing throw requires throws",
			`fn maybe() -> int? { return nil } fn main() { let x = maybe() ?? throw error("x") }`,
			"throw requires throws on main", "E0103",
		},
		{
			"try propagation requires throws",
			`fn f() -> int throws => 1 fn main() { let x = try f() }`,
			"try requires throws on main or a catch block", "E0103",
		},
		{
			"unhandled function error",
			`fn f() throws {} fn main() { f() }`,
			"unhandled error from f", "E0201",
		},
		{
			"unhandled method error",
			`struct S { fn fail() throws {} } fn main() { let s = S {} s.fail() }`,
			"unhandled error from fail", "E0201",
		},
		{
			"unhandled Go error",
			`import "strconv" fn main() { let n = strconv.Atoi("x") }`,
			"unhandled error from strconv.Atoi", "E0201",
		},
		{
			"unhandled error in argument",
			`fn f() -> int throws => 1 fn need(x: int) {} fn main() { need(f()) }`,
			"unhandled error from f", "E0201",
		},
		{
			"defer requires call",
			`fn main() { defer 1 }`,
			"defer requires a call", "E0103",
		},
		{
			"defer collection operation",
			`fn main() { var xs = [1] defer xs.push(2) }`,
			"cannot defer a collection operation", "E0103",
		},
		{
			"defer try requires catch",
			`fn f() throws {} fn main() throws { defer try f() }`,
			"try requires throws on main or a catch block", "E0103",
		},
		{
			"defer unhandled error",
			`fn f() throws {} fn main() { defer f() }`,
			"unhandled error from f", "E0201",
		},
		{
			"defer cleanup return",
			`fn f() throws {} fn main() { defer try f() catch e { return } }`,
			"return inside deferred cleanup", "E0103",
		},
		{
			"defer cleanup throw",
			`fn f() throws {} fn main() throws { defer try f() catch e { throw e } }`,
			"throw requires throws on main", "E0103",
		},
		{
			"defer cleanup uncaught try",
			`fn f() throws {} fn main() throws { defer try f() catch e { try f() } }`,
			"catch block", "E0103",
		},
		{
			"go requires call",
			`fn main() { go 1 }`,
			"go requires a call", "E0103",
		},
		{
			"go throwing function",
			`fn f() throws {} fn main() { go f() }`,
			"go requires a non-throwing function without results", "E0103",
		},
		{
			"go value result",
			`fn f() -> int => 1 fn main() { go f() }`,
			"go requires a non-throwing function without results", "E0103",
		},
		{
			"go collection operation",
			`fn main() { let xs = [1] go xs.len() }`,
			"go requires a void function", "E0103",
		},
		{
			"channel call shape",
			`fn main() { defer channel<int>() }`,
			"expected channel<T>(capacity)", "E0103",
		},
		{
			"catch must yield",
			`fn f() -> int throws => 1 fn main() { let x = try f() catch e {} }`,
			"catch must yield a value or exit the function", "E0103",
		},
		{
			"lambda cannot propagate throws",
			`fn f() -> int throws => 1 fn main() throws { let cb: fn() -> int = () => try f() }`,
			"catch block", "E0103",
		},
		{
			"lambda cannot throw expression",
			`fn maybe() -> int? { return nil } fn main() throws { let cb: fn() -> int = () => maybe() ?? throw error("x") }`,
			"throw requires throws on lambda", "E0103",
		},
		{
			"enum match missing variant",
			`enum Cmd { A B } fn f(c: Cmd) -> int { return match c { Cmd.A => 1 } } fn main() {}`,
			"non-exhaustive match: missing Cmd.B", "E0401",
		},
		{
			"guarded match does not exhaust",
			`enum Cmd { A B } fn f(c: Cmd) -> int { return match c { Cmd.A if true => 1, Cmd.B => 2 } } fn main() {}`,
			"non-exhaustive match: missing Cmd.A", "E0401",
		},
		{
			"open match missing wildcard",
			`fn f(n: int) -> int { return match n { 1 => 10 } } fn main() {}`,
			"non-exhaustive match: missing _", "E0401",
		},
		{
			"unreachable match arm",
			`enum Cmd { A B } fn f(c: Cmd) -> int { return match c { _ => 1, Cmd.B => 2 } } fn main() {}`,
			"unreachable match arm", "E0103",
		},
		{
			"unreachable variant pattern",
			`enum Cmd { A B } fn f(c: Cmd) -> int { return match c { Cmd.B => 1, Cmd.B => 2, Cmd.A => 3 } } fn main() {}`,
			"unreachable variant B", "E0103",
		},
		{
			"empty match",
			`fn main() { let x = match 1 {} }`,
			"empty match", "E0103",
		},
		{
			"map literal key must be comparable",
			`fn main() { let m = { [1]: 2 } }`,
			"map key type []int is not comparable", "E0103",
		},
		{
			"push during mutable iteration",
			`fn main() { var xs = [1] for mut x in xs { xs.push(x) } }`,
			"cannot push during mutable iteration", "E0103",
		},
		{
			"replace list during mutable iteration",
			`fn main() { var xs = [1] for mut x in xs { xs = [2] } }`,
			"cannot replace list during mutable iteration", "E0103",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile("bad.gora", strings.NewReader(tc.src))
			if err == nil {
				t.Fatalf("expected %q", tc.want)
			}
			found := false
			for _, p := range Diagnostics(err) {
				if strings.Contains(p.Message, tc.want) {
					found = true
					if tc.code != "" && p.Code != tc.code {
						t.Fatalf("diagnostic %q code = %q, want %q", p.Message, p.Code, tc.code)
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

func TestControlFlowAccepts(t *testing.T) {
	src := `
enum Mode {
    A(n: int)
    B
}
fn risky(ok: bool) -> int throws {
    if !ok { throw error("bad") }
    return 7
}
fn fallback(ok: bool) -> int {
    let x = try risky(ok) catch err {
        if ok { return 1 }
        return 2
    }
    return x
}
fn propagate(ok: bool) -> int throws {
    let x = try risky(ok) catch err {
        throw wrap(err, "ctx")
    }
    return x
}
fn count(n: int) -> int {
    var total = 0
    var i = 0
    loop {
        if i >= n { break }
        i += 1
        if i == 2 { continue }
        total += i
    }
    return total
}
fn spin() -> int {
    loop {}
}
fn wait(ch: Recv<int>) -> int {
    loop {
        select {
            case (v, ok) = <-ch => {
                if ok { return v }
                return 0
            }
            case _ = <-ch => { return -1 }
        }
    }
}
fn pick(m: Mode) -> string {
    return match m {
        Mode.A(n) => "a${n}",
        Mode.B => "b",
    }
}
fn main() throws {
    println(fallback(true), fallback(false), try propagate(true))
    try propagate(false) catch err { println(err) 0 }
    discard risky(false)
    println(count(4), pick(Mode.A(3)), pick(Mode.B))
    var items = [1]
    for x in items { println(x) }
    for mut x in items { x += 1 }
    items.push(2)
    println(items[0], items.len())
    defer println("done")
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	want := "7 2 7\nctx: bad\n8 a3 b\n1\n2 2\ndone\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}
