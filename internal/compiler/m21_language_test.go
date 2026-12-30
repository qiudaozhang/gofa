package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLanguageConvenienceBatch(t *testing.T) {
	bin := compileBinary(t, `const limit = 3
const doubled = limit * 2

fn noisy() -> int {
    println("cleanup")
    return 9
}

fn main() {
    let c = 'a'
    println(c, byte(c))
    let s = "秋a"
    println(s.bytes().len(), s.runes().len())
    println(s.runes()[0] == rune(31179))
    let text = "abcdef"
    println(text[2..], text[..], text[..<3], text[2..<4])
    let values = [1, 2, 3, 4]
    println(values[1..], values[..<2])
    let code: List<byte> = [104, 105]
    defer discard noisy()
    println(limit, doubled, "v=${string(code)}")
}
`)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "97 97\n4 2\ntrue\ncdef abcdef abc cd\n[2 3 4] [1 2]\n3 6 v=hi\ncleanup\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}

func TestNestedStringLiteralInterpolation(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/interp\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `import std "text"

fn main() {
    println("trimmed=${text.trimSpace("  hi  ")}")
    let name = "gofa"
    println("${text.toUpper(name)}:${text.join(["a", "b"], "-")}")
    println("escaped=${\"}\"} raw=${`+"`a}b`"+`}")
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // trimmed=hi
 // GOFA:a-b
 // escaped=} raw=a}b
}
`})
}

func TestConstDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{"const a = 1\nconst a = 2\nfn main() {}", "duplicate"},
		{"const a: string = 1\nfn main() {}", "cannot use int as string"},
		{"const a = b\nconst b = a\nfn main() {}", "recursive constant"},
	} {
		if _, err := Compile("const.gofa", strings.NewReader(tc.src)); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: got %v, want %q", tc.src, err, tc.want)
		}
	}
}

func TestDeferDiscardRuntimeAndDiagnostics(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/defers\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `import "os"

fn closeQuietly(path: string) throws {
    let f = os.OpenFile(path, os.O_CREATE+os.O_WRONLY, 0o600) ?? throw error("missing Go value")
    defer discard f.Close()
}

fn main() throws {
    let path = "created.txt"
    closeQuietly(path)
    let info = os.Stat(path)
    println(info != nil)
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
import "os"
func Example() {
 main()
 os.Remove("created.txt")
 // Output:
 // true
}
`})
}

func TestTupleResultsAndDestructuring(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/tuples\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `fn pair(n: int) -> (int, string) {
    return (n, "v=${n}")
}

fn inferred(flag: bool) {
    if flag { return (1, 2) }
    return (3, 4)
}

struct Box {
    v: int
    fn split() -> (int, bool) => (self.v, self.v > 0)
}

fn main() {
    let (n, s) = pair(7)
    let (_, text) = pair(8)
    let (a, b) = inferred(true)
    let box = Box { v: 5 }
    let (v, ok) = box.split()
    println(n, s, text, a, b, v, ok)
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 7 v=7 v=8 1 2 5 true
}
`})
}

func TestCrossPackageConst(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/constpkg\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib", "lib.gofa"), `package lib

pub const limit = 3
const doubled = limit * 2

pub fn cap() -> int => doubled
`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "lib"

fn main() {
    println(lib.limit, lib.cap())
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 3 6
}
`})
}

func TestTupleEvaluationOrder(t *testing.T) {
	bin := compileBinary(t, `fn advance(mut n: int) -> int {
    n += 1
    return n
}
fn pair() -> (int, int) {
    var n = 1
    return (n, advance(mut n))
}
fn main() {
    let (before, after) = pair()
    println(before, after)
}
`)
	if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != "1 2\n" {
		t.Fatalf("tuple order: %q %v", out, err)
	}
}

func TestImportedTupleResults(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/tuples\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib/lib.gofa"), `package lib
pub fn pair() -> (int?, string?) => (42, nil)
`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "lib"
fn forward() -> (int?, string?) => lib.pair()
fn main() {
    let (a, b) = lib.pair()
    let (c, _) = forward()
    let (_, _) = lib.pair()
    println(a ?? 0, b ?? "none", c ?? 0)
}
`)
	runGenerated(t, runProject(t, root, false), map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output: 42 none 42
}
`})
}

func TestSliceOperandOrder(t *testing.T) {
	bin := compileBinary(t, `fn upper(mut low: int) -> int {
    low = 2
    return 3
}
fn start(mut text: string) -> int {
    text = "xyz"
    return 1
}
fn main() {
    var low = 1
    var text = "abc"
    println(text[low..<upper(mut low)])
    println(text[start(mut text)..])
    println(text)
}
`)
	if out, err := exec.Command(bin).CombinedOutput(); err != nil || string(out) != "bc\nbc\nxyz\n" {
		t.Fatalf("slice order: %q %v", out, err)
	}
}

func TestStringPositionsAcrossScannerResets(t *testing.T) {
	src := `fn main() {
    println("前", "🍎${1} 后 ${missing}", "尾")
    println("next", another)
}`
	_, err := Compile("positions.gofa", strings.NewReader(src))
	issues := Diagnostics(err)
	if len(issues) != 2 {
		t.Fatalf("unexpected diagnostics: %v", err)
	}
	for i, name := range []string{"missing", "another"} {
		line := strings.Split(src, "\n")[i+1]
		want := len([]rune(line[:strings.Index(line, name)])) + 1
		if issues[i].Line != i+2 || issues[i].Column != want {
			t.Errorf("%s: got %+v, want %d:%d", name, issues[i], i+2, want)
		}
	}
}
