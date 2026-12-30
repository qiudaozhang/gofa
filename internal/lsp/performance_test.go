package lsp

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestDiagnosticBatchRetainsIndependentScripts(t *testing.T) {
	root := t.TempDir()
	var out bytes.Buffer
	s := server{out: &out, docs: map[string]document{}}
	for i := 0; i < 2; i++ {
		file := filepath.Join(root, fmt.Sprintf("main%d.gofa", i))
		if err := os.WriteFile(file, []byte("fn main() {}"), 0600); err != nil {
			t.Fatal(err)
		}
		s.docs[file] = document{URI: uriOf(file), Text: fmt.Sprintf("fn main() { missing%d() }", i), Version: i + 1}
	}
	s.diagnose()
	r := bufio.NewReader(&out)
	seen := map[string]bool{}
	for i := 0; i < 2; i++ {
		d := readPublished(t, r, out.String())
		if len(d.Diagnostics) != 1 || !strings.Contains(d.Diagnostics[0].Message, fmt.Sprintf("missing%d", d.Version-1)) {
			t.Fatal(string(d.Raw))
		}
		seen[d.URI] = true
	}
	if len(seen) != 2 {
		t.Fatal(seen)
	}
}

func BenchmarkDiagnostics(b *testing.B) {
	dir := b.TempDir()
	s := server{out: io.Discard, docs: map[string]document{}}
	for i := 0; i < 8; i++ {
		file := filepath.Join(dir, fmt.Sprintf("part%d.gofa", i))
		var src strings.Builder
		src.WriteString("package suite\n")
		for j := 0; j < 16; j++ {
			fmt.Fprintf(&src, "fn calc%d_%d(x: int) -> int { let y = x + 1000 return y*y + x }\n", i, j)
		}
		s.docs[file] = document{URI: uriOf(file), Version: 1, Text: src.String()}
	}
	file := filepath.Join(dir, "part0.gofa")
	doc := s.docs[file]
	s.diagnose()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		s.docs[file] = document{URI: doc.URI, Version: i + 2, Text: strings.Replace(doc.Text, "1000", fmt.Sprint(i+1001), 1)}
		s.diagnose()
	}
}
