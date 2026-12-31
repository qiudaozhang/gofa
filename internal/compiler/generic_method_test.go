package compiler

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestGenericMethodRuntime(t *testing.T) {
	runSnippet(t, `
struct Box<T> { value: T }
impl Box {
    fn get() -> T => self.value
    fn inferred<U>(x: U) => x
    fn choose<U>(first: T, second: U) -> U => second
    mut fn replace<U>(next: T, result: U) -> U {
        self.value = next
        return result
    }
}
fn main() {
    var b = Box<int> { value: 1 }
    println(b.inferred(b.choose(2, "ok")))
    println(b.replace<string>(3, "done"))
    println(b.get())
}`, "ok\ndone\n3\n")
}

func TestTransitiveMethod(t *testing.T) {
	d := t.TempDir()
	put(t, filepath.Join(d, "go.mod"), "module example.local/demo\n\ngo 1.23\n")
	put(t, filepath.Join(d, "orm/query.gofa"), `package orm
pub struct Query { pub n: int }
impl Query {
    pub fn limit(n: int) -> Query => Query { n: n }
    pub fn count() -> int => self.n
    pub fn page<T>(value: T) -> T => value
    pub fn selectPage<T>(page: int, size: int) -> List<T> throws {
        if page < 1 { throw error("bad page") }
        return []
    }
    fn privateValue() -> int => 1
}`)
	put(t, filepath.Join(d, "store/store.gofa"), `package store
import gofa "orm" as q
pub fn table() -> q.Query => q.Query { n: 0 }`)
	main := filepath.Join(d, "main.gofa")
	put(t, main, `import gofa "store"
import gofa "orm"
fn main() { println(store.table().limit(3).count()) }`)
	runProject(t, d, false)

	probe := []byte(`import gofa "store"
fn main() { store.table(). }`)
	var checker Checker
	members := memberNames(checker.CompleteAt(main, map[string][]byte{main: probe}, strings.LastIndex(string(probe), ".")+1))
	if members["page"].Detail != "fn page<T>(value: T) -> T" || members["privateValue"].Name != "" {
		t.Fatalf("unexpected completions: %v", members)
	}

	for _, imp := range []string{"", `import gofa "orm" as db`} {
		put(t, main, `import gofa "store"
`+imp+`
fn main() {
    println(store.table().limit(3).count())
    println(store.table().limit(4).page<string>("ok"))
    let rows = store.table().selectPage<int>(1, 10) catch err { [1] }
    println(rows.len())
}`)
		p := runProject(t, d, false)
		out := runGenerated(t, p, map[string]string{"main_test.go": `package main
import "testing"
func TestMainOutput(t *testing.T) { main() }`})
		if !strings.Contains(out, "3\nok\n0\n") {
			t.Fatal(out)
		}
	}
	put(t, main, "import gofa \"orm\"\nfn main() {}")
	p, err := NewProject(d, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Load(p.Target); err == nil || !strings.Contains(err.Error(), "imported and not used") {
		t.Fatalf("unused import: %v", err)
	}
	for expr, want := range map[string]string{"store.table().privateValue()": "unknown method", "store.table().limit(true)": "cannot use bool"} {
		put(t, main, "import gofa \"store\"\nfn main() { println("+expr+") }")
		p, err := NewProject(d, false)
		if err == nil {
			err = p.Load(p.Target)
		}
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", expr, err)
		}
	}
}

func TestGenericMethodDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"struct S { fn f<T>(x:T) -> T => x } fn main() { let g = S {}.f println(g(1)) }", "generic method"},
		{"pub interface I { fn id() -> int } struct S { pub fn id<T>() -> int => 1 } fn use<U: I>(v: U) -> int => v.id() fn main() { println(use(S {})) }", "missing method id"},
		{"struct S<T> { fn f<T>(v:T) -> T => v } fn main() {}", "duplicate type parameter"},
		{"interface I { fn f<T>(v:T) -> T }", "interface methods cannot"},
		{"struct S { fn f<T>(x:T) -> T => x } fn main() { println(S {}.f<int,string>(1)) }", "wrong type argument count"},
		{"struct S { fn f<T>() -> int => 1 } fn main() { println(S {}.f()) }", "cannot infer"},
		{"struct S { fn f<T: comparable>(v:T) -> T => v } fn main() { println(S {}.f([1])) }", "does not satisfy"},
		{"struct S { mut fn set<T>(v:T) {} } fn main() { let s = S {} s.set(1) }", "expected mutable target"},
		{"struct S { fn f<T>(a:T,b:T) -> T => a } fn main() { println(S {}.f(1,true)) }", "cannot use bool as int"},
		{"struct S { pub fn f<T>(x:T) -> T => x } pub fn gofaMethod1_S_f() -> () {} fn main() {}", "duplicate generated name"},
		{"struct S { fn f<T>(x:T) -> T => x } fn main() { println(S {}.f(x:1,x:2)) }", "repeated parameter"},
	} {
		src, want := tc.src, tc.want
		_, err := Compile("bad.gofa", strings.NewReader(src))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestGenericMethodOrder(t *testing.T) {
	runSnippet(t, `
struct S { n: int }
impl S {
    fn choose<T>(a: T, b: T) -> T { println(self.n) return a }
}
fn recv() -> S { println("recv") return S { n: 5 } }
fn mark(n: int) -> int { println(n) return n }
fn main() {
    println(recv().choose(b: mark(2), a: mark(1)))
    println(recv().choose(a: mark(3), b: 4))
}`, "recv\n2\n1\n5\n1\nrecv\n3\n5\n3\n")
}

func TestTransitiveGenericScope(t *testing.T) {
	d := t.TempDir()
	put(t, filepath.Join(d, "go.mod"), "module example.org/chain\n\ngo 1.23\n")
	put(t, filepath.Join(d, "lib/lib.gofa"), `package lib
pub struct T { pub n: int }
pub struct U { pub n: int }
pub struct Box<U> { pub value: U }
impl Box {
    pub fn pick<T>(x: T) -> T => x
    pub fn get() -> U => self.value
}
pub fn makeBox() -> Box<int> => Box<int> { value: 7 }`)
	put(t, filepath.Join(d, "middle/middle.gofa"), `package middle
import gofa "lib"
pub fn box() -> lib.Box<int> => lib.makeBox()`)
	put(t, filepath.Join(d, "main.gofa"), `import gofa "middle"
fn main() { println(middle.box().pick("yes"), middle.box().get()) }`)
	runProject(t, d, false)
}

func TestTransitiveSamePackageName(t *testing.T) {
	d := t.TempDir()
	put(t, filepath.Join(d, "go.mod"), "module example.org/chain\n\ngo 1.23\n")
	for _, name := range []string{"first", "second"} {
		put(t, filepath.Join(d, name, "lib/lib.gofa"), `package lib
pub struct Query { pub n: int }
impl Query {
    pub fn pick<T>(x: T) -> T { println("`+name+`") return x }
    pub fn count() -> int => self.n
}
pub fn create() -> Query => Query { n: 9 }`)
	}
	put(t, filepath.Join(d, "store/store.gofa"), `package store
import gofa "first/lib" as a
import gofa "second/lib" as b
pub fn first() -> a.Query => a.create()
pub fn second() -> b.Query => b.create()`)
	put(t, filepath.Join(d, "main.gofa"), `import gofa "store"
import gofa "first/lib" as lib
fn main() {
    let count = store.first().count
    println(count())
    println(store.second().pick("ok"))
}`)
	p := runProject(t, d, false)
	out := runGenerated(t, p, map[string]string{"main_test.go": `package main
import "testing"
func TestMethods(t *testing.T) { main() }`})
	if !strings.Contains(out, "9\nsecond\nok\n") {
		t.Fatal(out)
	}
}

func TestGenericOptionalAndTuple(t *testing.T) {
	runSnippet(t, `
struct Pair<A> { a: A }
impl Pair {
    fn both<B>(b: B) -> (A, B) => (self.a, b)
    fn echo<B>(b: B) -> B => b
}
fn mark() -> int { println("seen") return 3 }
fn main() {
    let pair = Pair<int> { a: 8 }
    let (a, b) = pair.both<string>("yes")
    println(a, b)
    let absent: Pair<int>? = nil
    let present: Pair<int>? = pair
    println(absent?.echo<int>(mark()) ?? 0)
    println(present?.echo(mark()) ?? 0)
}`, "8 yes\n0\nseen\n3\n")
}
