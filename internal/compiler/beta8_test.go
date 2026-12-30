package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBeta8DefaultParameters(t *testing.T) {
	bin := compileBinary(t, `struct Box {
    value: int
    fn total(a: int, b: int = self.value, c: int = a + b) -> int => a + b + c
    mut fn bump(by: int = 1) -> int {
        self.value += by
        return self.value
    }
}
fn mark(n: int) -> int { println("m", n) return n }
fn calc(a: int, b: int = a + 1, c: int = a + b) -> int {
    return a + b + c
}
fn order(a: int, b: int = mark(7), c: int = 9) -> int => a + b + c
fn pair(a: int, b: int = 2) -> (int, int) => (a, b)
fn main() {
    println(calc(2))
    println(calc(2, c: 10))
    println(calc(c: 4, a: 1))
    var box = Box { value: 5 }
    println(box.total(2))
    println(box.total(2, c: 10))
    println(box.bump(), box.bump(by: 4), box.value)
    println(order(mark(2), c: mark(3)))
    let (p, q) = pair(8)
    println(p, q)
}`)
	out, err := exec.Command(bin).CombinedOutput()
	want := strings.Join([]string{
		"10", "15", "7",
		"14", "17", "6 10 10",
		"m 2", "m 3", "m 7", "12",
		"8 2",
	}, "\n") + "\n"
	if err != nil || strings.ReplaceAll(string(out), "\r\n", "\n") != want {
		t.Fatalf("%v:\n%s\nwant:\n%s", err, out, want)
	}
}

