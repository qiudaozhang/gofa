package compiler

import (
	"go/ast"
	goparser "go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestMappedSourceLineDirectives(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "main.gofa")
	src := "fn boom(index: int) -> int {\n    let values: List<int> = [1, 2, 3]\n    return values[index]\n}\nfn main() {\n    println(boom(5))\n}\n"
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := CompileStandalone(file, strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	clean := string(p.Files["main.go"])
	mapped := string(p.MappedFiles["main.go"])
	if strings.Contains(clean, "//line ") {
		t.Fatalf("clean generated Go contains line directives:\n%s", clean)
	}
	for _, want := range []string{"//line " + file + ":1:", "//line " + file + ":3:", "//line " + file + ":6:"} {
		if !strings.Contains(mapped, want) {
			t.Fatalf("mapped generated Go missing %q:\n%s", want, mapped)
		}
	}
	// Relative paths are made absolute in mapped output while clean output
	// stays free of local paths.
	if strings.Contains(clean, root) {
		t.Fatalf("clean generated Go leaks local path:\n%s", clean)
	}
	cleanDir, mappedDir := t.TempDir(), t.TempDir()
	if err := p.Write(cleanDir); err != nil {
		t.Fatal(err)
	}
	if err := p.WriteMapped(mappedDir); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(cleanDir, "main.go")); strings.Contains(string(got), "//line ") {
		t.Fatalf("Write included line directives")
	}
	if got, _ := os.ReadFile(filepath.Join(mappedDir, "main.go")); !strings.Contains(string(got), "//line "+file+":3:") {
		t.Fatalf("WriteMapped missing line directive:\n%s", got)
	}
}

func TestRuntimePanicMapsToGofaSource(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "main.gofa")
	src := "fn boom(index: int) -> int {\n    let values: List<int> = [1, 2, 3]\n    return values[index]\n}\nfn main() {\n    println(boom(5))\n}\n"
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	p, err := CompileStandalone(file, strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := p.WriteMapped(dir); err != nil {
		t.Fatal(err)
	}
	bin := testExe(t.TempDir(), "app")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = dir
	cmd.Env = withEnv(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build: %v: %s", err, out)
	}
	// Run from an unrelated directory: the absolute mapped path still resolves.
	run := exec.Command(bin)
	run.Dir = t.TempDir()
	out, err := run.CombinedOutput()
	if err == nil {
		t.Fatalf("expected panic, got %q", out)
	}
	text := string(out)
	if !containsSourceLocation(text, file, 3) || !containsSourceLocation(text, file, 6) {
		t.Fatalf("stack does not name Gofa source %s:\n%s", file, text)
	}
	if strings.Contains(text, "gofa.go") {
		t.Fatalf("stack leaked generated file:\n%s", text)
	}
}

func TestDiagnosticExtentAndHint(t *testing.T) {
	for _, tc := range []struct {
		line string
		col  int
		want int
	}{
		{"fn main() { println(missingValue) }", strings.Index("fn main() { println(missingValue) }", "missingValue") + 1, len("missingValue")},
		{"  let x = \"你好\"", 11, 4},
		{"  x + y", 3, 1},
		{"  \"unterminated", 3, len("\"unterminated")},
		{"  _x9", 3, 3},
	} {
		if got := Extent(tc.line, tc.col); got != tc.want {
			t.Errorf("Extent(%q, %d) = %d, want %d", tc.line, tc.col, got, tc.want)
		}
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "main.gofa")
	src := "fn risky() throws {}\nfn main() { risky() }\n"
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Compile(file, strings.NewReader(src))
	if err == nil {
		t.Fatal("expected diagnostic")
	}
	explained := Explain(err)
	if !strings.Contains(explained, "error: unhandled error") || !strings.Contains(explained, strings.Repeat("^", len("risky"))) || !strings.Contains(explained, "提示：") || strings.Contains(explained, "gofa.unhandled-error") {
		t.Fatalf("unexpected explanation:\n%s", explained)
	}
}

func TestIfExpressionConditionSourceLine(t *testing.T) {
	file := filepath.Join(t.TempDir(), "main.gofa")
	src := "fn main() {\n    try := if true { answer() } else { 0 }\n    println(try)\n}\nfn answer() -> int => 1\n"
	p, err := CompileStandalone(file, strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	mapped := p.MappedFiles["main.go"]
	fs := token.NewFileSet()
	tree, err := goparser.ParseFile(fs, "main.go", mapped, goparser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	found := false
	ast.Inspect(tree, func(node ast.Node) bool {
		if assign, ok := node.(*ast.AssignStmt); ok && fs.Position(assign.Pos()).Line != 2 {
			t.Fatalf("branch assignment mapped to %v:\n%s", fs.Position(assign.Pos()), mapped)
		}
		branch, ok := node.(*ast.IfStmt)
		if ok {
			found = true
			pos := fs.Position(branch.Cond.Pos())
			if pos.Filename != file || pos.Line != 2 {
				t.Fatalf("condition mapped to %v:\n%s", pos, mapped)
			}
		}
		return true
	})
	if !found {
		t.Fatal("missing condition")
	}
}
