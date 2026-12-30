package compiler

import (
	"os/exec"
	"strings"
	"testing"
)

func runSnippet(t *testing.T, src, want string) {
	t.Helper()
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != want {
		t.Fatalf("got %v %q, want %q", err, out, want)
	}
}

func TestImplBlocks(t *testing.T) {
	src := `
struct Counter {
    value: int
}

impl Counter {
    mut fn add(delta: int) -> int {
        self.value += delta
        return self.value
    }
}

impl Counter {
    pub fn get() -> int => self.value
}

fn main() {
    var c = Counter { value: 1 }
    println(c.add(2), c.get())
}
`
	code, err := Compile("test.gofa", strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(code), "impl") {
		t.Fatalf("unexpected impl in generated Go:\n%s", code)
	}
	runSnippet(t, src, "3 3\n")
}

func TestConditionFor(t *testing.T) {
	src := `
fn main() {
    var i = 0
    for i < 3 {
        i += 1
        if i == 2 { continue }
        println("step", i)
    }
    var n = 0
    for n < 2 {
        n += 1
    }
    println("for", n)

    var j = 0
    for j < 10 {
        j += 1
        if j == 4 { break }
    }
    println("break", j)

    var total = 0
    for x in [1, 2, 3, 4] {
        if x == 3 { break }
        if x == 2 { continue }
        total += x
    }
    println("range", total)

    var count = 0
    for count < 2 {
        count += 1
        println("count", count)
    }
}
`
	runSnippet(t, src, "step 1\nstep 3\nfor 2\nbreak 4\nrange 1\ncount 1\ncount 2\n")
}

func TestStatementElseIf(t *testing.T) {
	src := `
fn classify(x: int) -> string {
    if x < 0 {
        return "neg"
    } else if x == 0 {
        return "zero"
    } else if x < 10 {
        return "small"
    } else {
        return "big"
    }
}
fn main() {
    println(classify(-1), classify(0), classify(5), classify(20))
}
`
	runSnippet(t, src, "neg zero small big\n")
}

func TestMatchStatement(t *testing.T) {
	src := `
enum Kind { A B C }

fn main() {
    var label = ""
    match Kind.B {
        Kind.A => label = "a",
        Kind.B => {
            label = "b"
        }
        Kind.C => label = "c",
    }
    println(label)

    var total = 0
    for i in 0..<5 {
        match i {
            0 | 1 => total += 10,
            2 => { total += 20 }
            _ => total += 1,
        }
    }
    println(total)

    var k = Kind.A
    var guard = false
    match k {
        Kind.A if guard => { label = "guarded" },
        Kind.A => { label = "fallback" },
        _ => { label = "other" },
    }
    println(label)

    let maybe: int? = 7
    match maybe {
        nil => { label = "none" },
        Some(v) => { label = "v=${v}" },
    }
    println(label)

    var count = 0
    for i in 0..<10 {
        match i {
            3 => { break },
            _ => { count += 1 },
        }
    }
    println("loop", count)
}
`
	// 0,1 -> 10+10; 2 -> +20; 3,4 -> +1 each = 42
	runSnippet(t, src, "b\n42\nfallback\nv=7\nloop 3\n")
}

func TestThrowsTupleResults(t *testing.T) {
	src := `
fn lookup(key: string) -> (string, bool) throws {
    if key == "bad" { throw error("bad key") }
    return ("value-${key}", key != "")
}

fn inner(key: string) -> (string, bool) throws {
    let (v, ok) = lookup(key)
    return (v + "!", ok)
}

fn pair() -> (int, int) => (1, 2)

fn main() throws {
    let (v, ok) = inner("a")
    println(v, ok)
    let (x, y) = lookup("")
    println(x, y)
    let (v2, ok2) = inner("bad") catch err {
        println("caught");
        ("", false)
    }
    println(v2, ok2)
    let (a, b) = pair()
    println(a, b)
}
`
	code, err := Compile("test.gofa", strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "func lookup(key string) (string, bool, error)") {
		t.Fatalf("unexpected signature:\n%s", code)
	}
	runSnippet(t, src, "value-a! true\nvalue- false\ncaught\n false\n1 2\n")
}

func TestMatchStatementExits(t *testing.T) {
	runSnippet(t, `
fn choose(x: int) -> int {
    match x {
        0 => { return 1 },
        _ => { return 2 },
    }
}
fn fallback(x: int?) -> int {
    match x {
        _ => { return 3 },
    }
}
fn main() { println(choose(0), choose(4), fallback(nil)) }
`, "1 2 3\n")
}

func TestImplicitPropagationGoTuple(t *testing.T) {
	runSnippet(t, `
import "net"
fn split(addr: string) -> (string, string) throws {
    let (host, port) = net.SplitHostPort(addr)
    return (host, port)
}
fn main() {
    let (a, b) = split("localhost:80") catch err { ("unexpected", "failure") }
    let (c, d) = split("invalid") catch err { ("fallback", "1") }
    let (e, f) = net.SplitHostPort("invalid") catch err { ("local", "2") }
    println(a, b, c, d, e, f)
}
`, "localhost 80 fallback 1 local 2\n")
}

