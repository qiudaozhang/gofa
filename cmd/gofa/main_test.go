package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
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

func TestTestResultCache(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOFA_CACHE_DIR", filepath.Join(root, "cache"))
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.org/testcache\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(root, "main.gofa"), `fn main() {}
fn value() -> int => 1
`)
	fixture := filepath.Join(root, "fixture.txt")
	writeTestFile(t, fixture, "one")
	counter := filepath.Join(t.TempDir(), "counter.txt")
	writeTestFile(t, filepath.Join(root, "main_test.gofa"), `import std "fs"
import std "text"
test "counter" {
    let current = fs.readText(`+strconv.Quote(counter)+`) catch err { "0" }
    let n = text.parseInt(current) catch err { 0 }
    fs.writeText(`+strconv.Quote(counter)+`, text.formatInt(n + 1))
}
test "fixture" {
    assert text.trimSpace(fs.readText("fixture.txt")) == "one"
}
`)
	readCounter := func() string {
		t.Helper()
		data, err := os.ReadFile(counter)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	hits, misses := testCacheHits.Load(), testCacheMisses.Load()
	if err := execute([]string{"test", root}); err != nil {
		t.Fatal(err)
	}
	if testCacheMisses.Load() != misses+1 || testCacheHits.Load() != hits {
		t.Fatalf("first run counters: hits %d->%d misses %d->%d", hits, testCacheHits.Load(), misses, testCacheMisses.Load())
	}
	if got := readCounter(); got != "1" {
		t.Fatalf("first run counter = %q", got)
	}
	if err := execute([]string{"test", root}); err != nil {
		t.Fatal(err)
	}
	if testCacheHits.Load() != hits+1 || testCacheMisses.Load() != misses+1 {
		t.Fatalf("cached run counters: hits %d->%d misses %d->%d", hits, testCacheHits.Load(), misses, testCacheMisses.Load())
	}
	if got := readCounter(); got != "1" {
		t.Fatalf("cached run executed test: counter = %q", got)
	}
	// A fixture change invalidates the cache even though generated Go sources
	// did not change. The failing fixture assertion is not cached.
	writeTestFile(t, fixture, "two")
	if err := execute([]string{"test", root}); err == nil {
		t.Fatal("fixture change reused stale result")
	}
	if testCacheMisses.Load() != misses+2 || testCacheHits.Load() != hits+1 {
		t.Fatalf("fixture miss counters: hits %d->%d misses %d->%d", hits, testCacheHits.Load(), misses, testCacheMisses.Load())
	}
	if got := readCounter(); got != "2" {
		t.Fatalf("fixture miss did not rerun test: counter = %q", got)
	}
	// Restoring the fixture reuses the original successful entry.
	writeTestFile(t, fixture, "one")
	if err := execute([]string{"test", root}); err != nil {
		t.Fatal(err)
	}
	if testCacheHits.Load() != hits+2 || testCacheMisses.Load() != misses+2 {
		t.Fatalf("restored run counters: hits %d->%d misses %d->%d", hits, testCacheHits.Load(), misses, testCacheMisses.Load())
	}
	if got := readCounter(); got != "2" {
		t.Fatalf("restored fixture executed test: counter = %q", got)
	}
	// --no-cache bypasses both reading and storing.
	if err := execute([]string{"test", "--no-cache", root}); err != nil {
		t.Fatal(err)
	}
	if testCacheHits.Load() != hits+2 || testCacheMisses.Load() != misses+2 {
		t.Fatalf("no-cache changed counters: hits %d->%d misses %d->%d", hits, testCacheHits.Load(), misses, testCacheMisses.Load())
	}
	if got := readCounter(); got != "3" {
		t.Fatalf("no-cache did not run test: counter = %q", got)
	}
}

