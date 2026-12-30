package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
)

const (
	buildCacheVersion = "gofa-build-cache-v2"
	testCacheVersion  = "gofa-test-cache-v2"
	maxTestCacheBytes = 16 << 20
)

var (
	binaryCacheHits   atomic.Int64
	binaryCacheMisses atomic.Int64
	testCacheHits     atomic.Int64
	testCacheMisses   atomic.Int64
)

func binaryCacheRoot() string {
	if dir := os.Getenv("GOFA_CACHE_DIR"); dir != "" {
		return dir
	}
	dir, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(dir, "gofa", "build")
}

func cachedBinaryPath(key string) string {
	root := binaryCacheRoot()
	if root == "" || key == "" {
		return ""
	}
	return filepath.Join(root, key[:2], key+".bin")
}

func cachedTestPath(key string) string {
	root := binaryCacheRoot()
	if root == "" || key == "" {
		return ""
	}
	return filepath.Join(root, key[:2], key+".test")
}

// binaryCacheKey identifies a compiled binary by the generated module
// contents, module manifests, selected dependency files, Go toolchain version
// and target environment. The random temporary build directory is not part of
// the key.
func binaryCacheKey(tmp, target string) (string, error) {
	return cacheKey(buildCacheVersion, tmp, target, "", false, false)
}

// testResultCacheKey also covers the source module tree so fixture and data
// files read by tests invalidate the cached result.
func testResultCacheKey(tmp, target, sourceRoot string, cover, race bool) (string, error) {
	root := binaryCacheRoot()
	if root != "" && !filepath.IsAbs(root) {
		if abs, err := filepath.Abs(root); err == nil {
			root = abs
		}
	}
	tree, err := hashSourceTree(sourceRoot, root)
	if err != nil {
		return "", err
	}
	extra := fmt.Sprintf("target=%s\x00cover=%t\x00race=%t\x00source=%s\x00", target, cover, race, tree)
	return cacheKey(testCacheVersion, tmp, target, extra, true, race)
}

func cacheKey(version, tmp, target, extra string, tests, race bool) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", version)
	if extra != "" {
		fmt.Fprintf(h, "%s\x00", extra)
	}
	env := goCommand(tmp, "env", "GOVERSION", "GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS",
		"GOEXPERIMENT", "GOAMD64", "GOARM", "GOARM64", "GO386", "GOMIPS", "GOMIPS64",
		"GOPPC64", "GORISCV64", "GOWASM", "CGO_CFLAGS", "CGO_LDFLAGS", "CC", "CXX")
	out, err := env.Output()
	if err != nil {
		return "", err
	}
	fmt.Fprintf(h, "%s\x00%s\x00", target, out)
	var files []string
	if err := filepath.WalkDir(tmp, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != tmp && d.Name() == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(tmp, path)
		if err != nil {
			return err
		}
		files = append(files, rel)
		return nil
	}); err != nil {
		return "", err
	}
	sort.Strings(files)
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(tmp, rel))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00", filepath.ToSlash(rel))
		h.Write(data)
		h.Write([]byte{0})
	}
	if err := hashBuildInputs(h, tmp, target, tests, race); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// hashSourceTree fingerprints regular files under the module root. Git
