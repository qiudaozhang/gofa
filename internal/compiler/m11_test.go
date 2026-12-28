package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestEvaluationOrderAcrossSideEffects(t *testing.T) {
	bin := compileBinary(t, `
struct Pair { a: int b: int }
enum Choice { Both(a: int, b: int) }
fn bump(mut x: int) -> int { x += 1 return x }
fn first<T>(a: T, b: T) -> T { return a }
fn report(a: int, b: int) { println(a,b) }
fn main() {
    var x = 1
    println(x, bump(mut x))
    println(x + bump(mut x))
    println(first(x, bump(mut x)))
    println("${x}:${bump(mut x)}")
    println([x, bump(mut x)])
    let pair = Pair { a: x, b: bump(mut x) }
    println(pair.a, pair.b)
    let choice = Choice.Both(x, bump(mut x))
    println(match choice { Choice.Both(a,b) => a + b })
    var items = [0,0]
    var i = 0
    items[i] = bump(mut i)
    println(items)
    let m: Map<int,int> = {x: bump(mut x)}
    println(m[8] ?? 0)
    defer report(x, bump(mut x))
    println(false && bump(mut x) > 0, x)
}
`)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "1 2\n5\n3\n4:5\n[5 6]\n6 7\n15\n[1 0]\n9\nfalse 10\n9 10\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}

func TestGeneratedWorkspaceNeverWritesThroughLinks(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOWORK", "")
	app := filepath.Join(root, "app")
	put(t, filepath.Join(app, "go.mod"), "module example.org/app\n\ngo 1.23\n")
	put(t, filepath.Join(root, "go.work"), "go 1.23\nuse ./app\nreplace example.org/ext => ./ext\n")
	put(t, filepath.Join(root, "vendor", "modules.txt"), "## workspace\n")
	original := filepath.Join(root, "ext", "gofa.go")
	put(t, original, "original")
	put(t, filepath.Join(app, "ext", "main.gofa"), "fn main() {}")
	p := runProject(t, filepath.Join(app, "ext"), false)
	if err := p.Write(t.TempDir()); err == nil {
		t.Fatal("expected replacement collision")
	}
	if data, err := os.ReadFile(original); err != nil || string(data) != "original" {
		t.Fatalf("source overwritten: %q %v", data, err)
	}

	// Two replacement paths must not create a subdirectory through the first link.
	dir := t.TempDir()
	link := filepath.Join(dir, "ext")
	if err := os.Symlink(filepath.Dir(original), link); err != nil {
		t.Skip(err)
	}
	if err := mirrorWorkspaceLink(dir, filepath.Join(link, "nested", "lib"), root); err == nil {
		t.Fatal("nested mirror accepted")
	}
	if _, err := os.Lstat(filepath.Join(root, "ext", "nested")); !os.IsNotExist(err) {
		t.Fatalf("external path modified: %v", err)
	}
	if err := p.Write(dir); err == nil {
		t.Fatal("nonempty output directory accepted")
	}
}

func TestTestFilesCannotSupplyProductionSymbols(t *testing.T) {
	for _, dep := range []bool{false, true} {
		root := t.TempDir()
		put(t, filepath.Join(root, "go.mod"), "module example.org/app\n\ngo 1.23\n")
		if dep {
			put(t, filepath.Join(root, "main.gofa"), "import gofa \"lib\"\nfn main() { println(lib.helper()) }")
			put(t, filepath.Join(root, "lib", "lib.gofa"), "package lib\npub fn other() -> int => 1")
			put(t, filepath.Join(root, "lib", "lib_test.gofa"), "package lib\npub fn helper() -> int => 2")
		} else {
			put(t, filepath.Join(root, "main.gofa"), "fn main() { println(helper()) }")
			put(t, filepath.Join(root, "main_test.gofa"), "fn helper() => 2\ntest \"ok\" { assert true }")
		}
		p, err := NewProject(root, true)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.Load("."); err == nil || !strings.Contains(err.Error(), "helper") {
			t.Fatalf("dependency=%t: %v", dep, err)
		}
	}
	if _, err := Compile("main.gofa", strings.NewReader(`fn main() {} test "bad" { assert false }`)); err == nil || !strings.Contains(err.Error(), "_test.gofa") {
		t.Fatalf("single-file check: %v", err)
	}
}

func TestFormatSnapshotAndPermissions(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "main.gofa")
	src := []byte("fn main() {\nprintln(1)\n}\n")
	put(t, path, string(src))
	before, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := FormatPath(path, false, false); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(path)
	if err != nil || runtime.GOOS != "windows" && (os.SameFile(before, after) || before.Mode() != after.Mode()) {
		t.Fatalf("atomic replacement or mode failed: %v", err)
	}
	formatted, err := os.ReadFile(path)
	if err != nil || !strings.Contains(string(formatted), "    println") {
		t.Fatalf("format failed: %q %v", formatted, err)
	}
	put(t, path, "editor change")
	if err := replaceFormatted(path, formatted, src, after); err == nil {
		t.Fatal("concurrent change ignored")
	}
	if got := readFixture(t, path); got != "editor change" {
		t.Fatalf("lost edit: %q", got)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Fatalf("temporary file leaked: %v %v", entries, err)
	}
}

func TestReceiverChannelAndIndexedFieldOrder(t *testing.T) {
	bin := compileBinary(t, `
struct Box {
    n: int
    fn read(other: int) -> int { return self.n }
}
fn change(mut b: Box) -> int { b.n = 9 return b.n }
fn bump(mut x: int) -> int { x += 1 return x }
fn send(ch: Send<int>, a: int, b: int) { ch <- a * 10 + b }
fn main() {
    var b = Box { n: 4 }
    println(b.read(change(mut b)), b.n)
    var x = 1
    let ch = channel<int>(1)
    go send(ch, x, bump(mut x))
    let (v, ok) = <-ch
    println(v, ok)
    select { case ch <- x + bump(mut x) => {} }
    let (w, good) = <-ch
    println(w, good)
    var xs = [Box { n: 2 }, Box { n: 3 }]
    var i = 0
    xs[i].n = bump(mut i)
    println(xs[0].n, xs[1].n)
}
`)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "4 9\n12 true\n5 true\n1 3\n" {
		t.Fatalf("evaluation order: %q %v", out, err)
	}
}
