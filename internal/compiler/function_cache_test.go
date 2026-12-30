package compiler

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFunctionLevelIncrementalCache(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "main.gofa")
	put(t, filepath.Join(root, "go.mod"), "module example.org/fncache\n\ngo 1.23\n")
	base := `fn helper(a: int) -> int {
    return a + 1
}
fn label(a: int) -> string {
    if a > 0 {
        return "pos"
    }
    return "neg"
}
fn main() {
    println(helper(1), label(2))
}
`
	put(t, file, base)
	checker := &Checker{ctx: context.Background()}
	generate := func() string {
		t.Helper()
		p, err := checker.prepare(root, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.Load(p.Target); err != nil {
			t.Fatal(err)
		}
		return string(p.Files["gofa.go"])
	}
	first := generate()
	if !strings.Contains(first, `return "pos"`) {
		t.Fatalf("unexpected generated output:\n%s", first)
	}
	firstMisses := checker.resolver.functionCacheMisses
	firstHits := checker.resolver.functionCacheHits
	if firstMisses < 3 || firstHits != 0 {
		t.Fatalf("cold cache: hits=%d misses=%d", firstHits, firstMisses)
	}

	// Change only label's body. helper and main keep their exact positions and
	// source, so their generated functions come from the function cache.
	put(t, file, strings.Replace(base, `return "pos"`, `return "positive"`, 1))
	second := generate()
	if !strings.Contains(second, `return "positive"`) || strings.Contains(second, `return "pos"`) {
		t.Fatalf("stale generated output:\n%s", second)
	}
	if hits := checker.resolver.functionCacheHits - firstHits; hits < 2 {
		t.Fatalf("expected at least 2 cached functions after editing label, got %d hits", hits)
	}
	if misses := checker.resolver.functionCacheMisses - firstMisses; misses != 1 {
		t.Fatalf("expected only label to regenerate, got %d misses", misses)
	}

	// A package-level declaration change invalidates every function snapshot.
	beforeHits := checker.resolver.functionCacheHits
	put(t, filepath.Join(root, "extra.gofa"), "package main\nconst bonus: int = 7\n")
	third := generate()
	if !strings.Contains(third, "const bonus int = 7") {
		t.Fatalf("missing const in generated output:\n%s", third)
	}
	if checker.resolver.functionCacheHits != beforeHits {
		t.Fatalf("declaration change reused stale function snapshots: %d new hits", checker.resolver.functionCacheHits-beforeHits)
	}
}

func TestFunctionCacheDoesNotStoreAdapterFunctions(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/fncacheadapter\n\ngo 1.23\n")
	put(t, filepath.Join(root, "adapter", "adapter.go"), `package adapter
type Mapper interface{ Map(string) string }
func Run(m Mapper, s string) string { return m.Map(s) }
`)
	base := `import "example.org/fncacheadapter/adapter"
fn helper() -> int { return 1 }
fn main() { println(adapter.Run(s => s + "!", "hi"), helper()) }
fn tail() -> int { return 1 }
`
	put(t, filepath.Join(root, "main.gofa"), base)
	checker := &Checker{ctx: context.Background()}
	generate := func() string {
		t.Helper()
		p, err := checker.prepare(root, false, nil)
		if err != nil {
			t.Fatal(err)
		}
		if err = p.Load(p.Target); err != nil {
			t.Fatal(err)
		}
		return string(p.Files["gofa.go"])
	}
	_ = generate()
	hits, misses := checker.resolver.functionCacheHits, checker.resolver.functionCacheMisses
	put(t, filepath.Join(root, "main.gofa"), strings.Replace(base, "fn tail() -> int { return 1 }", "fn tail() -> int { return 2 }", 1))
	if out := generate(); !strings.Contains(out, "return 2") {
		t.Fatalf("updated tail missing:\n%s", out)
	}
	// helper is reused; main used a callback adapter and is never cached, so it
	// must regenerate on every compilation together with the changed tail.
	if got := checker.resolver.functionCacheHits - hits; got != 1 {
		t.Fatalf("function cache hits = %d, want 1 (only helper)", got)
	}
	if got := checker.resolver.functionCacheMisses - misses; got != 2 {
		t.Fatalf("function cache misses = %d, want 2 (main and tail)", got)
	}
}

func TestFunctionCacheExistsOnDisk(t *testing.T) {
	// Guard against accidental removal of the source digest path.
	src := "fn a() -> int => 1\nfn b() -> int => 2\n"
	dir := t.TempDir()
	file := filepath.Join(dir, "main.gofa")
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	unit, err := parseUnit(file, strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if len(unit.funcs) != 2 || unit.funcs[0].digest == "" || unit.funcs[1].digest == "" {
		t.Fatalf("functions missing source digests: %+v", unit.funcs)
	}
	if len(unit.declDigests) != 1 || unit.declDigests[0] == "" {
		t.Fatalf("missing declaration digest: %+v", unit.declDigests)
	}
}

func TestIncrementalMatchesCleanAfterRecovery(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "main.gofa")
	put(t, filepath.Join(root, "go.mod"), "module example.org/recovery\n\ngo 1.23\n")
	warm := &Checker{ctx: context.Background()}
	generate := func(c *Checker, src string) string {
		t.Helper()
		p, err := c.prepare(root, false, map[string][]byte{file: []byte(src)})
		if err == nil {
			err = p.Load(p.Target)
		}
		if err != nil {
			t.Fatal(err)
		}
		return string(p.MappedFiles["gofa.go"])
	}
	for _, body := range []string{"return xs.sum()", "return 1", "return xs.len()", "return xs.sum()"} {
		src := "fn total(xs: List<int>) -> int { " + body + " }\nfn main() { println(total([1, 2])) }\n"
		put(t, file, src)
		if got, want := generate(warm, src), generate(&Checker{ctx: context.Background()}, src); got != want {
			t.Fatalf("after %s, incremental:\n%s\nclean:\n%s", body, got, want)
		}
		for _, bad := range []string{"fn main( {", "fn main() { missing() }"} {
			if err := warm.Check(file, map[string][]byte{file: []byte(bad)}); err == nil {
				t.Fatalf("accepted %s", bad)
			}
		}
	}
	if warm.resolver.functionCacheHits == 0 {
		t.Fatal("expected function reuse")
	}
}
