package compiler

import (
	"os/exec"
	"strings"
	"testing"
)

func TestTypeSubstituteIsStructural(t *testing.T) {
	sub := map[string]Type{"T": typeBasic("int")}
	cases := []struct {
		in, want string
	}{
		{"T", "int"},
		{"List<T>", "[]int"},
		{"Map<string, T?>", "map[string]__goraOption[int]"},
		{"T.Stringer", "T.Stringer"},
		{"Token", "Token"},
		{"Box<T>", "Box[int]"},
	}
	for _, tc := range cases {
		got := parseTestType(t, tc.in).Substitute(sub).String()
		if got != tc.want {
			t.Errorf("substitute %s = %s, want %s", tc.in, got, tc.want)
		}
	}
}

func TestTypeInferenceIsStructural(t *testing.T) {
	pattern := parseTestType(t, "Map<string, List<T?>>")
	actual := parseTestType(t, "Map<string, List<int?>>")
	b := bindings{"T": Type{}}
	b.infer(pattern, actual)
	if b["T"].String() != "int" {
		t.Fatalf("inferred %q, want int", b["T"].String())
	}

	fn := parseTestType(t, "fn(List<T>) -> T")
	actualFn := parseTestType(t, "fn(List<string>) -> string")
	b = bindings{"T": Type{}}
	b.infer(fn, actualFn)
	if b["T"].String() != "string" {
		t.Fatalf("inferred function parameter %q, want string", b["T"].String())
	}
}

func TestGenericParameterDoesNotRewriteQualifiedType(t *testing.T) {
	src := `
import "fmt" as T
struct Label {
    text: string
    pub fn String() -> string => self.text
}
fn show<U>(value: U, text: T.Stringer) -> string {
    return text.String()
}
fn main() {
    let label = Label { text: "ok" }
    println(show<int>(7, label))
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "ok" {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestCrossPackageStructFieldTypeIsQualified(t *testing.T) {
	root := t.TempDir()
	put(t, root+"/go.mod", "module example.org/nested\n\ngo 1.23\n")
	put(t, root+"/model/model.gora", `package model
pub struct Item { pub name: string }
pub struct Container { pub item: Item }
pub fn make(name: string) -> Container => Container { item: Item { name: name } }
`)
	put(t, root+"/main.gora", `import gora "model"
fn main() {
    let c = model.make("nested")
    println(c.item.name)
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // nested
}
`})
}

// parseTestType parses a single type through the regular Gora type parser.
func parseTestType(t *testing.T, text string) Type {
	t.Helper()
	prog, err := parseUnit("type.gora", strings.NewReader("fn f(x: "+text+") {}"))
	if err != nil {
		t.Fatalf("parse %s: %v", text, err)
	}
	return prog.funcs[0].params[0].typ
}
