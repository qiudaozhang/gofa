package compiler

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func runBinary(t *testing.T, bin, dir string, stdin string) (string, string, error) {
	t.Helper()
	cmd := exec.Command(bin)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	return stdout.String(), stderr.String(), err
}

func TestStandardLibraryTextAndBytesRuntime(t *testing.T) {
	src := `import std "text"
import std "bytes"
import std "errors"
import "strconv"

fn main() throws {
    println(text.trimSpace(""), text.trimSpace("  \t你好\u00a0"), text.trimSpace("\u0085x\u0085"))
    println(text.hasPrefix("", ""), text.hasPrefix("abc", ""), text.hasSuffix("你好", "好"), text.contains("abc", ""))
    let found = text.cut("a=b=c", "=")
    println(found.before, found.after, found.found)
    let absent = text.cut("abc", ":")
    println(absent.before, absent.after, absent.found)
    let empty = text.cut("abc", "")
    println(empty.before, empty.after, empty.found)
    println(text.split("", ","), text.split("a,b,", ","))
    println(text.splitLines(""), text.splitLines("\n"), text.splitLines("a\r\nb\n"), text.splitLines("a\r\nb"))
    println(text.replaceAll("aaa", "a", "b"))
    println(text.parseInt("-42"), text.formatInt(-42))

    let syntax = text.parseInt("x") catch err {
        println(errors.is(err, strconv.ErrSyntax ?? throw error("missing syntax error")), errors.is(err, strconv.ErrRange ?? throw error("missing range error")))
        0
    }
    let overflow = text.parseInt("999999999999999999999999") catch err {
        println(errors.is(err, strconv.ErrSyntax ?? throw error("missing syntax error")), errors.is(err, strconv.ErrRange ?? throw error("missing range error")))
        1
    }
    println(syntax, overflow)

    let invalid: List<byte> = [0xff, 0x61]
    let invalidText = string(invalid)
    println(bytes.fromString("🍎").len(), bytes.indexByte(bytes.fromString("🍎"), byte(0xf0)), bytes.indexByte(bytes.fromString("abc"), byte(120)))
    println(bytes.isValidUtf8(bytes.fromString("🍎")), bytes.isValidUtf8(invalid), bytes.isValidUtf8Text(invalidText))
    var data = bytes.fromString("hello")
    let snapshot = bytes.toString(data)
    data[0] = byte(72)
    println(snapshot, bytes.toString(data), bytes.toString(invalid) == invalidText)
}
`
	bin := compileStandaloneBinary(t, src)
	stdout, stderr, err := runBinary(t, bin, t.TempDir(), "")
	want := " 你好 x\ntrue true true true\na b=c true\nabc  false\n abc true\n[] [a b ]\n[] [] [a b] [a b]\nbbb\n-42 -42\ntrue false\nfalse true\n0 1\n4 0 -1\ntrue false false\nhello Hello true\n"
	if err != nil || stderr != "" || stdout != want {
		t.Fatalf("err=%v stderr=%q stdout=%q want=%q", err, stderr, stdout, want)
	}
}

