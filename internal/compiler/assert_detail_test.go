package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCompoundAssertionDetails(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/compoundassert\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), "fn main() {}\n")
	put(t, filepath.Join(root, "main_test.gofa"), `fn bump(mut n: int) -> int {
    n += 1
    return n
}
test "and_fails" {
    var n = 0
    assert bump(mut n) == 1 && bump(mut n) == 3
}
test "or_fails" {
    let a = 2
    let b = 3
    assert a == 1 || b == 4
}
test "negation_fails" {
    let a = 2
    assert !(a == 2)
}
`)
	p := runProject(t, root, true)
	gen := t.TempDir()
	if err := p.Write(gen); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-count=1", "./...")
	cmd.Dir = gen
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected assertion failures, output: %s", out)
	}
	text := string(out)
	for _, want := range []string{
		"assertion failed: bump(mut n) == 1 && bump(mut n) == 3",
		"failed: bump(mut n) == 3",
		"got:  2",
		"want: 3",
		"failed: a == 1",
		"failed: b == 4",
		"want: 1\n",
		"assertion failed: !(a == 2)",
		"got:  false",
		"want: true",
	} {
		if !strings.Contains(text, want) {
			t.Fatalf("assertion output missing %q:\n%s", want, text)
		}
	}
}

func TestCompoundAssertionShortCircuit(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/compoundassertshort\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), "fn main() {}\n")
	put(t, filepath.Join(root, "main_test.gofa"), `fn bump(mut n: int) -> int {
    n += 1
    return n
}
test "short_circuit" {
    var n = 0
    assert (n == 1 && bump(mut n) == 2) || n == 0
    assert n == 0
    assert n == 0 || bump(mut n) == 1
    assert n == 0
}
`)
	p := runProject(t, root, true)
	gen := t.TempDir()
	if err := p.Write(gen); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-count=1", "./...")
	cmd.Dir = gen
	cmd.Env = append(os.Environ(), "GOWORK=off")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v:\n%s", err, out)
	}
}
