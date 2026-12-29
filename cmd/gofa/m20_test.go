package main

import (
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

func TestRuntimeStackLocatesGofaSourceAndEmitLines(t *testing.T) {
	bin := buildCLI(t)
	root := t.TempDir()
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFA_CACHE_DIR", filepath.Join(root, "cache"))
	mustWrite(t, filepath.Join(root, "go.mod"), "module example.org/stack\n\ngo 1.23\n")
	src := "fn boom(index: int) -> int {\n    let values: List<int> = [1, 2, 3]\n    return values[index]\n}\nfn main() {\n    println(boom(5))\n}\n"
	mustWrite(t, filepath.Join(root, "main.gofa"), src)

	out, err := runCLI(t, bin, root, nil, "run", ".")
	if err == nil {
		t.Fatalf("expected runtime panic: %s", out)
	}
	if !strings.Contains(out, "panic: runtime error: index out of range") ||
		!containsSourceLocation(out, filepath.Join(root, "main.gofa"), 3) ||
		!containsSourceLocation(out, filepath.Join(root, "main.gofa"), 6) ||
		strings.Contains(out, "gofa.go") {
		t.Fatalf("runtime stack does not point at Gofa source:\n%s", out)
	}

	plain, err := runCLI(t, bin, root, nil, "emit", "main.gofa")
	if err != nil || strings.Contains(plain, "//line ") {
		t.Fatalf("plain emit: %v %s", err, plain)
	}
	lines, err := runCLI(t, bin, root, nil, "emit", "--lines", "main.gofa")
	if err != nil || !strings.Contains(lines, "//line ") || !strings.Contains(lines, "main.gofa:3:") {
		t.Fatalf("emit --lines: %v %s", err, lines)
	}

	// A built binary run from another directory still reports the Gofa source
	// location, and the binary cache preserves the mapped source.
	built := testExe(filepath.Join(root, "app"))
	if out, err := runCLI(t, bin, root, nil, "build", "-o", built, "main.gofa"); err != nil {
		t.Fatalf("build: %v %s", err, out)
	}
	cmd := exec.Command(built)
	cmd.Dir = t.TempDir()
	runOut, runErr := cmd.CombinedOutput()
	if runErr == nil || !containsSourceLocation(string(runOut), filepath.Join(root, "main.gofa"), 3) {
		t.Fatalf("built stack: %v %s", runErr, runOut)
	}
}

func containsSourceLocation(text, file string, line int) bool {
	haystack, needle := filepath.ToSlash(text), filepath.ToSlash(file)
	if runtime.GOOS == "windows" {
		haystack, needle = strings.ToLower(haystack), strings.ToLower(needle)
	}
	return strings.Contains(haystack, needle+":"+strconv.Itoa(line))
}
