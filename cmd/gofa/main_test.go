package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestRecursiveCheck(t *testing.T) {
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
	out1 := filepath.Join(root, "one")
	if err := execute([]string{"build", "-o", out1, src}); err != nil {
		t.Fatal(err)
	}
	out2 := filepath.Join(root, "two")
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
	out3 := filepath.Join(root, "three")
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
