package compiler

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"

	"gofa/internal/version"
)

// Each package has one replaceable snapshot per production/test variant.
// Only generated fragments are persisted. Types always come from this check.
// Below this size the cost of creating a file dominates short CLI runs.
const minSnapshotFunctions = 128

func snapshotEnabled(n int) bool {
	if n == 0 || n > functionCacheLimit {
		return false
	}
	switch os.Getenv("GOFA_FUNCTION_CACHE") {
	case "off":
		return false
	case "on":
		return true
	default:
		return n >= minSnapshotFunctions
	}
}

const maxFunctionFile = 16 << 20

type functionDisk struct {
	path, namespace   string
	previous, current map[string]*functionCacheEntry
	dirty             bool
}

// CacheRoot is shared by the CLI, the language server and gofa cache clean.
func CacheRoot() string {
	if dir := os.Getenv("GOFA_CACHE_DIR"); dir != "" {
		return dir
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gofa", "build")
}

// Include local rebuilds even when the public version hasn't changed.
var compilerIdentity = sync.OnceValue(func() string {
	exe, err := os.Executable()
	if err != nil {
		return ""
	}
	info, err := os.Stat(exe)
	if err != nil {
		return ""
	}
	return fmt.Sprintf("fn3/%s/%s/%s/%s/%s/%d/%d", version.Compiler, runtime.Version(), runtime.GOOS, runtime.GOARCH, exe, info.Size(), info.ModTime().UnixNano())
})

func (c *compiler) openFunctionDisk(dir, pkg string, prog program, opts compileOptions) {
	if opts.cacheDir == "" || c.funcContext == "" || len(prog.funcs) == 0 || len(prog.funcs) > functionCacheLimit || compilerIdentity() == "" {
		return
	}
	test := slices.ContainsFunc(prog.funcs, func(f *function) bool { return f.test != "" })
	abs, err := filepath.Abs(dir)
	if err != nil {
		return
	}
	id := fmt.Sprintf("%x", sha256.Sum256([]byte(fmt.Sprintf("%s\x00%s\x00%t", abs, pkg, test))))
	path := filepath.Join(opts.cacheDir, id[:2], id+".fn")
	r := c.resolver
	if opts.overlay {
		// Never publish editor overlays or reread disk on every keystroke.
		if r.diskRead[path] {
			return
		}
		if r.diskRead == nil {
			r.diskRead = map[string]bool{}
		}
		r.diskRead[path] = true
	}
	d := &functionDisk{path: path}
	if !opts.overlay {
		d.current = make(map[string]*functionCacheEntry, len(prog.funcs))
	}
	c.disk = d
	// The compiler's Go export paths are content-addressed by the Go toolchain.
	// Include them in the disk namespace, without perturbing in-memory keys.
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00%s\x00%s\x00", compilerIdentity(), id, c.funcContext)
	for _, name := range slices.Sorted(maps.Keys(r.exports)) {
		fmt.Fprintf(h, "%s\x00%s\x00", name, r.exports[name])
	}
	d.namespace = fmt.Sprintf("%x", h.Sum(nil))
	d.previous = d.read()
}

func (d *functionDisk) read() map[string]*functionCacheEntry {
	info, err := os.Lstat(d.path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxFunctionFile || info.Size() <= sha256.Size {
		return nil
	}
	f, err := os.Open(d.path)
	if err != nil {
		return nil
	}
	defer f.Close()
	data := make([]byte, info.Size())
	if _, err = io.ReadFull(f, data); err != nil {
		return nil
	}
	payload := data[sha256.Size:]
	sum := sha256.New()
	io.WriteString(sum, d.namespace)
	sum.Write(payload)
	if !bytes.Equal(data[:sha256.Size], sum.Sum(nil)) {
		return nil
	}
	return decodeSnapshot(payload)
}

func (d *functionDisk) save() {
	if d == nil || !d.dirty || len(d.current) == 0 {
		return
	}
	payload := encodeSnapshot(d.current)
	if payload == nil {
		return
	}
	sum := sha256.New()
	io.WriteString(sum, d.namespace)
	sum.Write(payload)
	dir := filepath.Dir(d.path)
	if os.MkdirAll(dir, 0700) != nil {
		return
	}
	f, err := os.CreateTemp(dir, ".gofa-fn-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(sum.Sum(nil))
	if err == nil {
		_, err = f.Write(payload)
	}
	if closeErr := f.Close(); err == nil && closeErr == nil {
		_ = os.Rename(f.Name(), d.path)
	}
}

// FunctionCacheRoot respects the function-only opt-out for CLI and LSP.
func FunctionCacheRoot() string {
	if os.Getenv("GOFA_FUNCTION_CACHE") == "off" {
		return ""
	}
	return CacheRoot()
}
