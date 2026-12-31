package compiler

import (
	"os"
	"strings"
	"testing"
)

func TestGoBoundaryNativePackage(t *testing.T) {
	root := t.TempDir()
	put(t, root+"/go.mod", `module example.org/boundary

go 1.23

require example.org/native v0.0.0
replace example.org/native => ./native
`)
	put(t, root+"/native/go.mod", "module example.org/native\n\ngo 1.23\n")
	put(t, root+"/native/native.go", `package native
import "errors"

type Count int64
type Node struct {
    ID int
    Next *Node
    Read func(*Node) (int, string, error)
}
var node = &Node{ID:7, Read:Read}
type Alias = error
type Other interface { Error() string }
func Generic[T any](v T) (T,error) {return v,nil}
func Aliased() (int, Alias) {return 7,errors.New("alias")}
func Ordinary() (int, Other) {return 8,errors.New("ordinary")}
func ErrorFirst() (error, int) {return errors.New("first"),9}
func Lookup(ok bool) *Node {
    if ok {return node}
    return nil
}
func Same(n *Node) bool {return n==node}
func Empty(v any) bool {return v==nil}
func TypedNil() any {return (*Node)(nil)}
func Nothing() any {return nil}
func RoundTrip(f func(*Node)*Node) bool {return f(nil)==nil && f(node)==node}
func Echo(n Count) Count {return n}
func Read(n *Node) (int,string,error) {
    if n==nil {return 3,"partial",errors.New("short")}
    return n.ID,"ok",nil
}
func (n *Node) Pair(p *Node) (int,string,error) {return Read(p)}
var Reader = Read
func Factory() func(*Node) (int,string,error) {return Read}
func Slice() []int {return nil}
func Table() map[string]int {return nil}
func PairNil() (*Node,[]int) {return nil,[]int{}}
func Partial() (*Node,[]int,error) {return node,nil,errors.New("partial")}
func Queue() chan int {return nil}
func None() func() int {return nil}
func Values(ok bool) (*Node,Count,error) {
    if !ok {return nil,1,errors.New("failed")}
    return nil,42,nil
}
func Sum(nums ...int) (int,error) {
    total:=0
    for _,n:=range nums {total+=n}
    return total,nil
}
type Problem struct{}
func (*Problem) Error() string {return "typed nil error"}
func TypedError() error {return (*Problem)(nil)}
func Check(xs []int) bool {return xs==nil}
func Verify(n *Node) error {
    if n==nil {return errors.New("missing")}
    return nil
}
`)
	put(t, root+"/main.gofa", `import "example.org/native" as n

fn echo(x: *n.Node?) -> *n.Node? => x
fn values(ok: bool) -> (*n.Node?, i64) throws {
    return n.Values(ok)
}
fn read() -> (int, string) throws {
    let f = n.Factory() ?? throw error("missing Go value")
    let (i, s) = f(nil)
    return (i, s)
}
fn main() throws {
    let empty = n.Lookup(false)
    let found = n.Lookup(true)
    println(empty == nil, nil != found, n.Same(found), n.Same(empty))
    println(n.Lookup(false)?.ID ?? 0, n.Lookup(true)?.Next?.ID ?? 9)
    if let x = n.Lookup(true) { println(n.Same(x)) }
    let node = found ?? throw error("missing node")
    println(match n.Lookup(false) { nil => "empty", Some(x) => "found" })
    let typed: any? = n.TypedNil()
    let absent: any? = n.Nothing()
    println(n.RoundTrip(x => x), n.RoundTrip(echo))
    if let payload = typed { println(typeAs<*n.Node>(payload) == nil) }
    println(n.Empty(typed), n.Empty(absent), n.Empty(empty), n.Empty(found))
    let xs = n.Slice()
    println(xs == nil, n.Check(xs), n.Slice() == nil)
    println(n.Table() == nil, n.Queue() == nil, n.None() == nil)
    let (left, right) = n.PairNil()
    let (partial, absentList, issue) = raw n.Partial()
    let (recovered, fallback) = n.Partial() catch err { (nil, right) }
    println(left == nil, right != nil, n.Same(partial), absentList == nil, issue != nil, recovered == nil, fallback != nil)
    let (missing, size) = values(true)
    let (other, one) = values(false) catch err { (nil, 1) }
    println(missing == nil, size, other == nil, one)
    let sum = n.Sum
    println(sum(1,2,3), sum(...[4,5]))
    n.TypedError() catch err { println(err) }
    let x: i64 = 17
    let count: i64 = n.Echo(x)
    println(count)
    let readNode = node.Read ?? throw error("missing reader")
    let (a, b) = readNode(found)
    let reader = n.Reader ?? throw error("missing reader")
    let (c, d) = reader(nil) catch err { (0, "caught") }
    let (i, s) = read() catch err { (1, "recovered") }
    println(a,b,c,d,i,s)
    let f = n.Read
    let (v, text, err) = raw f(empty)
    let (w, _, _) = raw node.Pair(nil)
    println(v, text, err != nil, w)
    fv, ft, fe := f(empty)
    mv, mt, me := node.Pair(nil)
    ptr, list, problemErr := n.Partial()
    println(fv, ft, fe != nil, mv, mt, me != nil, n.Same(ptr), list == nil, problemErr != nil)
    let pair = node.Pair
    pv, pt, pe := pair(nil)
    let (cv, ct) = pair(nil) catch err { (0, "handled") }
    println(pv, pt, pe != nil, cv, ct)
    _, genericErr := n.Generic(42)
    if genericErr != nil { throw genericErr! }
    av, ae := n.Aliased()
    ov, oe := n.Ordinary()
    firstErr, last := n.ErrorFirst()
    println(av, ae != nil, n.Aliased() catch err { 11 }, ov, oe != nil, firstErr != nil, last)
    let verify = n.Verify
    let problem = verify(nil) ?? throw error("missing Go value")
    println(problem.Error())
    verify(empty) catch err { println(err) }
}
`)
	p := runProject(t, root, false)
	data, err := os.ReadFile(root + "/main.gofa")
	if err != nil {
		t.Fatal(err)
	}
	src := string(data)
	var slots []string
	for _, l := range p.Lints(".") {
		if l.Code == "gofa.implicit-raw" || l.Code == "gofa.ignored-go-error" {
			slots = append(slots, src[l.Pos.Offset:l.Pos.Offset+l.Width])
		}
	}
	if strings.Join(slots, ",") != "fe,me,problemErr,pe,genericErr,ae" {
		t.Fatalf("Go error slots: %v", slots)
	}
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
    main()
    // Output:
    // true true true false
    // 0 9
    // true
    // empty
    // true true
    // true
    // false true true false
    // true true true
    // true true true
    // true true true true true true true
    // true 42 true 1
    // 6 9
    // typed nil error
    // 17
    // 7 ok 0 caught 1 recovered
    // 3 partial true 3
    // 3 partial true 3 partial true true true true
    // 3 partial true 0 handled
    // 7 true 11 8 true true 9
    // missing
    // missing
}
`})
}

func TestGoBoundaryDiagnostics(t *testing.T) {
	for _, tt := range []struct{ src, want string }{
		{`import "net/http" fn unsafe(w: http.ResponseWriter, r: *http.Request) {} fn main(){http.HandleFunc("/",unsafe)}`, "callback parameter 1 must be optional"},
		{`import "net/http" fn main() { let mux = http.NewServeMux() mux.Handler(nil) }`, "optional receiver requires"},
		{`import "net/http" fn main() { let mux: *http.ServeMux = http.NewServeMux() println(mux) }`, "cannot use"},
		{`import "net/http" fn main() { let mux: *http.ServeMux = nil println(mux) }`, "nil requires an optional type"},
		{`import "net/http" fn main() { println(http.DefaultClient.Timeout) }`, "optional receiver requires"},
		{`import "context" fn main() { let (ctx, cancel) = context.WithCancel(context.Background()) cancel() }`, "optional function cancel"},
		{`import "strings" fn main() { let xs = strings.SplitN("x", ",", 0) println(xs.len()) }`, "optional receiver requires"},
		{`import "strconv" fn main() { let parse = strconv.Atoi let n = parse("bad") println(n) }`, "gofa.unhandled-error"},
		{`import "strconv" fn main() { let (x, e) = raw strconv.Atoi(nil) }`, "cannot use nil as string"},
		{`import "strings" fn main() { let (x, e) = raw strings.Cut("abc", "a") }`, "raw requires matching Go results ending in error"},
		{`import "time" fn main() { let x: i32 = 1 time.Sleep(x) }`, "cannot use int32 as time.Duration"},
		{`import "strconv" fn main() { let x: int? = nil println(strconv.Itoa(x)) }`, "cannot use"},
	} {
		if _, err := Compile("boundary.gofa", strings.NewReader(tt.src)); err == nil || !strings.Contains(err.Error(), tt.want) {
			t.Errorf("%s: got %v, want %s", tt.src, err, tt.want)
		}
	}
}
