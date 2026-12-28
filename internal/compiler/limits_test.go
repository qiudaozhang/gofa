package compiler

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

func TestCheckerEditBudget(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "main.gofa")
	put(t, file, "fn main() {}")
	c := Checker{}
	for i := 0; i < 1000; i++ {
		for _, valid := range []bool{true, false} {
			expr := fmt.Sprint(i)
			if !valid {
				expr = "missing" + expr
			}
			src := "fn value() -> int => " + expr + "\nfn main() {}"
			err := c.Check(file, map[string][]byte{file: []byte(src)})
			if (err == nil) != valid {
				t.Fatalf("edit %d valid=%v: %v", i, valid, err)
			}
			if len(c.resolver.cache) > packageCacheLimit {
				t.Fatalf("cache overflow at %d", i)
			}
		}
	}
	if len(c.resolver.cache) != packageCacheLimit {
		t.Fatalf("unexpected cache size %d", len(c.resolver.cache))
	}
	if err := c.Check(file, map[string][]byte{file: []byte("fn value() -> int => 0\nfn main() {}")}); err != nil {
		t.Fatalf("evicted result: %v", err)
	}
}

func TestSlowGoQueryDeadlineAndRetry(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires shell fixture")
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "main.gofa")
	put(t, file, "import \"strings\"\nfn main() { println(strings.TrimSpace(\"x\")) }")
	slow := filepath.Join(dir, "go")
	put(t, slow, "#!/bin/sh\nexec sleep 30\n")
	if err := os.Chmod(slow, 0700); err != nil {
		t.Fatal(err)
	}
	old := os.Getenv("PATH")
	t.Setenv("PATH", dir+string(os.PathListSeparator)+old)
	var c Checker
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	c.SetContext(ctx)
	start := time.Now()
	if err := c.Check(file, nil); !errors.Is(err, context.DeadlineExceeded) || time.Since(start) > 5*time.Second {
		t.Fatalf("slow query did not stop: %v", err)
	}
	t.Setenv("PATH", old)
	c.SetContext(context.Background())
	if err := c.Check(file, nil); err != nil {
		t.Fatalf("retry: %v", err)
	}
}
