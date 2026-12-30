package lsp

import (
	"bufio"
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestComplexGoConstraintDiagnosticRange(t *testing.T) {
	root := t.TempDir()
	code := "import \"slices\"\nfn main() { let xs = [true] slices.Sort<List<bool>, bool>(xs) }\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/lspconstraint\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "main.gofa")
	if err := os.WriteFile(file, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := server{out: &out, docs: map[string]document{}}
	doc := document{URI: uriOf(file), Text: code, Version: 1}
	if _, err := s.handle("textDocument/didOpen", params{TextDocument: doc}); err != nil {
		t.Fatal(err)
	}
	diag := readPublished(t, bufio.NewReader(&out), out.String())
	if len(diag.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %s", diag.Raw)
	}
	d := diag.Diagnostics[0]
	if d.Code != "gofa.semantic-error" || !strings.Contains(d.Message, "does not satisfy cmp.Ordered") || !strings.Contains(d.Message, "~int | ~int8") {
		t.Fatalf("diagnostic = %+v", d)
	}
	wantCol := strings.Index(strings.Split(code, "\n")[1], "bool>(xs)")
	if d.Range != (span{position{1, wantCol}, position{1, wantCol + 4}}) {
		t.Fatalf("range = %+v, want offending bool type argument at column %d", d.Range, wantCol)
	}
}
