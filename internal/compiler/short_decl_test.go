package compiler

import (
	"strings"
	"testing"
)

func TestShortDeclaration(t *testing.T) {
	runSnippet(t, `
import "strconv"
fn pair() -> (int, int) => (7, 8)
fn update(mut x: int) {
    x, next := x + 1, x
    x += next
}
fn main() {
    x := 1
    x, y := pair()
    println(x, y)
    if true {
        x := x + 2
        x += 1
        println(x)
    }
    update(mut x)
    println(x)
    _, n := pair()
    println(n)
    值, err := raw strconv.Atoi("42")
    println(值, err == nil)
}`, "7 8\n10\n15\n8\n42 true\n")
}

func TestShortReceive(t *testing.T) {
	runSnippet(t, `
fn main() {
    ch := channel<int>(3)
    ch <- 2
    ch <- 4
    ch <- 6
    v := <-ch
    println(v)
    v, ok := <-ch
    println(v, ok)
    select {
        case n := <-ch => { n += 1 println(n) }
    }
}`, "2\n4 true\n7\n")
}

func TestShortDeclarationErrors(t *testing.T) {
	for _, tc := range []struct{ body, want string }{
		{"x := 1; x := 2", "no new variables"},
		{"_ := 1", "no new variables"},
		{"_, _ := 1, 2", "no new variables"},
		{"a, a := 1, 2", "repeated name"},
		{"let x = 1; x, y := 2, 3", "immutable x"},
		{"x := 1; x, y := true, 3", "cannot use bool as int"},
		{"a, b := 1", "expected multi-result"},
		{"x := x + 1", "unknown"},
	} {
		_, err := Compile("bad.gofa", strings.NewReader("fn main() { "+tc.body+" }"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: %v", tc.body, err)
		}
	}
}

func TestShortDeclarationContext(t *testing.T) {
	runSnippet(t, `
fn main() {
    var n: i64 = 1
    n, first := 2, n
    var item: int? = 5
    item, old := nil, item
    values := {"x": 7}
    x := 0
    x, found := values.getEntry("x")
    println(n, first, item ?? 0, old ?? 0, x, found)
}`, "2 1 0 5 7 true\n")
}

func TestShortFormat(t *testing.T) {
	src := "fn main() {\nx /* bind */ := 1\nx, y := 2, x\nprintln(x, y)\n}\n"
	got, err := Format("main.gofa", []byte(src))
	if err != nil || !strings.Contains(string(got), "    x /* bind */ := 1\n    x, y := 2, x") {
		t.Fatalf("%s %v", got, err)
	}
}
