package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func completionLabels(t *testing.T, result any) map[string]int {
	t.Helper()
	labels := map[string]int{}
	for _, item := range result.([]object) {
		labels[item["label"].(string)] = item["kind"].(int)
	}
	return labels
}

func TestCompletionUsesCompilerBindings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "main.gofa")
	code := `struct Box {
    value: int
    fn read(other: int) -> int {
        let local = other
        return local
    }
}
fn helper(alpha: int, beta: int) -> int {
    let gamma = alpha
    return gamma
}
fn main() {
    let x = helper(1, 2)
    println(x)
}
`
	s := server{docs: map[string]document{file: {Text: code}}}
	offset := strings.Index(code, "return gamma")
	result, err := s.symbolRequest("textDocument/completion", file, params{
		TextDocument: document{URI: uriOf(file)},
		Position:     at(code, offset),
	})
	if err != nil {
		t.Fatal(err)
	}
	labels := completionLabels(t, result)
	for _, want := range []string{"alpha", "beta", "gamma", "helper", "Box", "main"} {
		if _, ok := labels[want]; !ok {
			t.Fatalf("completion missing %q: %v", want, labels)
		}
	}
	for _, unwanted := range []string{"other", "local", "read", "value", "x"} {
		if _, ok := labels[unwanted]; ok {
			t.Fatalf("completion leaked %q: %v", unwanted, labels)
		}
	}
	if labels["alpha"] != 6 || labels["helper"] != 3 {
		t.Fatalf("unexpected kinds: %v", labels)
	}

	offset = strings.Index(code, "return local")
	result, err = s.symbolRequest("textDocument/completion", file, params{
		TextDocument: document{URI: uriOf(file)},
		Position:     at(code, offset),
	})
	if err != nil {
		t.Fatal(err)
	}
	labels = completionLabels(t, result)
	for _, want := range []string{"other", "local", "Box"} {
		if _, ok := labels[want]; !ok {
			t.Fatalf("completion missing %q: %v", want, labels)
		}
	}
	for _, unwanted := range []string{"alpha", "beta", "gamma"} {
		if _, ok := labels[unwanted]; ok {
			t.Fatalf("completion leaked %q: %v", unwanted, labels)
		}
	}

	offset = strings.Index(code, "let x = ") + len("let x = ")
	result, err = s.symbolRequest("textDocument/completion", file, params{
		TextDocument: document{URI: uriOf(file)},
		Position:     at(code, offset),
	})
	if err != nil {
		t.Fatal(err)
	}
	labels = completionLabels(t, result)
	if _, ok := labels["helper"]; !ok {
		t.Fatalf("completion missing helper: %v", labels)
	}
	if _, ok := labels["x"]; ok {
		t.Fatalf("completion leaked initializing binding x: %v", labels)
	}
}

func TestCompletionQualifiedLocalPackageUsesBindings(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/complete\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(filepath.Join(root, "lib"), 0755); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(root, "lib", "lib.gofa")
	main := filepath.Join(root, "main.gofa")
	libCode := `package lib
pub struct Item {
    pub name: string
    pub fn label() -> string => self.name
}
pub fn make() -> Item => Item { name: "x" }
fn hidden() {}
`
	mainCode := `import gofa "lib"
fn main() {
    let item = lib.make()
    println(item.label())
}
`
	if err := os.WriteFile(lib, []byte(libCode), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, []byte(mainCode), 0600); err != nil {
		t.Fatal(err)
	}
	s := server{docs: map[string]document{
		lib:  {Text: libCode},
		main: {Text: mainCode},
	}}
	offset := strings.Index(mainCode, "lib.make") + len("lib.")
	result, err := s.symbolRequest("textDocument/completion", main, params{
		TextDocument: document{URI: uriOf(main)},
		Position:     at(mainCode, offset),
	})
	if err != nil {
		t.Fatal(err)
	}
	labels := completionLabels(t, result)
	for _, want := range []string{"Item", "make"} {
		if _, ok := labels[want]; !ok {
			t.Fatalf("completion missing %q: %v", want, labels)
		}
	}
	for _, unwanted := range []string{"name", "label", "hidden"} {
		if _, ok := labels[unwanted]; ok {
			t.Fatalf("completion leaked %q: %v", unwanted, labels)
		}
	}
}
