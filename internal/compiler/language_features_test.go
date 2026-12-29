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

func TestWhileAndConditionFor(t *testing.T) {
	src := `
fn main() {
    var i = 0
    while i < 3 {
        i += 1
        if i == 2 { continue }
        println("while", i)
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
    while count < 2 {
        count += 1
        println("count", count)
    }
}
`
	runSnippet(t, src, "while 1\nwhile 3\nfor 2\nbreak 4\nrange 1\ncount 1\ncount 2\n")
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
    let (v, ok) = try lookup(key)
    return (v + "!", ok)
}

fn pair() -> (int, int) => (1, 2)

fn main() throws {
    let (v, ok) = try inner("a")
    println(v, ok)
    let (x, y) = try lookup("")
    println(x, y)
    let (v2, ok2) = try inner("bad") catch err {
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
