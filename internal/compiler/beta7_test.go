package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBeta7CallsAndUpdates(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/beta\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib/lib.gofa"), `package lib
pub struct Cfg {
    pub name: string
    pub port: int = 80
    pub tag: int?
    pub fn display(prefix: string, suffix: string) -> string => prefix + self.name + suffix
}
pub fn pair<T>(a: T,b: T) -> List<T> => [a,b]`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "lib"
fn mark(n: int) -> int { println(n) return n }
fn main() {
    let xs = lib.pair(b: mark(2), a: mark(1))
    println(xs[0],xs[1])
    let old = lib.Cfg {name: "old", tag: nil}
    let next = lib.Cfg {name: "new", tag: 7, ..old}
    println(old.name,next.port,next.tag ?? 0)
    println(next.display(suffix: "]",prefix: "["))
}`)
	runGenerated(t, runProject(t, root, false), map[string]string{"main_test.go": `package main
func Example(){
 main()
 // Output:
 // 2
 // 1
 // 1 2
 // old 80 7
 // [new]
}
`})
}

func TestBeta7MoneyAndCollections(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/beta\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `import std "money" as cash
fn main() {}
fn total(text: string, units: i64) -> cash.Money throws {
    let price = cash.fromYuan(text)
    return price * units + cash.fromCents(30)
}
fn failAdd() throws {
    let amt = cash.fromYuan("92233720368547758.07") + cash.fromCents(1)
    println(amt)
}
fn failSub() throws {
    let amt = cash.fromYuan("-92233720368547758.08") - cash.fromCents(1)
    println(amt)
}`)
	put(t, filepath.Join(root, "main_test.gofa"), `import std "money" as cash
test "checked money" {
    let value = total("19.90",3)
    assert value.formatYuan() == "60.00"
    assert value > cash.fromCents(5)
    assert (value - cash.fromCents(30)).toCents() == 5970
    expectThrow total("0.01",-1)
    expectThrow total("92233720368547758.07",2)
    expectThrow failAdd()
    expectThrow failSub()
}
test "short circuit" {
    let xs = [2,1,0]
    assert xs.any(x => 10 / x == 5)
    assert !xs.all(x => 10 / x == 4)
    assert (xs.find(x => 10 / x == 5) ?? 0) == 2
    assert xs.flatMap(x => [x,x]).sum() == 6
    assert xs.sum(x => x * 3) == 9
    let empty: List<int> = []
    assert empty.all(x => false)
    assert !empty.any(x => true)
    assert empty.sum() == 0
    assert empty.find(x => true) == nil
}`)
	runGenerated(t, runProject(t, root, true), nil)
}

func TestBeta7Optional(t *testing.T) {
	bin := compileBinary(t, `struct User {
    n: int
    fn get(i: int) -> int => self.n + i
    fn maybe() -> int? => nil
    fn show() { println(self.n) }
    fn fail() -> int throws { throw error("failed") }
}
fn panicIfCalled() -> int throws { throw error("unexpected call") }
fn sample(u: User?) -> int throws {
    if let user = u && let n = u?.get(user.n) && n > 2 {
        return n
    } else { return 0 }
}
fn main() throws {
    let a: User? = nil
    let b: User? = User { n: 2 }
    println(a?.get(panicIfCalled()) == nil, b?.maybe() == nil)
    a?.show()
    b?.show()
    println(sample(a),sample(b))
    println(a?.fail() == nil)
    b?.fail() catch err { println(err) }
}`)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || strings.ReplaceAll(string(out), "\r\n", "\n") != "true true\n2\n0 4\ntrue\nfailed\n" {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestBeta7Diagnostics(t *testing.T) {
	for src, want := range map[string]string{
		`fn f(a:int,b:int){} fn main(){ f(a:1,a:2) }`:                                     "repeated parameter",
		`fn f(a:int){} fn main(){ f(wrong:1) }`:                                           "unknown or repeated parameter",
		`fn f(a:int,b:int){} fn main(){ f(a:1,2) }`:                                       "positional argument",
		`import "strings" fn main(){ println(strings.TrimSpace(s:"x")) }`:                 "named arguments require",
		`struct A { x:int } struct B { x:int } fn main(){ let b=B{x:1} println(A{..b}) }`: "struct update",
		`fn main(){ let xs=["x"] println(xs.sum()) }`:                                     "numeric",
		`fn main(){ let xs=[1] println(xs.flatMap(x=>x)) }`:                               "List result",
		`fn main(){ let x:int?=1 if let a=x && let b=x {println(b)} else {println(a)} }`:  "unknown value",
		`import std "money" fn main() throws { println(money.fromCents(1) + 20) }`:        "cannot use int as money.Money in +",
		`import std "money" fn main() { println(money.fromCents(1) * 2) }`:                "unhandled error from operator*",
	} {
		if _, err := CompileStandalone(filepath.Join(t.TempDir(), "main.gofa"), strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %s got %v", src, want, err)
		}
	}
}
