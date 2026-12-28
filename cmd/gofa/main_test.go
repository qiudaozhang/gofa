package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRecursiveCheck(t *testing.T) {
	if testing.Short() {
		t.Skip("recursive examples include issueboard, which requires Go 1.26+")
	}
	if err := execute([]string{"check", "../../examples/..."}); err != nil {
		t.Fatal(err)
	}
}
func TestBuildBinaryCache(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOFA_CACHE_DIR", filepath.Join(root, "cache"))
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo.local/buildcache\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	src := filepath.Join(root, "main.gofa")
	if err := os.WriteFile(src, []byte("fn main() {\n    println(\"cached\")\n}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	hits, misses := binaryCacheHits.Load(), binaryCacheMisses.Load()
	out1 := testExe(filepath.Join(root, "one"))
	if err := execute([]string{"build", "-o", out1, src}); err != nil {
		t.Fatal(err)
	}
	out2 := testExe(filepath.Join(root, "two"))
	if err := execute([]string{"build", "-o", out2, src}); err != nil {
		t.Fatal(err)
	}
	if binaryCacheMisses.Load() != misses+1 || binaryCacheHits.Load() != hits+1 {
		t.Fatalf("cache counters: hits %d->%d misses %d->%d", hits, binaryCacheHits.Load(), misses, binaryCacheMisses.Load())
	}
	got, err := exec.Command(out2).CombinedOutput()
	if err != nil || string(got) != "cached\n" {
		t.Fatalf("cached binary: %v %q", err, got)
	}
	if err := os.WriteFile(src, []byte("fn main() {\n    println(\"changed\")\n}\n"), 0600); err != nil {
		t.Fatal(err)
	}
	out3 := testExe(filepath.Join(root, "three"))
	if err := execute([]string{"build", "-o", out3, src}); err != nil {
		t.Fatal(err)
	}
	if binaryCacheMisses.Load() != misses+2 {
		t.Fatalf("modified source should miss cache")
	}
	got, err = exec.Command(out3).CombinedOutput()
	if err != nil || string(got) != "changed\n" {
		t.Fatalf("rebuilt binary: %v %q", err, got)
	}
}

func writeTestFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0600); err != nil {
		t.Fatal(err)
	}
}

func TestBuildBinaryCacheWorkspace(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOWORK", "")
	t.Setenv("GOFA_CACHE_DIR", filepath.Join(root, "cache"))
	writeTestFile(t, filepath.Join(root, "go.work"), "go 1.23\n\nuse (\n\t./lib\n\t./app\n)\n")
	writeTestFile(t, filepath.Join(root, "lib", "go.mod"), "module example.org/cachelib\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(root, "lib", "util", "util.go"), "package util\nfunc Value() int { return 42 }\n")
	app := filepath.Join(root, "app")
	writeTestFile(t, filepath.Join(app, "go.mod"), "module example.org/cacheapp\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(app, "main.gofa"), "import \"example.org/cachelib/util\"\nfn main() { println(util.Value()) }\n")

	hits, misses := binaryCacheHits.Load(), binaryCacheMisses.Load()
	out1 := testExe(filepath.Join(root, "one"))
	if err := execute([]string{"build", "-o", out1, app}); err != nil {
		t.Fatal(err)
	}
	out2 := testExe(filepath.Join(root, "two"))
	if err := execute([]string{"build", "-o", out2, app}); err != nil {
		t.Fatal(err)
	}
	if binaryCacheMisses.Load() != misses+1 || binaryCacheHits.Load() != hits+1 {
		t.Fatalf("workspace cache counters: hits %d->%d misses %d->%d", hits, binaryCacheHits.Load(), misses, binaryCacheMisses.Load())
	}
	got, err := exec.Command(out2).CombinedOutput()
	if err != nil || string(got) != "42\n" {
		t.Fatalf("workspace cache hit: %v %q", err, got)
	}
	writeTestFile(t, filepath.Join(root, "lib", "util", "util.go"), "package util\nfunc Value() int { return 43 }\n")
	out3 := testExe(filepath.Join(root, "three"))
	if err := execute([]string{"build", "-o", out3, app}); err != nil {
		t.Fatal(err)
	}
	if binaryCacheMisses.Load() != misses+2 {
		t.Fatal("workspace module change should miss cache")
	}
	got, err = exec.Command(out3).CombinedOutput()
	if err != nil || string(got) != "43\n" {
		t.Fatalf("workspace rebuilt binary: %v %q", err, got)
	}
}

func TestBuildBinaryCacheVendor(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOWORK", "")
	t.Setenv("GOFA_CACHE_DIR", filepath.Join(root, "cache"))
	app := filepath.Join(root, "app")
	lib := filepath.Join(root, "lib")
	writeTestFile(t, filepath.Join(lib, "go.mod"), "module example.org/vcache\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(lib, "u", "u.go"), "package u\nfunc Value() int { return 7 }\n")
	writeTestFile(t, filepath.Join(app, "go.mod"), `module example.org/vcacheapp

go 1.23

require example.org/vcache v0.0.0

replace example.org/vcache => ../lib
`)
	writeTestFile(t, filepath.Join(app, "main.gofa"), "import \"example.org/vcache/u\"\nfn main() { println(u.Value()) }\n")
	writeTestFile(t, filepath.Join(app, "deps.go"), "package main\nimport _ \"example.org/vcache/u\"\n")
	vendor := exec.Command("go", "mod", "vendor")
	vendor.Dir = app
	vendor.Env = withEnv(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := vendor.CombinedOutput(); err != nil {
		t.Fatalf("go mod vendor: %v %s", err, out)
	}
	if err := os.Remove(filepath.Join(app, "deps.go")); err != nil {
		t.Fatal(err)
	}
	hits, misses := binaryCacheHits.Load(), binaryCacheMisses.Load()
	out1 := testExe(filepath.Join(root, "one"))
	if err := execute([]string{"build", "-o", out1, app}); err != nil {
		t.Fatal(err)
	}
	got, err := exec.Command(out1).CombinedOutput()
	if err != nil || string(got) != "7\n" {
		t.Fatalf("vendor build: %v %q", err, got)
	}
	if binaryCacheMisses.Load() != misses+1 || binaryCacheHits.Load() != hits {
		t.Fatalf("vendor first build counters: hits %d->%d misses %d->%d", hits, binaryCacheHits.Load(), misses, binaryCacheMisses.Load())
	}
	writeTestFile(t, filepath.Join(app, "vendor", "example.org", "vcache", "u", "u.go"), "package u\nfunc Value() int { return 11 }\n")
	out2 := testExe(filepath.Join(root, "two"))
	if err := execute([]string{"build", "-o", out2, app}); err != nil {
		t.Fatal(err)
	}
	if binaryCacheMisses.Load() != misses+2 {
		t.Fatal("vendored source change should miss cache")
	}
	got, err = exec.Command(out2).CombinedOutput()
	if err != nil || string(got) != "11\n" {
		t.Fatalf("vendor rebuilt binary: %v %q", err, got)
	}
}

func TestCLIFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.gofa")
	src := "fn main() {\nprintln(1)\n}\n"
	if err := os.WriteFile(path, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	if execute([]string{"fmt", "--check", path}) == nil {
		t.Fatal("expected format difference")
	}
	data, err := os.ReadFile(path)
	if err != nil || string(data) != src {
		t.Fatal("check wrote file")
	}
	if err := execute([]string{"fmt", path}); err != nil {
		t.Fatal(err)
	}
	if err := execute([]string{"fmt", "--check", path}); err != nil {
		t.Fatal(err)
	}
}