func TestStandardLibraryCollectionsAndSorting(t *testing.T) {
	src := `import std "collections"

struct Item {
    name: string
    rank: int
}

struct Tracker {
    calls: int = 0
    mut fn key(item: Item) -> int {
        self.calls += 1
        return item.rank
    }
    mut fn keep(item: Item) -> bool {
        self.calls += 1
        return item.rank >= 2
    }
    mut fn label(item: Item) -> string {
        self.calls += 1
        return "${item.rank}:${item.name}"
    }
    mut fn groupKey(item: Item) -> int {
        self.calls += 1
        return item.rank
    }
}

fn main() {
    let items = [Item { name: "a", rank: 2 }, Item { name: "b", rank: 1 }, Item { name: "c", rank: 2 }, Item { name: "d", rank: 1 }]
    var sortCount = Tracker {}
    let ordered = items.sortedBy(item => sortCount.key(item))
    println(sortCount.calls, ordered.map(item => item.name))
    var filterCount = Tracker {}
    println(items.filter(item => filterCount.keep(item)).map(item => item.name), filterCount.calls)
    var mapCount = Tracker {}
    println(items.map(item => mapCount.label(item)), mapCount.calls)
    var groupCount = Tracker {}
    let grouped = collections.groupBy<Item, int>(items, item => groupCount.groupKey(item))
    println(groupCount.calls, (grouped[1] ?? []).map(item => item.name), (grouped[2] ?? []).map(item => item.name), (grouped[3] ?? []).len())

    let empty: List<Item> = []
    var emptyCount = Tracker {}
    let emptyGroup = collections.groupBy<int, int>([], x => x)
    println(empty.filter(item => emptyCount.keep(item)).len(), empty.map(item => emptyCount.label(item)).len(), empty.sortedBy(item => emptyCount.key(item)).len(), emptyCount.calls, emptyGroup.len())

    let nested = [[1], [2]]
    var alias = nested
    alias[0] = [9]
    println(nested[0], alias[0])
    var shallow = nested.take(2)
    shallow[1].push(3)
    println(nested[1], shallow[1])
    var cloned = nested.clone()
    cloned[0] = [7]
    println(nested[0], cloned[0])
}
`
	bin := compileStandaloneBinary(t, src)
	stdout, stderr, err := runBinary(t, bin, t.TempDir(), "")
	want := "4 [b d a c]\n[a c] 4\n[2:a 1:b 2:c 1:d] 4\n4 [b d] [a c] 0\n0 0 0 0 0\n[9] [9]\n[2] [2 3]\n[9] [7]\n"
	if err != nil || stderr != "" || stdout != want {
		t.Fatalf("err=%v stderr=%q stdout=%q want=%q", err, stderr, stdout, want)
	}
}

func TestStandardLibraryFilesStreamsAndErrors(t *testing.T) {
	src := `import std "fs"
import std "io"
import std "path"
import std "bytes"
import std "errors"

fn main() throws {
    let dir = fs.tempDir("gofa-m17-files-")
    let nested = path.join(dir, "nested")
    fs.makeDirAll(nested)
    let source = path.join(nested, "input.txt")
    let copy = path.join(nested, "copy.txt")
    fs.writeText(source, "你好\nline2")
    println(fs.readText(source), (fs.readBytes(source)).len())
    let copied = io.copyFile(source, copy)
    println(copied, fs.readText(copy))
    fs.writeBytes(copy, bytes.fromString("short"))
    println(fs.readText(copy))

    var large: List<byte> = []
    for i in 0..<50000 {
        large.push(byte(i % 251))
    }
    let largePath = path.join(nested, "large.bin")
    let largeCopy = path.join(nested, "large-copy.bin")
    fs.writeBytes(largePath, large)
    let largeCount = io.copyFile(largePath, largeCopy)
    let roundTrip = fs.readBytes(largeCopy)
    println(largeCount, roundTrip.len(), bytes.toString(roundTrip) == bytes.toString(large))

    let root = error("root cause")
    let wrapped = wrap(wrap(root, "middle"), "outer")
    println(errors.is(wrapped, root), errors.message(wrapped), fs.notExist(root), fs.permission(root))

    let missing = io.copyFile(path.join(dir, "missing"), path.join(dir, "out")) catch err {
        println(fs.notExist(err))
        0
    }
    println(missing)
    fs.remove(source)
    fs.remove(copy)
    fs.remove(largePath)
    fs.remove(largeCopy)
    fs.remove(nested)
    fs.removeAll(dir)
}
`
	bin := compileStandaloneBinary(t, src)
	stdout, stderr, err := runBinary(t, bin, t.TempDir(), "")
	want := "你好\nline2 12\n12 你好\nline2\nshort\n50000 50000 true\ntrue outer: middle: root cause false false\ntrue\n0\n"
	if err != nil || stderr != "" || stdout != want {
		t.Fatalf("err=%v stderr=%q stdout=%q want=%q", err, stderr, stdout, want)
	}
}

func TestStandardLibraryStdinStdoutStderr(t *testing.T) {
	src := `import std "io"
import std "bytes"

fn main() throws {
    let data = io.readStdin()
    io.writeStdout("out:${bytes.toString(data)}")
    io.writeStderr("err:${data.len()}")
}
`
	bin := compileStandaloneBinary(t, src)
	stdout, stderr, err := runBinary(t, bin, t.TempDir(), "piped\r\n")
	if err != nil || stdout != "out:piped\r\n" || stderr != "err:7" {
		t.Fatalf("err=%v stdout=%q stderr=%q", err, stdout, stderr)
	}
}

