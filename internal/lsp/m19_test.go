package lsp

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCrossModuleGofaDiagnosticsDefinitionAndRefresh(t *testing.T) {
	t.Setenv("GOWORK", "")
	root := t.TempDir()
	write := func(rel, src string) string {
		file := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	write("go.work", "go 1.23\n\nuse (\n\t./app\n\t./lib\n)\n")
	write("app/go.mod", "module example.org/wsapp\n\ngo 1.23\n")
	write("lib/go.mod", "module example.org/wslib\n\ngo 1.23\n")
	write("lib/util/util.gofa", "package util\npub fn Value() -> int => 1\n")
	code := "import gofa \"example.org/wslib/util\"\nfn main() {\n    println(util.Value() + 1)\n}\n"
	mainFile := write("app/main.gofa", code)
	doc := document{URI: uriOf(mainFile), Text: code, Version: 1}
	var out bytes.Buffer
	s := server{out: &out, docs: map[string]document{mainFile: doc}}
	if _, err := s.handle("textDocument/didOpen", params{TextDocument: doc}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"diagnostics":[]`) {
		t.Fatalf("initial cross-module check failed: %s", out.String())
	}
	// Definition navigation follows the imported Gofa source.
	offset := strings.Index(code, "Value")
	pos := at(code, offset)
	reply, err := s.symbolRequest("textDocument/definition", mainFile, params{Position: pos})
	if err != nil {
		t.Fatal(err)
	}
	got := reply.(map[string]any)
	uri, _ := got["uri"].(string)
	if !strings.HasSuffix(uri, "/lib/util/util.gofa") {
		t.Fatalf("cross-module definition = %#v", reply)
	}
	// Editing the companion module invalidates diagnostics without reopening
	// the application document.
	out.Reset()
	write("lib/util/util.gofa", "package util\npub fn Value() -> string => \"bad\"\n")
	if _, err := s.handle("workspace/didChangeWatchedFiles", params{}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out.String(), `"diagnostics":[]`) || !strings.Contains(out.String(), "gofa.semantic-error") {
		t.Fatalf("companion module change did not refresh diagnostics: %s", out.String())
	}
	out.Reset()
	write("lib/util/util.gofa", "package util\npub fn Value() -> int => 2\n")
	if _, err := s.handle("workspace/didChangeWatchedFiles", params{}); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out.String(), `"diagnostics":[]`) {
		t.Fatalf("fixed companion module did not clear diagnostics: %s", out.String())
	}
}

func TestWorkspaceRenameFromDependency(t *testing.T) {
	t.Setenv("GOWORK", "")
	root := t.TempDir()
	write := func(rel, code string) string {
		file := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	write("go.work", "go 1.23\nuse (\n ./app\n ./lib\n)\n")
	write("app/go.mod", "module example.org/app\n\ngo 1.23\n")
	write("lib/go.mod", "module example.org/lib\n\ngo 1.23\n")
	lib := write("lib/lib.gofa", "package lib\npub fn value() -> int => 1\n")
	app := write("app/main.gofa", "import gofa \"example.org/lib\"\nfn main(){println(lib.value())}\n")
	s := server{}
	reply, err := s.symbolRequest("textDocument/rename", lib, params{Position: position{1, 8}, NewName: "answer"})
	if err != nil {
		t.Fatal(err)
	}
	changes := reply.(object)["changes"].(map[string][]object)
	if len(changes[uriOf(app)]) != 1 || len(changes[uriOf(lib)]) != 1 {
		t.Fatalf("partial workspace rename: %v", changes)
	}
}