func TestRemovedTry(t *testing.T) {
	_, err := Compile("old.gofa", strings.NewReader("fn f() throws {} fn main() throws { try f() }"))
	if err == nil || !strings.Contains(err.Error(), "remove try") {
		t.Fatalf("expected migration diagnostic, got %v", err)
	}
}

func TestImplicitPropagationIgnoredTuple(t *testing.T) {
	runSnippet(t, `
import "net"
fn pair() -> (int, int) throws { throw error("pair") }
fn work() throws {
    discard pair()
    println("unreachable")
}
fn addr() throws { net.SplitHostPort("invalid") }
fn main() {
    work() catch err { println(err) }
    addr() catch err { println("address") }
}
`, "pair\naddress\n")
}

func TestRemovedWhile(t *testing.T) {
	_, err := Compile("old.gofa", strings.NewReader("fn main() { while true { break } }"))
	if err == nil || !strings.Contains(err.Error(), "use for instead of while") {
		t.Fatalf("expected migration diagnostic, got %v", err)
	}
}

func TestUnifiedMatch(t *testing.T) {
	runSnippet(t, `
enum Token { Number(n: int) Bad }

fn read(t: Token) -> int throws {
    return match t {
        Token.Bad => throw error("bad token"),
        Token.Number(n) if n == 0 => return 10,
        Token.Number(n) => {
            let twice = n * 2
            match twice {
                4 => { let x = twice + 1; x }
                _ => if n > 0 { twice } else { 0 },
            }
        }
    }
}
fn main() throws {
    println(read(Token.Number(2)), read(Token.Number(0)), read(Token.Number(3)))
    let fallback = read(Token.Bad) catch err {
        match 0 { _ => { println(err); 42 } }
    }
    println(fallback)
    var total = 0
    for i in 0..<6 {
        let next = match i {
            1 => continue,
            4 => break,
            _ => { let x = i; x },
        }
        total += next
    }
    println(total)
    match 1 { 1 => { println("used"); 123 }, _ => 0 }
    let v: int? = 7
    match v {
        Some(n) if n > 0 => { println(n) }
        _ => println("unexpected"),
    }
    let m: Map<string, int> = match v {
        nil => {},
        Some(n) => {"key": n},
    }
    println(m["key"] ?? 0)
}
`, "5 10 6\nbad token\n42\n5\nused\n7\n7\n")
}

func TestMatchBlockDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`fn main() { let x = match 1 { _ => { println(1) } } }`, "expression has no value"},
		{`fn main() { let x = match 1 { _ => { let n = 1 } } }`, "match arm must yield a value"},
		{`fn main() { let x = match 1 { 1 => { 1 }, _ => { "x" } } }`, "cannot use string as int in match arm"},
		{`fn main() { match 1 { 1 => { println(1) } } }`, "non-exhaustive match"},
		{`fn main() { let x = match 1 { 1 => throw error("bad"), _ => 0 } }`, "throw requires throws"},
	} {
		if _, err := Compile("match.gofa", strings.NewReader(tc.src)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: got %v, want %s", tc.src, err, tc.want)
		}
	}
}

func TestMatchEvaluationAndExits(t *testing.T) {
	runSnippet(t, `
fn subject(n: int) -> int {
    println("subject", n)
    return n
}
fn guard(n: int) -> bool {
    println("guard", n)
    return n > 0
}
fn choose(n: int) -> int {
    return match subject(n) {
        0 => if n == 0 { return 10 } else { return 20 },
        x if guard(x) => { let y = x + 1; y }
        x if guard(x + 2) => 30,
        _ => 40,
    }
}
fn main() {
    println(choose(0))
    println(choose(1))
    println(choose(-1))
}
`, "subject 0\n10\nsubject 1\nguard 1\n2\nsubject -1\nguard -1\nguard 1\n30\n")
}

func TestDiscardPropagatesErrors(t *testing.T) {
	runSnippet(t, `
import "strconv"
fn check(n: int) -> int throws {
    println(n)
    if n > 0 { throw error("limit") }
    return n
}
fn stop() -> () throws { throw error("stop") }
fn work() throws {
    defer discard stop()
    discard check(0)
    discard check(1)
    println("unreachable")
}
fn cleanup() throws { discard stop() }
fn parse() throws { discard strconv.Atoi("bad") }
fn main() {
    work() catch err { println(err) }
    cleanup() catch err { println(err) }
    parse() catch err { println("parse") }
    discard check(2) catch err { println(err) }
}
`, "0\n1\nlimit\nstop\nparse\n2\nlimit\n")
	for _, result := range []string{"int", "()"} {
		src := "fn check() -> " + result + " throws { throw error(\"limit\") }\nfn main() { discard check() }"
		if _, err := Compile("discard.gofa", strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), "unhandled error") {
			t.Fatalf("%s: %v", result, err)
		}
	}
}