func TestTestResultCacheCLIReplaysOutput(t *testing.T) {
	root := t.TempDir()
	bin := buildCLI(t)
	cacheDir := filepath.Join(root, "cache")
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.org/testcachecli\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(root, "main.gofa"), "fn main() {}\n")
	writeTestFile(t, filepath.Join(root, "main_test.gofa"), `test "passes" {
    assert 1 + 1 == 2
}
`)
	env := []string{"GOFA_CACHE_DIR=" + cacheDir}
	first, err := runCLI(t, bin, root, env, "test", ".")
	if err != nil || !strings.Contains(first, "PASS") || !strings.Contains(first, "ok") {
		t.Fatalf("first test run: %v: %s", err, first)
	}
	second, err := runCLI(t, bin, root, env, "test", ".")
	if err != nil || second != first {
		t.Fatalf("cached test run: %v: %q want %q", err, second, first)
	}
	// Changing test source must miss the cache and update output.
	writeTestFile(t, filepath.Join(root, "main_test.gofa"), `test "updated" {
    assert 2 + 2 == 4
}
`)
	third, err := runCLI(t, bin, root, env, "test", ".")
	if err != nil || !strings.Contains(third, "updated") || third == second {
		t.Fatalf("updated test run: %v: %s", err, third)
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

func TestBuildReplace(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOFA_CACHE_DIR", filepath.Join(root, "cache"))
	src := filepath.Join(root, "main.gofa")
	out := testExe(filepath.Join(root, "app"))
	writeTestFile(t, src, "fn main() { println(1) }")
	args := []string{"build", "--replace", "-o", out, src}
	if execute([]string{"build", "--replace", src}) == nil {
		t.Fatal("implicit target accepted")
	}
	writeTestFile(t, out, "user data")
	if execute(args) == nil {
		t.Fatal("non-binary target accepted")
	}
	if data, err := os.ReadFile(out); err != nil || string(data) != "user data" {
		t.Fatal("changed unrelated file")
	}
	if err := os.Remove(out); err != nil {
		t.Fatal(err)
	}
	if err := execute(args); err != nil {
		t.Fatal(err)
	}
	link := testExe(filepath.Join(root, "link"))
	if err := os.Symlink(out, link); err == nil {
		if execute([]string{"build", "--replace", "-o", link, src}) == nil {
			t.Fatal("symlink accepted")
		}
	}
	if execute([]string{"build", "-o", out, src}) == nil {
		t.Fatal("default build replaced output")
	}
	check := func(want string) {
		t.Helper()
		if got, err := exec.Command(out).CombinedOutput(); err != nil || string(got) != want+"\n" {
			t.Fatalf("want %s, got %q: %v", want, got, err)
		}
	}
	for _, value := range []string{"2", "1", "3"} {
		writeTestFile(t, src, "fn main() { println("+value+") }")
		build := args
		if value == "3" {
			build = []string{"build", "--no-cache", "--replace", "-o", out, src}
		}
		if err := execute(build); err != nil {
			t.Fatal(err)
		}
		check(value)
	}
	writeTestFile(t, src, "fn main() { missing() }")
	if execute(args) == nil {
		t.Fatal("invalid source accepted")
	}
	check("3")
}

func TestRunProgramArguments(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOFA_CACHE_DIR", filepath.Join(root, "cache"))
	bin := buildCLI(t)
	writeTestFile(t, filepath.Join(root, "main.gofa"), `import std "os"
fn main() {
    let args = os.args()
    println(args.len(), args[1], args[2], args[3].byteLen())
}`)
	for _, flag := range []string{"--first", "--no-cache"} {
		got, err := runCLI(t, bin, root, nil, "run", "main.gofa", "--", flag, "a b", "")
		if err != nil || got != "4 "+flag+" a b 0\n" {
			t.Fatalf("run arguments: %q %v", got, err)
		}
	}
	if _, err := runCLI(t, bin, root, nil, "run", "main.gofa", "extra"); err == nil {
		t.Fatal("accepted extra input without separator")
	}
}

func TestSummaryExample(t *testing.T) {
	bin := buildCLI(t)
	input := filepath.Join(t.TempDir(), "test events.jsonl")
	run := func() (string, error) {
		return runCLI(t, bin, ".", nil, "run", "../../examples/testsummary.gofa", "--", input)
	}
	if _, err := run(); err == nil {
		t.Fatal("missing file accepted")
	}
	writeTestFile(t, input, `{"Action":"pass","Test":"A"}
{"Action":"pass","Package":"pkg"}
{"Action":"fail","Test":"B"}
{"Action":"skip","Test":"C"}
`)
	if out, err := run(); err != nil || out != "pass=1 fail=1 skip=1\n" {
		t.Fatalf("test summary: %q %v", out, err)
	}
	writeTestFile(t, input, "\n{bad}\n")
	if out, err := run(); err == nil || !strings.Contains(out, "test events.jsonl:2:") {
		t.Fatalf("bad input: %q %v", out, err)
	}
}

func TestSourceLevelCoverage(t *testing.T) {
	root := t.TempDir()
	bin := buildCLI(t)
	cache := filepath.Join(root, "cache")
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.org/sourcecov\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(root, "main.gofa"), "fn main() {}\n")
	writeTestFile(t, filepath.Join(root, "lib", "lib.gofa"), `package lib
pub fn classify(n: int) -> string {
    if n < 0 {
        return "neg"
    }
    if n == 0 {
        return "zero"
    }
    return "pos"
}
pub fn doubled(xs: List<int>) -> int {
    return xs.map(x => x * 2).sum()
}
`)
	writeTestFile(t, filepath.Join(root, "lib", "lib_test.gofa"), `package lib
test "positive" {
    assert classify(1) == "pos"
    assert doubled([1, 2]) == 6
}
`)
	env := []string{"GOFA_CACHE_DIR=" + cache}
	first, err := runCLI(t, bin, root, env, "test", "-cover", "./...")
	if err != nil {
		t.Fatalf("%v: %s", err, first)
	}
	for _, want := range []string{
		"coverage:",
		"Gofa source coverage:",
		"lib/lib.gofa: 66.7% (4/6 lines)",
		"main.gofa: 0.0% (0/1 lines)",
		"total: 57.1% (4/7 lines)",
	} {
		if !strings.Contains(first, want) {
			t.Fatalf("coverage output missing %q:\n%s", want, first)
		}
	}
	for _, unwanted := range []string{"lib_test.gofa:", "gofa.go:", "__gofa_std"} {
		if strings.Contains(first, unwanted) {
			t.Fatalf("coverage output included %q:\n%s", unwanted, first)
		}
	}
	// Cached coverage replay must keep the Gofa source report.
	second, err := runCLI(t, bin, root, env, "test", "-cover", "./...")
	if err != nil || second != first {
		t.Fatalf("cached coverage run: %v: %q want %q", err, second, first)
	}
}

