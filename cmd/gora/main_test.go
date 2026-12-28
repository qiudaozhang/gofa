package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestRecursiveCheck(t *testing.T) {
	if err := execute([]string{"check", "../../examples/..."}); err != nil {
		t.Fatal(err)
	}
}
func TestCLIFormat(t *testing.T) {
	path := filepath.Join(t.TempDir(), "main.gora")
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
