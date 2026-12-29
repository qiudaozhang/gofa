package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type runnableDoc struct {
	file, code, expected string
	line                 int
}

func extractRunnableDocs(t *testing.T, path string) []runnableDoc {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(data), "\n")
	var out []runnableDoc
	for i := 0; i < len(lines); i++ {
		if lines[i] != "```gofa runnable" {
			continue
		}
		block := runnableDoc{file: path, line: i + 1}
		i++
		var code []string
		for ; i < len(lines) && lines[i] != "```"; i++ {
			code = append(code, lines[i])
		}
		if i >= len(lines) {
			t.Fatalf("%s:%d: unterminated runnable block", path, block.line)
		}
		block.code = strings.Join(code, "\n") + "\n"
		for i++; i < len(lines) && strings.TrimSpace(lines[i]) == ""; i++ {
		}
		if i < len(lines) && lines[i] == "```text runnable-output" {
			i++
			var expected []string
			for ; i < len(lines) && lines[i] != "```"; i++ {
				expected = append(expected, lines[i])
			}
			if i >= len(lines) {
				t.Fatalf("%s:%d: unterminated expected output block", path, block.line)
			}
			block.expected = strings.Join(expected, "\n") + "\n"
		}
		out = append(out, block)
	}
	return out
}

func TestDocumentedRunnableExamples(t *testing.T) {
	files, err := filepath.Glob("../../docs/*.md")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	count := 0
	for _, path := range files {
		for _, block := range extractRunnableDocs(t, path) {
			count++
			name := filepath.Base(path) + ":" + itoaTest(block.line)
			t.Run(name, func(t *testing.T) {
				bin := compileStandaloneBinary(t, block.code)
				cmd := exec.Command(bin)
				cmd.Dir = t.TempDir()
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("%v\n%s\nsource:\n%s", err, out, block.code)
				}
				if string(out) != block.expected {
					t.Fatalf("output = %q, want %q\nsource:\n%s", out, block.expected, block.code)
				}
			})
		}
	}
	if count < 8 {
		t.Fatalf("expected runnable examples in docs, found %d", count)
	}
}

func itoaTest(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [20]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}