func TestBeta8DefaultParametersNumericLiterals(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/beta8lit\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib/lib.gofa"), `package lib
pub fn local(a: i64, b: int = 30) -> i64 => a + i64(b)
pub struct Box {
    pub value: int
    pub fn total(a: i64, b: int = self.value) -> i64 => a + i64(b)
}`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "lib"
fn local(a: i64, b: int = 30) -> i64 => a + i64(b)
fn ratio(a: float64, b: float64 = 0.5) -> float64 => a + b
fn main() {
    println(local(1))
    println(local(a: 2))
    println(ratio(1))
    println(lib.local(3))
    println(lib.local(a: 4))
    var box = lib.Box { value: 5 }
    println(box.total(6))
    println(box.total(a: 7))
}`)
	runGenerated(t, runProject(t, root, false), map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 31
 // 32
 // 1.5
 // 33
 // 34
 // 11
 // 12
}
`})
}

func TestBeta8DefaultParametersCrossPackage(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/beta8\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib/lib.gofa"), `package lib
pub fn join(prefix: string, name: string, suffix: string = "!", repeat: int = 2) -> string {
    var out = prefix + name
    var i = 0
    for i < repeat {
        out += suffix
        i += 1
    }
    return out
}
pub struct Box {
    pub value: int
    pub fn total(a: int, b: int = self.value) -> int => a + b
}
pub fn count(a: int, b: int = a + 1) -> int => a + b
pub fn withOpt(name: string, suffix: string? = nil) -> string => name + (suffix ?? "?")`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "lib"
fn main() {
    println(lib.join("[", "x"))
    println(lib.join(prefix: "<", suffix: ">", name: "y", repeat: 3))
    var box = lib.Box { value: 5 }
    println(box.total(2))
    println(lib.count(4), lib.count(a: 4, b: 10))
    println(lib.withOpt("a"), lib.withOpt("b", suffix: "!"))
}`)
	runGenerated(t, runProject(t, root, false), map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // [x!!
 // <y>>>
 // 7
 // 9 14
 // a? b!
}
`})
}

func TestBeta8DefaultParameterDiagnostics(t *testing.T) {
	for src, want := range map[string]string{
		`fn f(a: int, b: int = 1, c: int) {}`:                                   "cannot follow",
		`fn f(a: int, b: int = 1) {} fn main() { f() }`:                         "missing argument for parameter a",
		`fn f(a: int, b: int = 1) {} fn main() { f(1, 2, 3) }`:                  "expected",
		`fn f(a: int, b: int = 1) {} fn main() { f(1, c: 2) }`:                  "unknown or repeated parameter c",
		`fn f(a: int, b: int = 1) {} fn main() { f(1, b: 2, b: 3) }`:            "unknown or repeated parameter b",
		`fn fail() -> int throws { throw error("x") } fn f(a: int = fail()) {}`: "unhandled error",
		`fn f<T>(a: T, b: int = 1) {}`:                                          "generic",
		`struct S<T> { x: T fn f(a: int = 1) -> int => a }`:                     "generic",
		`interface I { fn f(a: int = 1) }`:                                      "interface method",
		`fn f(mut a: int = 1) {}`:                                               "mutable parameter",
		`fn f(a: int, b: int = a) {} fn main() { let g = f g(1) }`:              "expected 2 arguments",
	} {
		if _, err := CompileStandalone(filepath.Join(t.TempDir(), "main.gofa"), strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %s got %v", src, want, err)
		}
	}
}

func TestBeta8ThrowingLambdas(t *testing.T) {
	bin := compileBinary(t, `fn parse(text: string) -> int throws {
    if text == "bad" { throw error("bad:${text}") }
    if text == "-1" { throw error("negative") }
    return len(text)
}
fn parseAll(xs: List<string>) -> List<int> throws => xs.map(x => parse(x))
fn filtered(xs: List<string>) -> List<string> throws => xs.filter(x => parse(x) > 0)
fn found(xs: List<string>) -> string? throws => xs.find(x => parse(x) == 2)
fn total(xs: List<string>) -> int throws => xs.sum(x => parse(x))
fn flags(xs: List<string>) -> bool throws => xs.any(x => parse(x) == 3)
fn allPositive(xs: List<string>) -> bool throws => xs.all(x => parse(x) > 0)
fn expanded(xs: List<string>) -> List<int> throws => xs.flatMap(x => [parse(x), parse(x) + 1])
fn safe(xs: List<string>) -> List<int> {
    return xs.map(x => parse(x) catch err { 0 })
}
fn main() throws {
    println(parseAll(["a", "bb", "ccc"]))
    println(filtered(["a", "bb", "ccc"]))
    println(found(["a", "bb"]) ?? "none")
    println(total(["a", "bb"]))
    println(flags(["a", "bb", "ccc"]), allPositive(["a", "bb"]))
    println(expanded(["a"]))
    println(safe(["a", "bad", "ccc"]))
    let caught = parseAll(["a", "bad"]) catch err {
        println("caught", err)
        let empty = [0].filter(x => false)
        empty
    }
    println(caught.len())
    println(total(["a", "bad"]) catch err { -1 })
    let thrown = ["a", "-1"].map(x => parse(x)) catch err {
        println("lambda", err)
        let empty = [0].filter(x => false)
        empty
    }
    println(thrown.len())
}`)
	out, err := exec.Command(bin).CombinedOutput()
	want := strings.Join([]string{
		"[1 2 3]", "[a bb ccc]", "bb", "3", "true true", "[1 2]", "[1 0 3]",
		"caught bad:bad", "0", "-1", "lambda negative", "0",
	}, "\n") + "\n"
	if err != nil || strings.ReplaceAll(string(out), "\r\n", "\n") != want {
		t.Fatalf("%v:\n%s\nwant:\n%s", err, out, want)
	}
}

func TestBeta8ThrowingLambdaDiagnostics(t *testing.T) {
	for src, want := range map[string]string{
		`fn fail(x: int) -> int throws { throw error("x") } fn main() { let xs = [1] let ys = xs.map(x => fail(x)) }`:        "unhandled error",
		`fn fail(x: int) -> int throws { throw error("x") } fn main() { let xs = [1] let ys = xs.filter(x => fail(x) > 0) }`: "unhandled error",
		`fn take(f: fn(int) -> int) {} fn main() { take(x => throw error("x")) }`:                                            "throw requires throws on lambda",
		`fn fail(x: int) -> int throws { throw error("x") } fn main() { let xs = [1] let ys = xs.sum(x => fail(x)) }`:        "unhandled error",
	} {
		if _, err := CompileStandalone(filepath.Join(t.TempDir(), "main.gofa"), strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %s got %v", src, want, err)
		}
	}
}
