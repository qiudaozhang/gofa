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
			put(t, filepath.Join(root, "a.gora"), tc.first)
			put(t, filepath.Join(root, "b.gora"), tc.second)
			p, err := NewProject(root, false)
			if err != nil {
				t.Fatal(err)
			}
			err = p.Load(".")
			if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "b.gora") {
				t.Fatalf("got %v, want %q located in b.gora", err, tc.want)
			}
		})
	}
}

func TestCompileUnitDoesNotMutateResolver(t *testing.T) {
	root := t.TempDir()
	resolver := newResolver(root)
	prog, err := parse("main.gora", strings.NewReader("fn main() { println(1) }"))
	if err != nil {
		t.Fatal(err)
	}
	prog.name = "main"
	compiled, err := compileUnit(filepath.Join(root, "main.gora"), prog, "example.org/app", resolver)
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
	put(t, filepath.Join(root, "model/model.gora"), `package model
pub interface Named {
    fn display() -> string
}
pub fn show(item: Named) -> string {
    return item.display()
}
`)
	put(t, filepath.Join(root, "main.gora"), `import gora "model"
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
