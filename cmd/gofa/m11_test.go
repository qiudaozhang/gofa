package main

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestWorkspaceIndirectReplacementCache(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOFA_CACHE_DIR", filepath.Join(root, "cache"))
	t.Setenv("GOWORK", "")
	t.Setenv("GOPROXY", "off")
	writeTestFile(t, filepath.Join(root, "go.work"), "go 1.23\nuse (\n ./app\n ./lib\n)\n")
	app := filepath.Join(root, "app")
	writeTestFile(t, filepath.Join(app, "go.mod"), "module example.org/app\ngo 1.23\n")
	writeTestFile(t, filepath.Join(app, "main.gofa"), "import \"example.org/lib\"\nfn main() { println(lib.Value()) }")
	writeTestFile(t, filepath.Join(root, "lib", "go.mod"), "module example.org/lib\ngo 1.23\nrequire example.org/ext v0.0.0\nreplace example.org/ext => ../ext\n")
	writeTestFile(t, filepath.Join(root, "lib", "lib.go"), "package lib\nimport \"example.org/ext\"\nfunc Value() int { return ext.Value() }")
	writeTestFile(t, filepath.Join(root, "ext", "go.mod"), "module example.org/ext\ngo 1.23\n")
	for i, want := range []string{"1", "2", "2"} {
		writeTestFile(t, filepath.Join(root, "ext", "ext.go"), "package ext\nfunc Value() int { return "+want+" }")
		out := testExe(filepath.Join(root, []string{"one", "two", "bypass"}[i]))
		hits, misses := binaryCacheHits.Load(), binaryCacheMisses.Load()
		args := []string{"build", "-o", out}
		if i == 2 {
			args = append(args, "--no-cache")
		}
		if err := execute(append(args, app)); err != nil {
			t.Fatal(err)
		}
		if got, err := exec.Command(out).CombinedOutput(); err != nil || string(got) != want+"\n" {
			t.Fatalf("build %d: %q %v", i, got, err)
		}
		if i != 2 {
			misses++
		}
		if binaryCacheHits.Load() != hits || binaryCacheMisses.Load() != misses {
			t.Fatalf("unexpected cache counters at build %d", i)
		}
	}
}

func TestCLIExitAndDiagnostics(t *testing.T) {
	dir := t.TempDir()
	bin := testExe(filepath.Join(dir, "gofa"))
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("%s: %v", out, err)
	}
	t.Setenv("GOPROXY", "off")
	t.Setenv("GOWORK", "off")
	writeTestFile(t, filepath.Join(dir, "go.mod"), "module example.org/app\ngo 1.23\n")
	src := filepath.Join(dir, "main.gofa")
	writeTestFile(t, src, "import \"example.org/missing\"\nfn main() { println(missing.Value()) }")
	out, err := exec.Command(bin, "check", dir).CombinedOutput()
	if err == nil || !strings.Contains(string(out), "error:") || !strings.Contains(string(out), "example.org/missing") || strings.Contains(string(out), "gofa.import-unresolved") {
		t.Fatalf("missing go list diagnostic: %q %v", out, err)
	}
	writeTestFile(t, src, "import \"os\"\nfn main() { os.Exit(17) }")
	out, err = exec.Command(bin, "run", "--no-cache", src).CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != 17 || len(out) != 0 {
		t.Fatalf("unexpected user exit: %q %v", out, err)
	}
}

func TestCacheRejectsIncompleteInputs(t *testing.T) {
	dir := t.TempDir()
	writeTestFile(t, filepath.Join(dir, "go.mod"), "module example.org/app\ngo 1.23\n")
	writeTestFile(t, filepath.Join(dir, "main.go"), "package main\nimport _ \"example.org/missing\"\nfunc main() {}")
	t.Setenv("GOPROXY", "off")
	if key, err := binaryCacheKey(dir, "."); err == nil || key != "" {
		t.Fatalf("incomplete cache key %q: %v", key, err)
	}
}

func TestCleanOnlyBinaryCache(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOFA_CACHE_DIR", root)
	entry := cachedBinaryPath(strings.Repeat("a", 64))
	testEntry := cachedTestPath(strings.Repeat("b", 64))
	other := filepath.Join(root, "aa", "keep.bin")
	writeTestFile(t, entry, "cached")
	writeTestFile(t, testEntry, "cached test output")
	writeTestFile(t, other, "unrelated")
	if err := execute([]string{"cache", "clean"}); err != nil {
		t.Fatal(err)
	}
	for _, cached := range []string{entry, testEntry} {
		if _, err := os.Stat(cached); !os.IsNotExist(err) {
			t.Fatalf("entry remains: %s: %v", cached, err)
		}
	}
	if data, err := os.ReadFile(other); err != nil || string(data) != "unrelated" {
		t.Fatalf("removed unrelated file: %v", err)
	}
}