// metadata, vendored sources (covered by go list inputs) and the Gofa cache
// directory itself are excluded.
func hashSourceTree(root, cacheRoot string) (string, error) {
	h := sha256.New()
	root = resolvePath(root)
	cacheRoot = resolvePath(cacheRoot)
	var files []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == root {
				return nil
			}
			name := d.Name()
			if name == ".git" || name == "vendor" || cacheRoot != "" && resolvePath(path) == cacheRoot {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
			return nil
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		files = append(files, rel)
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(files)
	for _, rel := range files {
		data, err := os.ReadFile(filepath.Join(root, rel))
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00%d\x00", filepath.ToSlash(rel), len(data))
		if _, err := h.Write(data); err != nil {
			return "", err
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func resolvePath(p string) string {
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return resolved
	}
	return p
}

func withEnv(env []string, updates ...string) []string {
	keys := make(map[string]bool, len(updates))
	for _, kv := range updates {
		k, _, _ := strings.Cut(kv, "=")
		keys[strings.ToLower(k)] = true
	}
	out := make([]string, 0, len(env)+len(updates))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if keys[strings.ToLower(k)] {
			continue
		}
		out = append(out, kv)
	}
	return append(out, updates...)
}

// Let the Go tool resolve workspace modules, transitive local replacements,
// build tags and vendor selection exactly as it will for the build. Hash the
// selected files, including embeds, rather than walking unrelated directories.
func hashBuildInputs(h io.Writer, tmp, target string, tests, race bool) error {
	const fields = "Standard,ImportPath,Dir,Module,GoFiles,CgoFiles,CFiles,CXXFiles,MFiles," +
		"HFiles,FFiles,SFiles,SwigFiles,SwigCXXFiles,SysoFiles,EmbedFiles"
	args := []string{"list", "-deps", "-json=" + fields}
	if tests {
		args = append(args, "-test")
	}
	if race {
		args = append(args, "-race")
	}
	cmd := goCommand(tmp, append(args, target)...)
	out, err := cmd.Output()
	if err != nil {
		return err
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var pkg struct {
			Standard                                       bool
			ImportPath, Dir                                string
			GoFiles, CgoFiles, CFiles, CXXFiles            []string
			MFiles, HFiles, FFiles, SFiles                 []string
			SwigFiles, SwigCXXFiles, SysoFiles, EmbedFiles []string

			Module *struct {
				Path, Version, GoVersion, Sum string
				Replace                       *struct{ Path, Version, GoVersion, Sum string }
			}
		}
		if err := dec.Decode(&pkg); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		if pkg.Standard {
			continue
		}
		if pkg.Dir == "" {
			return fmt.Errorf("missing source directory for %s", pkg.ImportPath)
		}
		fmt.Fprintf(h, "package\x00%s\x00", pkg.ImportPath)
		if err := json.NewEncoder(h).Encode(pkg.Module); err != nil {
			return err
		}
		for _, group := range [][]string{
			pkg.GoFiles, pkg.CgoFiles, pkg.CFiles, pkg.CXXFiles, pkg.MFiles, pkg.HFiles,
			pkg.FFiles, pkg.SFiles, pkg.SwigFiles, pkg.SwigCXXFiles, pkg.SysoFiles, pkg.EmbedFiles,
		} {
			for _, name := range group {
				// go list -test includes an absolute cache path for the synthetic test main.
				if tests && filepath.IsAbs(name) && strings.HasSuffix(pkg.ImportPath, ".test") {
					continue
				}
				data, err := os.ReadFile(filepath.Join(pkg.Dir, name))
				if err != nil {
					return err
				}
				fmt.Fprintf(h, "%s\x00%d\x00", name, len(data))
				if _, err := h.Write(data); err != nil {
					return err
				}
			}
		}
	}
}

func storeBinaryCache(dest, binary string) error {
	if dest == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	return copyFileAtomic(binary, dest)
}

func storeTestCache(dest string, output []byte) error {
	if dest == "" || len(output) > maxTestCacheBytes {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0755); err != nil {
		return err
	}
	out, err := os.CreateTemp(filepath.Dir(dest), ".gofa-test-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	cleanup := func() {
		_ = out.Close()
		_ = os.Remove(tmp)
	}
	if _, err = out.Write(output); err != nil {
		cleanup()
		return err
	}
	if err = out.Chmod(0644); err != nil {
		cleanup()
		return err
	}
	if err = out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err = os.Rename(tmp, dest); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

func copyFileAtomic(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	dir := filepath.Dir(dst)
	out, err := os.CreateTemp(dir, ".gofa-copy-*")
	if err != nil {
		return err
	}
	tmp := out.Name()
	cleanup := func() {
		_ = out.Close()
		_ = os.Remove(tmp)
	}
	if _, err = io.Copy(out, in); err != nil {
		cleanup()
		return err
	}
	if err = out.Chmod(0755); err != nil {
		cleanup()
		return err
	}
	if err = out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err = os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	return nil
}

// GOFA_CACHE_DIR can point at a shared directory. Only remove regular files
// matching our shard/key layout, never a whole directory or a symlink.
func cleanBinaryCache() error {
	root := binaryCacheRoot()
	if root == "" {
		return nil
	}
	shards, err := os.ReadDir(root)
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, shard := range shards {
		if !shard.IsDir() || len(shard.Name()) != 2 {
			continue
		}
		if _, err := hex.DecodeString(shard.Name()); err != nil {
			continue
		}
		dir := filepath.Join(root, shard.Name())
		files, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, file := range files {
			key, ok := strings.CutSuffix(file.Name(), ".bin")
			if !ok {
				key, ok = strings.CutSuffix(file.Name(), ".test")
			}
			if !ok || !file.Type().IsRegular() || len(key) != 2*sha256.Size || !strings.HasPrefix(key, shard.Name()) {
				continue
			}
			if _, err := hex.DecodeString(key); err != nil {
				continue
			}
			if err := os.Remove(filepath.Join(dir, file.Name())); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	return nil
}