func TestBeta7CoverageAndAssertionDetails(t *testing.T) {
	root := t.TempDir()
	bin := buildCLI(t)
	writeTestFile(t, filepath.Join(root, "go.mod"), "module example.org/coverage\n\ngo 1.23\n")
	writeTestFile(t, filepath.Join(root, "main.gofa"), `fn main() {}
fn next(mut x: int) -> int { x = x + 1 return x }`)
	file := filepath.Join(root, "main_test.gofa")
	writeTestFile(t, file, `test "once" {
    var n = 0
    assert next(mut n) == 1
    assert n == 1
}`)
	out, err := runCLI(t, bin, root, nil, "test", "-cover", "./...")
	if err != nil || !strings.Contains(out, "coverage:") || !strings.Contains(out, "% of statements") {
		t.Fatalf("%v: %s", err, out)
	}
	writeTestFile(t, file, `test "difference" {
    var n = 0
    assert next(mut n) == 42
}`)
	out, err = runCLI(t, bin, root, nil, "test", ".")
	if err == nil || !strings.Contains(out, "got:  1") || !strings.Contains(out, "want: 42") || !strings.Contains(out, "main_test.gofa:3:") {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestCacheTracksTestOnlyReplacement(t *testing.T) {
	root := t.TempDir()
	mod := filepath.Join(root, "app")
	dep := filepath.Join(root, "dep")
	writeTestFile(t, filepath.Join(mod, "go.mod"), "module example.org/app\n\ngo 1.23\nrequire example.org/dep v0.0.0\nreplace example.org/dep => ../dep\n")
	writeTestFile(t, filepath.Join(mod, "app_test.go"), "package app\nimport _ \"example.org/dep\"\n")
	writeTestFile(t, filepath.Join(dep, "go.mod"), "module example.org/dep\n\ngo 1.23\n")
	key := func(value string) string {
		t.Helper()
		writeTestFile(t, filepath.Join(dep, "dep.go"), "package dep\nconst Value = "+value+"\n")
		k, err := testResultCacheKey(mod, ".", mod, false, false)
		if err != nil {
			t.Fatal(err)
		}
		return k
	}
	if key("1") == key("2") {
		t.Fatal("stale cache after test-only dependency changed")
	}
}

func TestRunFilterAndFailfast(t *testing.T) {
	bin, root := buildCLI(t), t.TempDir()
	mustWrite(t, filepath.Join(root, "go.mod"), "module example.org/filters\n\ngo 1.23\n")
	mustWrite(t, filepath.Join(root, "suite_test.gofa"), `package suite
test "first" { assert false }
test "充值 / A+B" { println("selected-marker") }
test "last" { println("last-marker") }
`)
	run := func(args ...string) (string, error) {
		return runCLI(t, bin, root, []string{"GOFA_CACHE_DIR=" + filepath.Join(root, "cache")}, append([]string{"test"}, args...)...)
	}
	if out, err := run("-run", `^充值 / A\+B$`, "-cover", "./..."); err != nil || !strings.Contains(out, "selected-marker") || strings.Contains(out, "last-marker") {
		t.Fatalf("%v: %s", err, out)
	}
	if out, err := run("-run", "["); err == nil || !strings.Contains(out, "invalid -run") {
		t.Fatalf("%v: %s", err, out)
	}
	if out, err := run("-failfast"); err == nil || strings.Contains(out, "selected-marker") || !strings.Contains(out, "TestGofa/first") {
		t.Fatalf("%v: %s", err, out)
	}
	if out, err := run(); err == nil || !strings.Contains(out, "last-marker") {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestCouponValidationStopsSideEffects(t *testing.T) {
	root := t.TempDir()
	mustWrite(t, filepath.Join(root, "go.mod"), "module example.org/coupon\n\ngo 1.23\n")
	mustWrite(t, filepath.Join(root, "coupon.gofa"), `package coupon
fn validate(remaining: int) -> int throws {
    if remaining <= 0 { throw error("claim limit") }
    return remaining
}
fn claim(remaining: int) -> int throws {
    discard validate(remaining)
    println("issued")
    return remaining - 1
}
`)
	mustWrite(t, filepath.Join(root, "coupon_test.gofa"), `package coupon
test "超限禁止发券" {
    expectThrow claim(0) catch err { println(err) }
}
test "正常发券" {
    assert claim(1) == 0
}
`)
	out, err := runCLI(t, buildCLI(t), root, nil, "test", "--no-cache", ".")
	if err != nil || strings.Count(out, "issued") != 1 || !strings.Contains(out, "claim limit") {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestPersistentFunctionCacheCLI(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	t.Setenv("GOFA_CACHE_DIR", cache)
	t.Setenv("GOFA_FUNCTION_CACHE", "")
	mustWrite(t, filepath.Join(root, "go.mod"), "module example.org/fncli\n\ngo 1.23\n")
	file := filepath.Join(root, "main.gofa")
	mustWrite(t, file, "fn main() throws { println(1) }\n")
	checkFiles := func(n int) {
		t.Helper()
		found, err := filepath.Glob(filepath.Join(cache, "*", "*.fn"))
		if err != nil || len(found) != n {
			t.Fatalf("cache: %v, %v; want %d", found, err, n)
		}
	}
	for _, target := range []string{root, file} {
		t.Setenv("GOFA_FUNCTION_CACHE", "")
		if err := execute([]string{"check", target}); err != nil {
			t.Fatal(err)
		}
		checkFiles(0)
		t.Setenv("GOFA_FUNCTION_CACHE", "on")
		for _, cmd := range []string{"check", "emit"} {
			if err := execute([]string{cmd, "--no-cache", target}); err != nil {
				t.Fatal(err)
			}
			checkFiles(0)
		}
		if err := execute([]string{"check", target}); err != nil {
			t.Fatal(err)
		}
		checkFiles(1)
		if err := execute([]string{"emit", target}); err != nil {
			t.Fatal(err)
		}
		checkFiles(1)
		if err := execute([]string{"cache", "clean"}); err != nil {
			t.Fatal(err)
		}
		checkFiles(0)
	}
	t.Setenv("GOFA_FUNCTION_CACHE", "off")
	if err := execute([]string{"check", root}); err != nil {
		t.Fatal(err)
	}
	checkFiles(0)
}

func TestLintOptIn(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "main.gofa")
	for name, src := range map[string]string{"go.mod": "module example.org/lint\n\ngo 1.23\n", "main.gofa": `import "strconv"
fn main() { n, _ := strconv.Atoi("bad") println(n) }`, "main_test.gofa": `test "bad" { expectThrow strconv.Atoi("bad") }`} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		args            []string
		warnings, hints int
	}{
		{[]string{"check", file}, 0, 0},
		{[]string{"check", "--lint", file}, 1, 0},
		{[]string{"check", "--lint", root}, 1, 0},
		{[]string{"check", "--lint", "--tests", filepath.Join(root, "...")}, 1, 1},
	} {
		log, err := os.CreateTemp(t.TempDir(), "stderr")
		if err != nil {
			t.Fatal(err)
		}
		func() {
			old := os.Stderr
			defer func() { os.Stderr = old; log.Close() }()
			os.Stderr = log
			err = execute(tc.args)
		}()
		data, readErr := os.ReadFile(log.Name())
		if err != nil || readErr != nil || strings.Count(string(data), "warning [gofa.ignored-go-error]") != tc.warnings || strings.Count(string(data), "hint [gofa.migrate-expectThrow]") != tc.hints {
			t.Fatalf("%v: %v %v %s", tc.args, err, readErr, data)
		}
	}
}
