package lsp

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDocumentSymbolsUseBindings(t *testing.T) {
	file := filepath.Join(t.TempDir(), "main.gofa")
	code := `interface Show {
    fn label() -> string
}
struct Box {
    pub value: int
    fn label() -> string => "box"
}
enum Color { Red Blue }
fn main() {
    let hidden = 1
    println(hidden)
}
`
	s := server{docs: map[string]document{file: {Text: code}}}
	reply, err := s.symbolRequest("textDocument/documentSymbol", file, params{TextDocument: document{URI: uriOf(file)}})
	if err != nil {
		t.Fatal(err)
	}
	list := reply.([]object)
	type item struct {
		name string
		kind int
		line int
	}
	got := map[item]bool{}
	for _, entry := range list {
		loc := entry["location"].(object)
		if loc["uri"] != uriOf(file) {
			t.Fatalf("uri = %v", loc["uri"])
		}
		got[item{entry["name"].(string), entry["kind"].(int), loc["range"].(span).Start.Line}] = true
	}
	want := []item{
		{"Show", 11, 0},
		{"label", 6, 1},
		{"Box", 23, 3},
		{"value", 8, 4},
		{"label", 6, 5},
		{"Color", 10, 7},
		{"main", 12, 8},
	}
	if len(list) != len(want) {
		t.Fatalf("symbols = %v", list)
	}
	for _, entry := range want {
		if !got[entry] {
			t.Fatalf("missing %+v in %v", entry, list)
		}
	}
	if got[item{"hidden", 13, 9}] {
		t.Fatalf("local binding included: %v", list)
	}
}

func TestWorkspaceSymbolsAcrossPackages(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/symbols\n\ngo 1.23\n"), 0600); err != nil {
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
	reply, err := s.symbolRequest("workspace/symbol", main, params{Query: ""})
	if err != nil {
		t.Fatal(err)
	}
	list := reply.([]object)
	want := map[string]string{
		"Item":  uriOf(lib),
		"name":  uriOf(lib),
		"label": uriOf(lib),
		"make":  uriOf(lib),
		"main":  uriOf(main),
	}
	if len(list) != len(want) {
		t.Fatalf("symbols = %v", list)
	}
	for _, entry := range list {
		name := entry["name"].(string)
		uri := entry["location"].(object)["uri"]
		if want[name] != uri {
			t.Fatalf("symbol %q = %v, want %v", name, uri, want[name])
		}
	}
	for _, entry := range list {
		if entry["name"] == "item" {
			t.Fatal("local binding indexed")
		}
	}
	reply, err = s.symbolRequest("workspace/symbol", main, params{Query: "LAB"})
	if err != nil {
		t.Fatal(err)
	}
	filtered := reply.([]object)
	if len(filtered) != 1 || filtered[0]["name"] != "label" {
		t.Fatalf("filtered symbols = %v", filtered)
	}
}

func TestIncompleteDocumentSymbolsFallback(t *testing.T) {
	file := filepath.Join(t.TempDir(), "main.gofa")
	code := "fn unfinished("
	s := server{docs: map[string]document{file: {Text: code}}}
	reply, err := s.symbolRequest("textDocument/documentSymbol", file, params{TextDocument: document{URI: uriOf(file)}})
	if err != nil {
		t.Fatal(err)
	}
	list := reply.([]object)
	if len(list) != 1 || list[0]["name"] != "unfinished" || list[0]["kind"] != 12 {
		t.Fatalf("symbols = %v", list)
	}
}
