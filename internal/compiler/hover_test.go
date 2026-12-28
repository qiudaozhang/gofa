package compiler

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestHoverTypeInfo(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module demo.local/hover\n\ngo 1.23\n")
	src := `struct Task {
    title: string
    count: int
    fn label() -> string => self.title
}
fn maybe() -> List<string>? => ["a"]
fn main() {
    let task = Task { title: "x", count: 1 }
    let names = maybe() ?? []
    let first = names.get(0)
    println(task.title, task.count, task.label(), first ?? "none")
}
`
	file := filepath.Join(root, "main.gofa")
	put(t, file, src)
	c := &Checker{}
	overlay := map[string][]byte{file: []byte(src)}
	cases := []struct {
		needle, want string
	}{
		{`task.title`, "type: string"},
		{`task.count`, "type: int"},
		{`task.label()`, "type: string"},
		{`names.get(0)`, "type: string?"},
		{`first ??`, "type: string"},
	}
	for _, tc := range cases {
		offset := strings.Index(src, tc.needle)
		if offset < 0 {
			t.Fatalf("missing needle %q", tc.needle)
		}
		// For selector needles prefer the member token after the dot.
		if i := strings.LastIndex(tc.needle, "."); i >= 0 {
			offset += i + 1
		} else if tc.needle == "first ??" {
			offset += len("first")
		}
		if got := c.Hover(file, overlay, offset); !strings.Contains(got, tc.want) {
			t.Errorf("hover at %q = %q, want %q", tc.needle, got, tc.want)
		}
	}
}

func TestCheckerReusesPackageCacheAndInvalidatesDependencies(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module demo.local/cache\n\ngo 1.23\n")
	model := filepath.Join(root, "model", "model.gofa")
	mainFile := filepath.Join(root, "main.gofa")
	modelSrc := "package model\npub fn value() -> int => 1\n"
	mainSrc := "import gofa \"model\"\nfn main() {\n    println(model.value())\n}\n"
	put(t, model, modelSrc)
	put(t, mainFile, mainSrc)
	c := &Checker{}
	overlay := map[string][]byte{model: []byte(modelSrc), mainFile: []byte(mainSrc)}
	if err := c.Check(mainFile, overlay); err != nil {
		t.Fatal(err)
	}
	modelEntry := func() *compiledPackage {
		for _, e := range c.resolver.cache {
			if e.pkg != nil && strings.HasSuffix(e.pkg.path, "/model") {
				return e.pkg
			}
		}
		return nil
	}
	first := modelEntry()
	if first == nil {
		t.Fatal("model package was not cached")
	}
	mainChanged := strings.Replace(mainSrc, "println(model.value())", "let n: int = model.value()\n    println(n)", 1)
	overlay[mainFile] = []byte(mainChanged)
	if err := c.Check(mainFile, overlay); err != nil {
		t.Fatal(err)
	}
	if second := modelEntry(); second != first {
		t.Fatal("unchanged dependency package was recompiled instead of reused")
	}
	modelChanged := "package model\npub fn value() -> string => \"one\"\n"
	overlay[model] = []byte(modelChanged)
	err := c.Check(mainFile, overlay)
	if err == nil || !strings.Contains(err.Error(), "cannot use string as int") {
		t.Fatalf("expected dependency type change to invalidate importer, got %v", err)
	}
}

func TestHoverIndependentCommand(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module demo.local/script\n\ngo 1.23\n")
	dir := filepath.Join(root, "scripts")
	if err := os.MkdirAll(dir, 0755); err != nil {
		t.Fatal(err)
	}
	a := "fn main() {\n    let value = [1, 2]\n    println(value)\n}\n"
	b := "fn main() {\n    println(2)\n}\n"
	put(t, filepath.Join(dir, "a.gofa"), a)
	put(t, filepath.Join(dir, "b.gofa"), b)
	file := filepath.Join(dir, "a.gofa")
	c := &Checker{}
	overlay := map[string][]byte{file: []byte(a)}
	offset := strings.Index(a, "value)") + 1
	if got := c.Hover(file, overlay, offset); !strings.Contains(got, "List<int>") {
		t.Fatalf("hover = %q", got)
	}
}