func TestStandardLibraryPermissionBoundary(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows chmod does not deny read access")
	}
	if os.Geteuid() == 0 {
		t.Skip("permission checks are bypassed by root")
	}
	src := `import std "fs"
import std "path"
import "os"

fn main() throws {
    let dir = fs.tempDir("gofa-m17-perm-")
    let locked = path.join(dir, "locked.txt")
    fs.writeText(locked, "secret")
    os.Chmod(locked, 0o000)
    let result = fs.readText(locked) catch err {
        println(fs.permission(err), fs.notExist(err))
        "denied"
    }
    os.Chmod(locked, 0o600)
    fs.removeAll(dir)
    println(result)
}
`
	bin := compileStandaloneBinary(t, src)
	stdout, stderr, err := runBinary(t, bin, t.TempDir(), "")
	if err != nil || stderr != "" || stdout != "true false\ndenied\n" {
		t.Fatalf("err=%v stderr=%q stdout=%q", err, stderr, stdout)
	}
}

func TestStandardLibraryAssertionFailureCleanup(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.local/assertclean\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), "fn main() {}\n")
	put(t, filepath.Join(root, "main_test.gofa"), `import std "fs"

test "cleanup on failure" {
    let dir = fs.tempDir("gofa-m17-clean-")
    fs.writeText("location.txt", dir)
    defer fs.removeAll(dir) catch err { println("cleanup failed", err) }
    assert 1 == 2
}
`)
	p := runProject(t, root, true)
	gen := t.TempDir()
	if err := p.Write(gen); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "test", "-count=1", "./...")
	cmd.Dir = gen
	out, err := cmd.CombinedOutput()
	if err == nil {
		t.Fatalf("expected assertion failure, output: %s", out)
	}
	if !strings.Contains(string(out), "main_test.gofa:7:5: assertion failed: 1 == 2") {
		t.Fatalf("missing source assertion location: %s", out)
	}
	data, err := os.ReadFile(filepath.Join(root, "location.txt"))
	if err != nil {
		t.Fatal(err)
	}
	dir := strings.TrimSpace(string(data))
	if _, err := os.Stat(dir); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("temp directory was not cleaned up: %s (%v)", dir, err)
	}
}

func TestStandardLibraryNamespaceOfflineAndCompletionSupport(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.local/ns\n\ngo 1.23\n")
	put(t, filepath.Join(root, "std/text/text.gofa"), `package text
pub fn banner() -> string => "local"
`)
	put(t, filepath.Join(root, "main.gofa"), `import std "text" as stdtext
import gofa "std/text" as localtext
import std "text"

fn main() {
    println(stdtext.trimSpace(" x "), localtext.banner(), text.hasPrefix("abc", "a"))
}
`)
	p := runProject(t, root, false)
	gen := t.TempDir()
	if err := p.Write(gen); err != nil {
		t.Fatal(err)
	}
	bin := testExe(t.TempDir(), "app")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = gen
	cmd.Env = withEnv(os.Environ(), "GOPROXY=off", "GOSUMDB=off", "GOWORK=off")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("offline build failed: %v: %s", err, out)
	}
	stdout, stderr, err := runBinary(t, bin, root, "")
	if err != nil || stderr != "" || stdout != "x local true\n" {
		t.Fatalf("err=%v stderr=%q stdout=%q", err, stderr, stdout)
	}
}

func TestStandardLibraryDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want, code string }{
		{`import std "missing" fn main() {}`, "unknown standard library package", "gofa.unknown-name"},
		{`import std "text" fn main() { text.missing() }`, "unknown function text.missing", "gofa.unknown-name"},
		{`import std "text" fn main() { text.parseInt("1") }`, "unhandled error from parseInt", "gofa.unhandled-error"},
	} {
		msg := compileErrorMessage(t, tc.src)
		if !strings.Contains(msg, tc.want) || !strings.Contains(msg, tc.code) {
			t.Fatalf("%s: got %q, want %q with %s", tc.src, msg, tc.want, tc.code)
		}
	}
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.local/reserved\n\ngo 1.23\n")
	put(t, filepath.Join(root, "__gofa_std/text/text.gofa"), "package text\npub fn hidden() -> int => 1\n")
	put(t, filepath.Join(root, "main.gofa"), `import gofa "__gofa_std/text" fn main() { println(text.hidden()) }`)
	if err := func() error {
		p, err := NewProject(root, false)
		if err != nil {
			return err
		}
		return p.Load(".")
	}(); err == nil || !strings.Contains(err.Error(), "reserved internal import") {
		t.Fatalf("reserved internal import: %v", err)
	}
}
