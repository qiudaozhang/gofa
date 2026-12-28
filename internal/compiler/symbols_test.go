package compiler

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCollectSymbolsRejectsCrossFileDuplicates(t *testing.T) {
	cases := []struct {
		name, first, second, want string
	}{
		{
			"function",
			"package lib\nfn helper() {}",
			"package lib\nfn helper() {}",
			"duplicate function helper",
		},
		{
			"struct",
			"package lib\nstruct Item { value: int }",
			"package lib\nstruct Item { value: int }",
			"duplicate struct Item",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root := t.TempDir()
			put(t, filepath.Join(root, "go.mod"), "module example.org/dup\n\ngo 1.23\n")
			put(t, filepath.Join(root, "a.gofa"), tc.first)
			put(t, filepath.Join(root, "b.gofa"), tc.second)
			p, err := NewProject(root, false)
			if err != nil {
				t.Fatal(err)
			}
			err = p.Load(".")
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "b.gofa") {
				t.Fatalf("got %v, want %q located in b.gofa", err, tc.want)
			}
		})
	}
}

func TestSymbolNamespaceCollisions(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{
			"struct and enum",
			`struct Item { value: int } enum Item { A } fn main() {}`,
			"duplicate type Item",
		},
		{
			"enum and interface",
			`enum Item { A } interface Item { fn use() -> int } fn main() {}`,
			"duplicate type Item",
		},
		{
			"function and struct generated name",
			`pub fn item() -> int => 1 struct Item { value: int } fn main() {}`,
			"duplicate package name Item",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile("check.gofa", strings.NewReader(tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestCrossPackageEnums(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/states\n\ngo 1.23\n")
	put(t, filepath.Join(root, "model/model.gofa"), `package model
pub struct Item {
    pub name: string
}
pub enum State {
    Idle
    Busy(item: Item, count: int)
}
pub fn start(name: string) -> State => State.Busy(Item { name: name }, 1)
pub fn describe(s: State) -> string {
    return match s {
        State.Idle => "idle",
        State.Busy(item, n) => "${item.name}:${n}",
    }
}
`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "model" as m
fn label(s: m.State) -> string {
    return match s {
        m.State.Idle => "idle",
        m.State.Busy(item, n) if n > 1 => "many ${item.name}",
        m.State.Busy(item, n) => "${item.name}:${n}",
    }
}
fn main() {
    let a = m.State.Idle
    let b = m.State.Busy(m.Item { name: "job" }, 2)
    let c = m.start("go")
    println(label(a), label(b), label(c), m.describe(c))
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // idle many job go:1 go:1
}
`})
}

func TestCrossPackageEnumDiagnostics(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/enumcheck\n\ngo 1.23\n")
	put(t, filepath.Join(root, "model/model.gofa"), `package model
pub enum State {
    Idle
    Busy(name: string)
}
`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "model" as m
fn main() {
    let s = m.State.Idle
    let x = match s {
        m.State.Idle => 1,
    }
    println(x)
}
`)
	p, err := NewProject(root, false)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Load(".")
	if err == nil || !strings.Contains(err.Error(), "non-exhaustive match: missing m.State.Busy") {
		t.Fatalf("got %v, want missing imported enum variant", err)
	}
	put(t, filepath.Join(root, "main.gofa"), `import gofa "model" as m
fn main() {
    let s = m.State.Busy()
    println(s)
}
`)
	p, err = NewProject(root, false)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Load(".")
	if err == nil || !strings.Contains(err.Error(), "m.State.Busy requires 1 values") {
		t.Fatalf("got %v, want imported enum arity diagnostic", err)
	}
}

func TestCompileUnitDoesNotMutateResolver(t *testing.T) {
	root := t.TempDir()
	resolver := newResolver(root)
	prog, err := parse("main.gofa", strings.NewReader("fn main() { println(1) }"))
	if err != nil {
		t.Fatal(err)
	}
	prog.name = "main"
	compiled, err := compileUnit(filepath.Join(root, "main.gofa"), prog, "example.org/app", resolver)
	if err != nil {
		t.Fatal(err)
	}
	if resolver.exported("example.org/app") != nil {
		t.Fatal("compileUnit registered package as a side effect")
	}
	if len(compiled.source) == 0 {
		t.Fatal("compiled package has no source")
	}
	resolver.register(compiled)
	if resolver.exported("example.org/app") != compiled {
		t.Fatal("register did not store compiled package")
	}
}

func TestCrossPackageInterfaceSignature(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/shapes\n\ngo 1.23\n")
	put(t, filepath.Join(root, "model/model.gofa"), `package model
pub interface Named {
    fn display() -> string
}
pub fn show(item: Named) -> string {
    return item.display()
}
`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "model"
struct User {
    name: string
    pub fn display() -> string => self.name
}
fn main() {
    println(model.show(User { name: "Ada" }))
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // Ada
}
`})
}
