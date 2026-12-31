package lsp

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

func TestLintActions(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "main.gofa")
	code := "import \"strconv\" as conv\nfn main() { println(\"😀\") loop { break } discard conv.Atoi(\"x\") catch err { println(err) } defer discard conv.Atoi(\"x\") }"
	for path, data := range map[string]string{file: code, filepath.Join(root, "go.mod"): "module example.org/lint\n\ngo 1.23\n"} {
		if err := os.WriteFile(path, []byte(data), 0600); err != nil {
			t.Fatal(err)
		}
	}
	var out bytes.Buffer
	doc := document{URI: uriOf(file), Text: code, Version: 1}
	s := server{out: &out, docs: map[string]document{file: doc}}
	t.Setenv("GOFA_LINT", "")
	s.diagnose()
	if len(s.lintFixes[file]) != 0 {
		t.Fatal("lint enabled by default")
	}
	t.Setenv("GOFA_LINT", "1")
	s.diagnose()
	if len(s.lintFixes[file]) != 3 {
		t.Fatal(out.String())
	}
	var p params
	for d := range s.lintFixes[file] {
		if d.Code == "gofa.migrate-loop" && d.Range.Start.Character != 26 {
			t.Fatalf("%+v", d)
		}
		p.Context.Diagnostics = append(p.Context.Diagnostics, d)
	}
	if len(s.codeActions(file, p)) != 3 {
		t.Fatal("missing actions")
	}
	sort.Slice(p.Context.Diagnostics, func(i, j int) bool {
		return offsetAt(code, p.Context.Diagnostics[i].Range.Start) > offsetAt(code, p.Context.Diagnostics[j].Range.Start)
	})
	for _, action := range s.codeActions(file, p) {
		edit := action["edit"].(object)["changes"].(object)[doc.URI].([]object)[0]
		r := edit["range"].(span)
		code = code[:offsetAt(code, r.Start)] + edit["newText"].(string) + code[offsetAt(code, r.End):]
	}
	if !strings.Contains(code, "defer discard") || !strings.Contains(code, `import conv "strconv"`) {
		t.Fatal(code)
	}
	if err := s.checker.Check(file, map[string][]byte{file: []byte(code)}); err != nil || len(s.checker.Lints) != 0 {
		t.Fatalf("%v %v", err, s.checker.Lints)
	}
	doc.Version++
	s.docs[file] = doc
	if len(s.codeActions(file, p)) != 0 {
		t.Fatal("stale edits")
	}
}
