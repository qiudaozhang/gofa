package lsp

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestVendorRefreshKeepsOverlay(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root := t.TempDir()
	write := func(rel, src string) string {
		file := filepath.Join(root, rel)
		if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
		return file
	}
	write("go.mod", "module example.org/app\ngo 1.23\nrequire example.org/lib v1.0.0\n")
	manifest := "# example.org/lib v1.0.0\n## explicit; go 1.23\nexample.org/lib\n"
	write("vendor/modules.txt", manifest)
	const dep = "vendor/example.org/lib/lib.go"
	write(dep, "package lib\nfunc Value() int {return 1}")
	file := write("main.gofa", "fn main() { println(broken()) }")
	doc := document{uriOf(file), "import \"example.org/lib\"\nfn main() { println(lib.Value()) }", 7}
	var out bytes.Buffer
	s := server{out: &out, docs: map[string]document{file: doc}}
	refresh := func(want string) {
		t.Helper()
		out.Reset()
		if _, err := s.handle("workspace/didChangeWatchedFiles", params{}); err != nil {
			t.Fatal(err)
		}
		if s.docs[file] != doc || !strings.Contains(out.String(), want) {
			t.Fatalf("expected %q: %s", want, out.String())
		}
	}
	refresh(`"diagnostics":[]`)
	write(dep, "package lib\nfunc Other() int {return 2}")
	refresh("lib.Value")
	members := s.checker.GoMembers(file, "example.org/lib")
	if members["Other"] == "" || members["Value"] != "" {
		t.Fatal(members)
	}
	write("vendor/modules.txt", "")
	refresh("gofa.import-unresolved")
	write("vendor/modules.txt", manifest)
	write(dep, "package lib\nfunc Value() int {return 3}")
	refresh(`"diagnostics":[]`)
}
