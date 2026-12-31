package compiler

import (
	"bytes"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runProgram(t *testing.T, bin, dir string, args []string, env []string, stdin string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = strings.NewReader(stdin)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	err := cmd.Run()
	code := 0
	if err != nil {
		if exit, ok := err.(*exec.ExitError); ok {
			code = exit.ExitCode()
		} else {
			t.Fatalf("run %s: %v", bin, err)
		}
	}
	return stdout.String(), stderr.String(), code
}

func TestStandardLibraryTimeEnvOSAndContextRuntime(t *testing.T) {
	src := `import std "context"
import std "env"
import std "errors"
import std "os"
import std "time"

fn main() throws {
    let epoch = time.fromUnixSeconds(0)
    println(time.formatRFC3339(epoch), time.year(epoch), time.month(epoch), time.day(epoch), time.hour(epoch), time.minute(epoch), time.second(epoch), time.weekday(epoch), time.unixSeconds(epoch))
    let stamp = time.fromUnixMillis(1700000000123)
    println(time.formatRFC3339(stamp), time.unixMillis(stamp))
    let parsed = time.parseRFC3339("2024-03-04T05:06:07.5+02:00")
    println(time.formatRFC3339(parsed), time.format(parsed, "2006-01-02 15:04:05"), time.formatRFC3339(time.addSeconds(parsed, 90)), time.formatRFC3339(time.addDays(parsed, 2)))
    let parseFailed = time.parseRFC3339("bad") catch err {
        println(true);
        epoch
    }
    println(time.formatRFC3339(parseFailed))
    time.sleepMillis(-1) catch err {
        println(true)
    }
    time.sleepMillis(5)
    println(true)

    let base = context.background()
    println(context.isDone(base))
    let cancel = context.withCancel(base)
    let canceledCtx = context.contextOf(cancel)
    println(context.isDone(canceledCtx))
    context.stop(cancel)
    println(context.isDone(canceledCtx))
    context.check(canceledCtx) catch err {
        println(context.isCanceled(err), errors.is(err, context.canceled()), errors.is(err, context.deadlineExceeded()))
    }
    let timeout = context.withTimeout(base, 5)
    let timeoutCtx = context.contextOf(timeout)
    time.sleepMillis(30)
    println(context.isDone(timeoutCtx))
    context.check(timeoutCtx) catch err {
        println(context.isCanceled(err), errors.is(err, context.deadlineExceeded()))
    }
    context.stop(timeout)
    context.check(base)
    println("ready")

    env.set("GOFA_M18_VALUE", "alpha")
    println(env.get("GOFA_M18_VALUE") ?? "missing", env.getOr("GOFA_M18_MISSING", "fallback"), env.has("GOFA_M18_VALUE"))
    let matched = env.all().filter(entry => entry.name == "GOFA_M18_VALUE")
    println(matched.len(), matched[0].value)
    env.unset("GOFA_M18_VALUE")
    println(env.has("GOFA_M18_VALUE"), env.get("GOFA_M18_VALUE") ?? "missing")
    println(os.args().len(), os.args()[1], os.args()[2], os.executable() != "", os.workingDir() != "")
}
`
	bin := compileStandaloneBinary(t, src)
	stdout, stderr, code := runProgram(t, bin, t.TempDir(), []string{"alpha", "beta"}, nil, "")
	want := strings.Join([]string{
		"1970-01-01T00:00:00Z 1970 1 1 0 0 0 4 0",
		"2023-11-14T22:13:20.123Z 1700000000123",
		"2024-03-04T05:06:07.5+02:00 2024-03-04 05:06:07 2024-03-04T05:07:37.5+02:00 2024-03-06T05:06:07.5+02:00",
		"true",
		"1970-01-01T00:00:00Z",
		"true",
		"true",
		"false",
		"false",
		"true",
		"true true false",
		"true",
		"true true",
		"ready",
		"alpha fallback true",
		"1 alpha",
		"false missing",
		"3 alpha beta true true",
	}, "\n") + "\n"
	if code != 0 || stderr != "" || stdout != want {
		t.Fatalf("code=%d stderr=%q stdout=%q want=%q", code, stderr, stdout, want)
	}
}

func TestStandardLibraryJSONRuntime(t *testing.T) {
	src := `import std "json"
import "math"

fn main() throws {
    let value = json.parse("{\"b\":2,\"a\":[true,false,null,\"你好\\n\\u4e16\\u754c\\ud83c\\udf4e\",-1.5e2]}")
    let arr = json.arrayValue(json.field(value, "a"))
    println(arr.len(), json.boolValue(arr[0]), json.intValue(json.field(value, "b")))
    println(json.stringValue(arr[3]))
    println(json.numberValue(arr[4]))
    println(json.encode(value))
    let simple = json.Value.Object({"b": json.Value.String("x\"y\n"), "a": json.Value.Array([json.Value.Number(1), json.Value.Null])})
    println(json.encode(simple))
    let empty = json.parse("[]")
    println(json.encode(empty), json.typeName(empty))
    let duplicate = json.parse("{\"a\":1,\"a\":2}")
    println(json.intValue(json.field(duplicate, "a")))

    let bad = json.parse("{bad") catch err {
        println(true);
        json.Value.Null
    }
    println(json.typeName(bad))
    let missing = json.parse("[1,]") catch err {
        println(true);
        json.Value.Null
    }
    println(json.typeName(missing))
    let truncated = json.parse("\"\\ud83c\"") catch err {
        println(true);
        json.Value.Null
    }
    println(json.typeName(truncated))
    let trailing = json.parse("{} trailing") catch err {
        println(true);
        json.Value.Null
    }
    println(json.typeName(trailing))
    let invalidBytes: List<byte> = [255]
    let invalidText = string(invalidBytes)
    let invalid = json.parse(invalidText) catch err {
        println(true);
        json.Value.Null
    }
    println(json.typeName(invalid))
    var deep = ""
    for i in 0..<130 {
        deep += "["
    }
    for i in 0..<130 {
        deep += "]"
    }
    let tooDeep = json.parse(deep) catch err {
        println(true);
        json.Value.Null
    }
    println(json.typeName(tooDeep))

    let fractional = json.intValue(json.Value.Number(1.5)) catch err {
        println(true);
        0
    }
    println(fractional)
    let notBool = json.boolValue(json.Value.Null) catch err {
        println(true);
        false
    }
    println(notBool)
    let missingField = json.field(json.Value.Object({}), "missing") catch err {
        println(true);
        json.Value.Null
    }
    println(json.typeName(missingField))
    let nan = json.encode(json.Value.Number(math.NaN())) catch err {
        println(true);
        "failed"
    }
    println(nan)
    let badEncode = json.encode(json.Value.String(invalidText)) catch err {
        println(true);
        "failed"
    }
    println(badEncode)
}
`
	bin := compileStandaloneBinary(t, src)
	stdout, stderr, code := runProgram(t, bin, t.TempDir(), nil, nil, "")
	want := strings.Join([]string{
		"5 true 2",
		"你好",
		"世界🍎",
		"-150",
		`{"a":[true,false,null,"你好\n世界🍎",-150],"b":2}`,
		`{"a":[1,null],"b":"x\"y\n"}`,
		"[] array",
		"2",
		"true",
		"null",
		"true",
		"null",
		"true",
		"null",
		"true",
		"null",
		"true",
		"null",
		"true",
		"null",
		"true",
		"0",
		"true",
		"false",
		"true",
		"null",
		"true",
		"failed",
		"true",
		"failed",
	}, "\n") + "\n"
	if code != 0 || stderr != "" || stdout != want {
		t.Fatalf("code=%d stderr=%q stdout=%q want=%q", code, stderr, stdout, want)
	}
}

func TestStandardLibraryCancellableIORuntime(t *testing.T) {
	src := `import std "bytes"
import std "context"
import std "fs"
import std "io"
import std "path"

fn main() throws {
    let dir = fs.tempDir("gofa-m18-io-")
    let source = path.join(dir, "source.txt")
    let copy = path.join(dir, "copy.txt")
    fs.writeText(source, "你好\nline2")
    let ctx = context.background()
    println(fs.readTextContext(ctx, source))
    fs.writeTextContext(ctx, copy, "old")
    println(io.copyFileContext(ctx, source, copy), fs.readTextContext(ctx, copy))

    var data: List<byte> = []
    for i in 0..<20000 {
        data.push(byte(i % 251))
    }
    let large = path.join(dir, "large.bin")
    let largeCopy = path.join(dir, "large-copy.bin")
    fs.writeBytesContext(ctx, large, data)
    let copied = io.copyFileContext(ctx, large, largeCopy)
    let back = fs.readBytesContext(ctx, largeCopy)
    println(copied, back.len(), bytes.toString(back) == bytes.toString(data))

    let canceled = context.withCancel(ctx)
    context.stop(canceled)
    let canceledCtx = context.contextOf(canceled)
    let blocked = fs.readTextContext(canceledCtx, source) catch err {
        var label = "other"
        if context.isCanceled(err) {
            label = "canceled"
        }
        label
    }
    println(blocked)
    let untouched = path.join(dir, "untouched.txt")
    fs.writeTextContext(canceledCtx, untouched, "should not exist") catch err {
        println(context.isCanceled(err))
    }
    fs.writeTextContext(ctx, copy, "changed")
    fs.writeTextContext(canceledCtx, copy, "overwrite canceled") catch err {
        println(context.isCanceled(err))
    }
    println(fs.readTextContext(ctx, copy) == "changed")
    var absent = false
    let ignored = fs.readTextContext(ctx, untouched) catch err {
        absent = true
        ""
    }
    println(absent, ignored)
    fs.removeAll(dir)
}
`
	bin := compileStandaloneBinary(t, src)
	stdout, stderr, code := runProgram(t, bin, t.TempDir(), nil, nil, "")
	want := strings.Join([]string{
		"你好\nline2",
		"12 你好\nline2",
		"20000 20000 true",
		"canceled",
		"true",
		"true",
		"true",
		"true ",
	}, "\n") + "\n"
	if code != 0 || stderr != "" || stdout != want {
		t.Fatalf("code=%d stderr=%q stdout=%q want=%q", code, stderr, stdout, want)
	}
}

func TestStandardLibraryContextStreamsRuntime(t *testing.T) {
	src := `import std "context"
import std "bytes"
import std "io"

fn main() throws {
    let ctx = context.background()
    let data = io.readStdinContext(ctx)
    io.writeStdoutContext(ctx, "out:${bytes.toString(data)}")
    io.writeStderrContext(ctx, "err:${data.len()}")
}
`
	bin := compileStandaloneBinary(t, src)
	stdout, stderr, code := runProgram(t, bin, t.TempDir(), nil, nil, "piped\r\n")
	if code != 0 || stdout != "out:piped\r\n" || stderr != "err:7" {
		t.Fatalf("code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestStandardLibraryOfflineTransitiveImports(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.local/offline18\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `import std "context"
import std "fs"
import std "json"
import std "path"
import std "time"

fn main() throws {
    let dir = fs.tempDir("gofa-m18-offline-")
    let file = path.join(dir, "value.json")
    fs.writeTextContext(context.background(), file, "{\"ok\":true}")
    let data = json.parse(fs.readTextContext(context.background(), file))
    let ok = json.boolValue(json.field(data, "ok"))
    println(ok, time.formatRFC3339(time.fromUnixSeconds(0)))
    fs.removeAll(dir)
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
	stdout, stderr, code := runProgram(t, bin, root, nil, nil, "")
	if code != 0 || stderr != "" || stdout != "true 1970-01-01T00:00:00Z\n" {
		t.Fatalf("code=%d stderr=%q stdout=%q", code, stderr, stdout)
	}
	for _, rel := range []string{"__gofa_std/context/gofa.go", "__gofa_std/fs/gofa.go", "__gofa_std/json/gofa.go"} {
		if _, err := os.Stat(filepath.Join(gen, rel)); err != nil {
			t.Fatalf("generated standard file %s: %v", rel, err)
		}
	}
}

func TestOrderReportAcceptance(t *testing.T) {
	src := readFixture(t, "../../examples/orderreport.gofa")
	bin := compileStandaloneBinary(t, src)
	dir := t.TempDir()
	config := `{"title":"每日订单统计","currency":"USD","timeoutMs":5000,"generatedAt":"2026-01-02T03:04:05Z"}`
	orders := `# sample
{"id":"o1","sku":"book","quantity":2,"amount":50,"status":"paid"}
{"id":"o2","sku":"pen","quantity":3,"amount":18,"status":"paid"}
{"id":"o3","sku":"book","quantity":1,"amount":25,"status":"refunded"}
{"id":"o4","sku":"pen","quantity":2,"amount":12,"status":"paid"}
`
	put(t, filepath.Join(dir, "config.json"), config)
	put(t, filepath.Join(dir, "orders.jsonl"), orders)
	stdout, stderr, code := runProgram(t, bin, dir, []string{"config.json", "orders.jsonl"}, []string{"REPORT_OUT=out.json", "REPORT_CURRENCY=EUR"}, "")
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("report run: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	want := `{"currency":"EUR","generatedAt":"2026-01-02T03:04:05Z","items":[{"orders":2,"paidOrders":1,"quantity":2,"revenue":50,"sku":"book"},{"orders":2,"paidOrders":2,"quantity":5,"revenue":30,"sku":"pen"}],"paidOrders":3,"title":"每日订单统计","totalOrders":4,"totalQuantity":7,"totalRevenue":80}` + "\n"
	if got := readFixture(t, filepath.Join(dir, "out.json")); got != want {
		t.Fatalf("report = %q, want %q", got, want)
	}
	// Explicit output argument overrides env, config currency is used when no env override.
	stdout, stderr, code = runProgram(t, bin, dir, []string{"config.json", "orders.jsonl", "explicit.json"}, nil, "")
	if code != 0 || stdout != "" || stderr != "" {
		t.Fatalf("explicit report run: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if got := readFixture(t, filepath.Join(dir, "explicit.json")); !strings.Contains(got, `"currency":"USD"`) {
		t.Fatalf("explicit report currency: %q", got)
	}
	put(t, filepath.Join(dir, "bad.jsonl"), "{\"id\":\"o1\",\"sku\":\"book\",\"quantity\":1,\"amount\":5,\"status\":\"paid\"}\nnot json\n")
	stdout, stderr, code = runProgram(t, bin, dir, []string{"config.json", "bad.jsonl", "bad-report.json"}, nil, "")
	if code != 1 || stdout != "" || !strings.Contains(stderr, "order line 2") {
		t.Fatalf("bad order run: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	if _, err := os.Stat(filepath.Join(dir, "bad-report.json")); !os.IsNotExist(err) {
		t.Fatalf("failed report should not be written: %v", err)
	}
}

func TestGoInteropM18Runtime(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "helper/go.mod"), "module example.local/m18helper\n\ngo 1.23\n")
	put(t, filepath.Join(root, "helper/helper.go"), `package helper

import "errors"

var ErrRejected = errors.New("rejected")

type Processor interface {
    Name() string
    Run(v int) (int, error)
}

func Describe(p Processor) string { return p.Name() }
func Run(p Processor, v int) (int, error) { return p.Run(v) }
func DescribeGeneric[T Processor](p T) string { return p.Name() + "!" }
func RunGeneric[T Processor](p T, v int) (int, error) { return p.Run(v) }

type Hooks struct {
    Label     string
    Transform func(int) int
}

func NewHooks(label string, fn func(int) int) *Hooks {
    return &Hooks{Label: label, Transform: fn}
}
func ApplyHook(h *Hooks, v int) int { return h.Transform(v) + len(h.Label) }
func MaybeHooks(ok bool) *Hooks {
    if !ok {
        return nil
    }
    return &Hooks{Label: "present"}
}

func Choose(v int) (func(int) int, error) {
    if v < 0 {
        return nil, ErrRejected
    }
    return func(x int) int { return x + v }, nil
}
func Partial(fail bool) (int, error) {
    if fail {
        return 7, ErrRejected
    }
    return 9, nil
}
func Apply(items []int, fn func(int) int) []int {
    out := make([]int, len(items))
    for i, v := range items {
        out[i] = fn(v)
    }
    return out
}
`)
	put(t, filepath.Join(root, "go.mod"), `module example.local/m18interop

go 1.23

require example.local/m18helper v0.0.0

replace example.local/m18helper => ./helper
`)
	put(t, filepath.Join(root, "main.gofa"), `import "example.local/m18helper" as h
import std "errors"

pub struct Worker {
    pub label: string

    pub fn name() -> string => self.label

    pub fn run(v: int) -> int throws {
        if v < 0 {
            throw h.ErrRejected
        }
        return v * 2
    }
}

fn describe<T: h.Processor>(item: T) -> string => h.Describe(item)

fn main() throws {
    let worker = Worker { label: "w" }
    println(h.Describe(worker), h.DescribeGeneric<Worker>(worker), describe(worker))
    println(h.Run(worker, 4), h.RunGeneric(worker, 5))
    let rejected = h.Run(worker, -1) catch err {
        println(errors.is(err, h.ErrRejected));
        0 - 1
    }
    println(rejected)
    let hooks = h.NewHooks("hook", (x) => x + 3)
    let transform = hooks.Transform
    println(hooks.Label, h.ApplyHook(hooks, 4), transform(10))
    let add = h.Choose(5)
    println(add(7))
    let absent = h.MaybeHooks(false)
    let present = h.MaybeHooks(true)
    println(absent == nil)
    if present != nil {
        println(present.Label)
    }
    let (value, partialErr) = raw h.Partial(true)
    if partialErr != nil {
        println(value, errors.is(partialErr, h.ErrRejected))
    } else {
        println("unexpected")
    }
    println(h.Apply([1, 2], (x) => x + 10))
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // w w! w
 // 8 10
 // true
 // -1
 // hook 11 13
 // 12
 // true
 // present
 // 7 true
 // [11 12]
}
`})
}

func TestGoCallerM18TypesErrorsCallbacksOptionals(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.local/m18lib\n\ngo 1.23\n")
	put(t, filepath.Join(root, "library.gofa"), `package library

pub struct Summary {
    pub sku: string
    pub total: int
    pub note: string?
}

pub fn describe(summary: Summary) -> string {
    return "${summary.sku}:${summary.total}"
}

pub fn maybeTotal(ok: bool) -> int? {
    if ok {
        return 42
    }
    return nil
}

pub fn optionalText(value: int?) -> string {
    return "value=${value ?? 0}"
}

pub fn apply(values: List<int>, transform: fn(int) -> int) -> List<int> {
    return values.map(value => transform(value))
}

pub fn failWith(cause: error) -> () throws {
    throw wrap(cause, "library layer")
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"export_test.go": `package library_test

import (
    "encoding/json"
    "errors"
    "testing"

    "example.local/m18lib"
)

func TestGeneratedLibrary(t *testing.T) {
    if got := library.Describe(library.Summary{Sku: "book", Total: 12}); got != "book:12" {
        t.Fatalf("Describe = %q", got)
    }
    value, ok := library.MaybeTotal(true).GofaUnwrap()
    if !ok || value != 42 {
        t.Fatalf("option = %v %v", value, ok)
    }
    _, ok = library.MaybeTotal(false).GofaUnwrap()
    if ok {
        t.Fatal("expected empty option")
    }
    if got := library.OptionalText(library.GofaMakeOption(7, true)); got != "value=7" {
        t.Fatalf("optional = %q", got)
    }
    if got := library.OptionalText(library.GofaMakeOption(0, false)); got != "value=0" {
        t.Fatalf("empty optional = %q", got)
    }
    var option library.GofaOption[int] = library.GofaSome(9)
    if !option.IsSome() || option.IsNone() || option.OrZero() != 9 {
        t.Fatalf("exported option = %+v", option)
    }
    if empty := library.GofaNone[int](); !empty.IsNone() || empty.OrZero() != 0 {
        t.Fatalf("empty option = %+v", empty)
    }
    if data, err := json.Marshal(library.GofaSome(7)); err != nil || string(data) != "7" {
        t.Fatalf("marshal some = %s %v", data, err)
    }
    if data, err := json.Marshal(library.GofaNone[int]()); err != nil || string(data) != "null" {
        t.Fatalf("marshal none = %s %v", data, err)
    }
    var decoded library.GofaOption[int]
    if err := json.Unmarshal([]byte("5"), &decoded); err != nil || !decoded.IsSome() || decoded.OrZero() != 5 {
        t.Fatalf("unmarshal some = %+v %v", decoded, err)
    }
    if err := json.Unmarshal([]byte("null"), &decoded); err != nil || !decoded.IsNone() {
        t.Fatalf("unmarshal null = %+v %v", decoded, err)
    }
    got := library.Apply([]int{1, 2, 3}, func(v int) int { return v * 3 })
    if len(got) != 3 || got[0] != 3 || got[2] != 9 {
        t.Fatalf("apply = %v", got)
    }
    sentinel := errors.New("sentinel")
    if err := library.FailWith(sentinel); !errors.Is(err, sentinel) {
        t.Fatalf("error chain = %v", err)
    }
}
`})
}

func TestCrossPackageOptionalConversionsRuntime(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.local/optional18\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib/lib.gofa"), `package lib

pub fn maybe(ok: bool) -> string? {
    if ok {
        return "yes"
    }
    return nil
}

pub fn show(value: string?) -> string {
    return value ?? "none"
}

pub struct Holder {
    pub value: string?
}

pub fn makeHolder(ok: bool) -> Holder {
    var value: string? = nil
    if ok {
        value = "set"
    }
    return Holder { value: value }
}

pub fn list() -> List<string?> => ["a", nil]

pub fn nested() -> List<List<int?>> => [[1, nil], []]
pub fn echo(items: List<List<int?>>) -> List<List<int?>> => items
pub fn echoMap(items: Map<string, string?>) -> Map<string, string?> => items
`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "lib"

fn main() throws {
    let a = lib.maybe(true)
    let b = lib.maybe(false)
    println(a ?? "?", b ?? "?")
    println(lib.show("x"), lib.show(nil))
    let local: string? = nil
    println(lib.show(local), lib.show(a))
    let h1 = lib.makeHolder(true)
    let h2 = lib.makeHolder(false)
    println(h1.value ?? "none", h2.value ?? "none")
    let { value: unpacked } = h1
    println(unpacked ?? "none")
    let mid: lib.Holder? = h1
    println(mid?.value ?? "none")
    var writable = lib.Holder { value: nil }
    writable.value = "changed"
    println(writable.value ?? "none")
    let xs = lib.list()
    println(xs.len(), xs[0] ?? "-", xs[1] ?? "-")
    let ys = lib.echo(lib.nested())
    let m = lib.echoMap({"key": "present", "empty": nil})
    for (key, item) in m {
        if key == "key" { println(item ?? "absent") }
    }
    println(ys.len(), ys[0][0] ?? 0 - 1, ys[0][1] ?? 0 - 2, ys[1].len())
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // yes ?
 // x none
 // none yes
 // set none
 // set
 // set
 // changed
 // 2 a -
 // present
 // 2 1 -2 0
}
`})
}

func TestGoMultiMethodInterfaceDiagnostics(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "helper/go.mod"), "module example.local/diaghelper\n\ngo 1.23\n")
	put(t, filepath.Join(root, "helper/helper.go"), `package helper

type Processor interface {
    Name() string
    Run(v int) (int, error)
}

func Describe(p Processor) string { return p.Name() }
`)
	put(t, filepath.Join(root, "go.mod"), `module example.local/diagmain

go 1.23

require example.local/diaghelper v0.0.0

replace example.local/diaghelper => ./helper
`)
	put(t, filepath.Join(root, "main.gofa"), `import "example.local/diaghelper" as h

pub struct Worker {
    pub fn name() -> int => 1
    pub fn run(v: int) -> int throws => v
}

fn main() {
    println(h.Describe(Worker {}))
}
`)
	p, err := NewProject(root, false)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Load(".")
	if err == nil || !strings.Contains(err.Error(), "h.Processor") {
		t.Fatalf("expected interface mismatch diagnostic, got %v", err)
	}
	for _, d := range Diagnostics(err) {
		if d.Code != "gofa.semantic-error" || !strings.Contains(d.File, "main.gofa") {
			t.Fatalf("unexpected diagnostic: %+v", d)
		}
	}
}

func TestCopyRejectsSameFile(t *testing.T) {
	bin := compileStandaloneBinary(t, `import std "io"
import std "context"
fn main() throws {
    let first = io.copyFile("src", "dst") catch err { -1 }
    let second = io.copyFileContext(context.background(), "src", "dst") catch err { -1 }
    let third = io.copyFile(".", "dst") catch err { -1 }
    let fourth = io.copyFileContext(context.background(), ".", "dst") catch err { -1 }
    println(first, second, third, fourth)
}
`)
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	put(t, src, "original")
	if err := os.Link(src, filepath.Join(dir, "dst")); err != nil {
		t.Skip(err)
	}
	out, stderr, code := runProgram(t, bin, dir, nil, nil, "")
	data, err := os.ReadFile(src)
	if code != 0 || out != "-1 -1 -1 -1\n" || stderr != "" || err != nil || string(data) != "original" {
		t.Fatalf("copy results %q %q %d, source %q %v", out, stderr, code, data, err)
	}
}

func TestJSONEncodingDepth(t *testing.T) {
	bin := compileStandaloneBinary(t, `import std "json"
fn main() throws {
    var value = json.Value.Null
    for i in 0..<128 { value = json.Value.Array([value]) }
    println((json.encode(value)).len())
    let text = json.encode(json.Value.Object({"deep": value})) catch err { "rejected" }
    println(text)
}
`)
	out, stderr, code := runProgram(t, bin, t.TempDir(), nil, nil, "")
	if code != 0 || out != "260\nrejected\n" || stderr != "" {
		t.Fatalf("encode: %q %q %d", out, stderr, code)
	}
}

func TestForeignOptionalEnumAndCatch(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/option\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib/lib.gofa"), `package lib
pub enum Event { Item(text: string?) }
pub fn load(ok: bool) -> string? throws {
    if ok { return "loaded" }
    throw error("missing")
}
`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "lib"
fn show(event: lib.Event) -> string {
    return match event { lib.Event.Item(text) => text ?? "nil" }
}
fn main() {
    println(show(lib.Event.Item("hello")), show(lib.Event.Item(nil)))
    let a = lib.load(true) catch err { "fallback" }
    let b = lib.load(false) catch err { "fallback" }
    let c = lib.load(false) catch err { nil }
    println(a ?? "-", b ?? "-", c ?? "-")
}
`)
	runGenerated(t, runProject(t, root, false), map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // hello nil
 // loaded fallback -
}
`})
}
