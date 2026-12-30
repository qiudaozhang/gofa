package compiler

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func loadSnapshot(t testing.TB, dir, cache string, check bool) *Project {
	t.Helper()
	p, err := NewProject(dir, false)
	if err != nil {
		t.Fatal(err)
	}
	p.FunctionCacheDir = cache
	p.CheckOnly = check
	if err = p.Load(p.Target); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestFunctionCacheAcrossProcesses(t *testing.T) {
	if dir := os.Getenv("GOFA_TEST_DISK_CHILD"); dir != "" {
		p := loadSnapshot(t, dir, FunctionCacheRoot(), false)
		clean := loadSnapshot(t, dir, "", false)
		if !bytes.Equal(p.MappedFiles["gofa.go"], clean.MappedFiles["gofa.go"]) || !bytes.Equal(p.Files["gofa.go"], clean.Files["gofa.go"]) {
			t.Fatalf("replay differs from clean build:\n%s", p.Files["gofa.go"])
		}
		fmt.Printf("disk=%d misses=%d\n", p.imp.functionDiskHits, p.imp.functionCacheMisses)
		return
	}
	root, cache := t.TempDir(), t.TempDir()
	t.Setenv("GOFA_CACHE_DIR", cache)
	t.Setenv("GOFA_FUNCTION_CACHE", "on")
	t.Setenv("GOWORK", "off")
	put(t, filepath.Join(root, "go.mod"), "module example.org/snapshot\n\ngo 1.23\n")
	file := filepath.Join(root, "main.gofa")
	src := `fn value() => 1
fn sum(xs: List<int>) -> int => xs.sum()
fn fail() throws { throw error("bad") }
fn main() throws {
    println(sum([value(), 2]))
    fail() catch err { throw wrap(err, "context") }
}
`
	put(t, file, src)
	run := func(hits, misses int) {
		t.Helper()
		cmd := exec.Command(os.Args[0], "-test.run=^TestFunctionCacheAcrossProcesses$")
		cmd.Env = append(os.Environ(), "GOFA_TEST_DISK_CHILD="+root)
		out, err := cmd.CombinedOutput()
		if err != nil || !strings.Contains(string(out), fmt.Sprintf("disk=%d misses=%d", hits, misses)) {
			t.Fatalf("%v: %s", err, out)
		}
	}
	run(0, 4)
	run(4, 0)
	put(t, file, strings.Replace(src, "=> 1", "=> 2", 1))
	run(3, 1)
	put(t, filepath.Join(root, "go.mod"), "module example.org/snapshot\n\ngo 1.23\n// modified\n")
	run(0, 4)
	run(4, 0)
	files, _ := filepath.Glob(filepath.Join(cache, "*", "*.fn"))
	if len(files) != 1 {
		t.Fatalf("expected one replaceable snapshot, got %v", files)
	}
	put(t, files[0], "truncated snapshot")
	run(0, 4)
	run(4, 0)
	data, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	data[len(data)-1] ^= 1
	if err = os.WriteFile(files[0], data, 0600); err != nil {
		t.Fatal(err)
	}
	run(0, 4)
	t.Setenv("GOFA_FUNCTION_CACHE", "off")
	put(t, file, src)
	before, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	run(0, 0) // Disabled CLI caching skips lookup entirely.
	if after, err := os.ReadFile(files[0]); err != nil || !bytes.Equal(before, after) {
		t.Fatalf("disabled cache changed the snapshot: %v", err)
	}
}

func TestDiskSnapshotDependencyAndOverlay(t *testing.T) {
	root, cache := t.TempDir(), t.TempDir()
	t.Setenv("GOFA_CACHE_DIR", cache)
	t.Setenv("GOFA_FUNCTION_CACHE", "on")
	put(t, filepath.Join(root, "go.mod"), "module example.org/dep\n\ngo 1.23\n")
	dep := filepath.Join(root, "lib", "value.gofa")
	put(t, dep, "package lib\npub fn value() -> int => 1\n")
	file := filepath.Join(root, "main.gofa")
	src := "import gofa \"lib\"\nfn main() { println(lib.value()) }\n"
	put(t, file, src)
	loadSnapshot(t, root, cache, false)
	if got := loadSnapshot(t, root, cache, false).imp.functionDiskHits; got != 2 {
		t.Fatalf("disk hits=%d", got)
	}
	put(t, dep, "package lib\npub fn value() -> int => 2\n")
	if got := loadSnapshot(t, root, cache, false).imp.functionDiskHits; got != 0 {
		t.Fatalf("dependency change reused %d functions", got)
	}
	checker := new(Checker)
	if err := checker.Check(file, map[string][]byte{file: []byte(strings.Replace(src, "lib.value()", "lib.value() + 42", 1))}); err != nil {
		t.Fatal(err)
	}
	if got := loadSnapshot(t, root, cache, false).imp.functionDiskHits; got != 2 {
		t.Fatalf("editor overwrote persisted code: %d", got)
	}
	badDir := filepath.Join(cache, "blocked")
	put(t, badDir, "file")
	if got := loadSnapshot(t, root, badDir, false).imp.functionDiskHits; got != 0 {
		t.Fatal(got)
	}
}

func BenchmarkProjectCheck(b *testing.B) {
	b.Setenv("GOFA_FUNCTION_CACHE", "on")
	dir, cache := b.TempDir(), b.TempDir()
	var src strings.Builder
	src.WriteString("package suite\n")
	for i := 0; i < 128; i++ {
		fmt.Fprintf(&src, "fn calc%d(x: int) -> int { let y = x + %d return y*y + x }\n", i, i)
	}
	if err := os.WriteFile(filepath.Join(dir, "suite.gofa"), []byte(src.String()), 0600); err != nil {
		b.Fatal(err)
	}
	for _, mode := range []string{"NoDisk", "WarmDisk", "WarmChecker"} {
		b.Run(mode, func(b *testing.B) {
			var c Checker
			file := filepath.Join(dir, "suite.gofa")
			overlay := map[string][]byte{file: []byte(src.String())}
			if mode == "WarmDisk" {
				loadSnapshot(b, dir, cache, true)
			}
			if mode == "WarmChecker" {
				if err := c.Check(file, overlay); err != nil {
					b.Fatal(err)
				}
			}
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				switch mode {
				case "NoDisk":
					loadSnapshot(b, dir, "", true)
				case "WarmDisk":
					if p := loadSnapshot(b, dir, cache, true); p.imp.functionDiskHits != 128 {
						b.Fatal("expected 128 hits")
					}
				case "WarmChecker":
					if err := c.Check(file, overlay); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}

func TestDiskSnapshotConcurrentWriters(t *testing.T) {
	t.Setenv("GOFA_FUNCTION_CACHE", "on")
	dir, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(dir, "go.mod"), "module example.org/writers\n\ngo 1.23\n")
	put(t, filepath.Join(dir, "suite.gofa"), "package suite\nfn calc(x: int) -> int => x+1\n")
	t.Run("writers", func(t *testing.T) {
		for i := 0; i < 6; i++ {
			t.Run(fmt.Sprint(i), func(t *testing.T) { t.Parallel(); loadSnapshot(t, dir, cache, true) })
		}
	})
	p := loadSnapshot(t, dir, cache, true)
	if p.imp.functionDiskHits != 1 {
		t.Fatal("concurrent writes left an unreadable snapshot")
	}
	if err := p.WriteMapped(t.TempDir()); err == nil {
		t.Fatal("check-only project produced empty Go files")
	}
}

func TestDiskSnapshotGoDependency(t *testing.T) {
	t.Setenv("GOFA_FUNCTION_CACHE", "on")
	root, cache := t.TempDir(), t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/godep\n\ngo 1.23\n")
	dep := filepath.Join(root, "lib", "lib.go")
	put(t, dep, "package lib\nfunc Value() int {return 1}\n")
	put(t, filepath.Join(root, "main.gofa"), "import \"example.org/godep/lib\"\nfn main() { println(lib.Value()) }\n")
	loadSnapshot(t, root, cache, false)
	if loadSnapshot(t, root, cache, false).imp.functionDiskHits != 1 {
		t.Fatal("unchanged Go dependency missed")
	}
	put(t, dep, "package lib\nfunc Value() string {return \"ok\"}\n")
	if loadSnapshot(t, root, cache, false).imp.functionDiskHits != 0 {
		t.Fatal("Go export change reused generated code")
	}
}

func BenchmarkSnapshotSizes(b *testing.B) {
	for _, n := range []int{8, 32, 128, 512} {
		b.Run(fmt.Sprint(n), func(b *testing.B) {
			dir, cache := b.TempDir(), b.TempDir()
			var src strings.Builder
			src.WriteString("package suite\n")
			for i := 0; i < n; i++ {
				fmt.Fprintf(&src, "fn calc%d(x: int) -> int { let y = x + %d return y*y + x }\n", i, i)
			}
			if err := os.WriteFile(filepath.Join(dir, "suite.gofa"), []byte(src.String()), 0600); err != nil {
				b.Fatal(err)
			}
			for _, mode := range []string{"off", "on", "auto", "cold"} {
				b.Run(mode, func(b *testing.B) {
					b.Setenv("GOFA_CACHE_DIR", cache)
					if mode == "cold" {
						b.Setenv("GOFA_FUNCTION_CACHE", "on")
					} else {
						b.Setenv("GOFA_FUNCTION_CACHE", mode)
					}
					root := FunctionCacheRoot()
					loadSnapshot(b, dir, root, true)
					b.ReportAllocs()
					files, _ := filepath.Glob(filepath.Join(cache, "*", "*.fn"))
					if mode == "cold" && len(files) != 1 {
						b.Fatal(files)
					}
					b.ResetTimer()
					var p *Project
					for i := 0; i < b.N; i++ {
						if mode == "cold" {
							b.StopTimer()
							if err := os.Remove(files[0]); err != nil {
								b.Fatal(err)
							}
							b.StartTimer()
						}
						p = loadSnapshot(b, dir, root, true)
					}
					b.StopTimer()
					b.ReportMetric(float64(p.imp.functionDiskHits), "hits/op")
					if p.imp.functionDiskHits > 0 {
						files, _ := filepath.Glob(filepath.Join(cache, "*", "*.fn"))
						if len(files) != 1 {
							b.Fatal(files)
						}
						st, err := os.Stat(files[0])
						if err != nil {
							b.Fatal(err)
						}
						b.ReportMetric(float64(st.Size()), "bytes/file")
					}
				})
			}
		})
	}
}

func TestSnapshotPolicy(t *testing.T) {
	dir, cache := t.TempDir(), t.TempDir()
	for _, n := range []int{minSnapshotFunctions - 1, minSnapshotFunctions} {
		var src strings.Builder
		src.WriteString("package suite\n")
		for i := 0; i < n; i++ {
			fmt.Fprintf(&src, "fn calc%d() -> int => %d\n", i, i)
		}
		put(t, filepath.Join(dir, "suite.gofa"), src.String())
		t.Setenv("GOFA_FUNCTION_CACHE", "on")
		loadSnapshot(t, dir, cache, true)
		for _, mode := range []string{"", "auto", "off", "on"} {
			t.Setenv("GOFA_FUNCTION_CACHE", mode)
			p := loadSnapshot(t, dir, cache, true)
			want := n
			if mode == "off" || (mode != "on" && n < minSnapshotFunctions) {
				want = 0
			}
			if p.imp.functionDiskHits != want || p.imp.functionCacheMisses != 0 {
				t.Fatalf("%d/%q hits=%d misses=%d", n, mode, p.imp.functionDiskHits, p.imp.functionCacheMisses)
			}
		}
	}
}
