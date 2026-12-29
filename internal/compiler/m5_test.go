package compiler

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestCrossPackageGenerics(t *testing.T) {
	d := t.TempDir()
	put(t, filepath.Join(d, "go.mod"), "module example.org/test\n\ngo 1.23\n")
	put(t, filepath.Join(d, "lib/types.gofa"), `
package lib
pub struct Box<T> {
    pub value: T
    pub fn get() -> T => self.value
}
pub fn first<T>(items: List<T>) -> T? {
    if items.len() == 0 { return nil }
    return items[0]
}
pub fn makeBox<T>(x: T) -> Box<T> => Box<T> { value: x }
pub fn identity<T>(x: T) -> T throws { return x }
`)
	put(t, filepath.Join(d, "main.gofa"), `
import gofa "lib" as util
fn main() throws {
    let a = util.Box<int> { value: 42 }
    let b = util.makeBox("hello")
    let n: int? = 7
    let box = util.Box<int?> { value: n }
    let copy = try util.identity<int?>(n)
    println(box.value ?? 0, box.get() ?? 0, copy ?? 0)
    println(a.get(), b.get(), try util.identity<int>(4))
    println(util.first([1,2]) ?? 0, util.first<string>([]) ?? "empty")
}
`)
	p := runProject(t, d, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 7 7 7
 // 42 hello 4
 // 1 empty
}
`})
}
func TestLocalReplacement(t *testing.T) {
	d := t.TempDir()
	put(t, filepath.Join(d, "go.mod"), "module example.org/app\n\ngo 1.23\nrequire example.org/local v0.0.0\nreplace example.org/local => ./lib\n")
	put(t, filepath.Join(d, "lib/go.mod"), "module example.org/local\n\ngo 1.23\n")
	put(t, filepath.Join(d, "lib/add.go"), "package local\nfunc Double(n int) int { return 2*n }")
	put(t, filepath.Join(d, "main.gofa"), "import \"example.org/local\"\nfn main(){println(local.Double(21))}")
	p := runProject(t, d, false)
	runGenerated(t, p, map[string]string{"main_test.go": "package main\nfunc Example(){main()\n// Output: 42\n}"})
}
func TestIssueboardExample(t *testing.T) {
	if testing.Short() {
		t.Skip("issueboard requires Go 1.26+ and downloads SQLite dependencies")
	}
	p := runProject(t, "../../examples/issueboard", true)
	dir := t.TempDir()
	if err := p.Write(dir); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "test", "-race", "-count=1", "./...")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestSourceHint(t *testing.T) {
	file := filepath.Join(t.TempDir(), "bad.gofa")
	src := "fn main() {\n    missing()\n}"
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Compile(file, strings.NewReader(src))
	if err == nil {
		t.Fatal("expected error")
	}
	text := Explain(err)
	if !strings.Contains(text, "bad.gofa:2:5: error: unknown function missing") || !strings.Contains(text, "missing()") || !strings.Contains(text, "^") {
		t.Fatal(text)
	}
}
