package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync/atomic"
)

const buildCacheVersion = "gofa-build-cache-v1"

var (
	binaryCacheHits   atomic.Int64
	binaryCacheMisses atomic.Int64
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

// binaryCacheKey identifies a compiled binary by the generated module
// contents, module manifests, local replacement trees, Go toolchain version
// and target environment. The random temporary build directory is not part of
// the key.
func binaryCacheKey(projectRoot, tmp string) (string, error) {
	h := sha256.New()
	fmt.Fprintf(h, "%s\x00", buildCacheVersion)
	if out, err := exec.Command("go", "env", "GOVERSION", "GOOS", "GOARCH", "CGO_ENABLED", "GOFLAGS").Output(); err == nil {
		h.Write(out)
	}
	h.Write([]byte{0})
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
	if projectRoot != "" {
		hashLocalReplacements(h, projectRoot)
	}
	if err := hashBuildInputs(h, tmp); err != nil {
		return "", err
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

func hashTree(h io.Writer, label, root string) error {
	if resolved, err := filepath.EvalSymlinks(root); err == nil {
		root = resolved
	}
	var files []string
	if err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != root && (d.Name() == ".git" || d.Name() == "vendor" || d.Name() == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if d.Type().IsRegular() {
			files = append(files, path)
		}
		return nil
	}); err != nil {
		return err
	}
	sort.Strings(files)
	fmt.Fprintf(h, "%s\x00", label)
	for _, path := range files {
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00", filepath.ToSlash(rel))
		if _, err = h.Write(data); err != nil {
			return err
		}
		if _, err = h.Write([]byte{0}); err != nil {
			return err
		}
	}
	return nil
}

func hashBuildInputs(h io.Writer, tmp string) error {
	vendorPath := filepath.Join(tmp, "vendor")
	if info, err := os.Lstat(vendorPath); err == nil && info.Mode()&os.ModeSymlink != 0 {
		resolved, err := filepath.EvalSymlinks(vendorPath)
		if err != nil {
			return err
		}
		if err = hashTree(h, "vendor", resolved); err != nil {
			return err
		}
	}
	workPath := filepath.Join(tmp, "go.work")
	if _, err := os.Stat(workPath); err != nil {
		return nil
	}
	cmd := exec.Command("go", "work", "edit", "-json")
	cmd.Dir = tmp
	cmd.Env = withEnv(os.Environ(), "GOWORK="+resolvePath(workPath), "GOFLAGS=")
	raw, err := cmd.Output()
	if err != nil {
		return err
	}
	var meta struct {
		Use []struct {
			DiskPath string
		}
		Replace []struct {
			Old, New struct {
				Path, Version string
			}
		}
	}
	if err = json.Unmarshal(raw, &meta); err != nil {
		return err
	}
	tmpClean := filepath.Clean(tmp)
	if resolved, err := filepath.EvalSymlinks(tmp); err == nil {
		tmpClean = resolved
	}
	for i, use := range meta.Use {
		dir := use.DiskPath
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(tmp, filepath.FromSlash(dir))
		}
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
		}
		if filepath.Clean(dir) == tmpClean {
			continue
		}
		if err := hashTree(h, fmt.Sprintf("workspace-use:%d", i), dir); err != nil {
			return err
		}
	}
	for i, rep := range meta.Replace {
		p := rep.New.Path
		if rep.New.Version != "" || !(p == "." || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") || filepath.IsAbs(p)) {
			continue
		}
		dir := p
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(tmp, filepath.FromSlash(dir))
		}
		if resolved, err := filepath.EvalSymlinks(dir); err == nil {
			dir = resolved
		}
		if filepath.Clean(dir) == tmpClean {
			continue
		}
		if err := hashTree(h, fmt.Sprintf("workspace-replace:%d", i), dir); err != nil {
			return err
		}
	}
	return nil
}

func hashLocalReplacements(h io.Writer, root string) {
	cmd := exec.Command("go", "mod", "edit", "-json")
	cmd.Dir = root
	cmd.Env = withEnv(os.Environ(), "GOWORK=off")
	raw, err := cmd.Output()
	if err != nil {
		return
	}
	var meta struct {
		Replace []struct {
			Old, New struct {
				Path, Version string
			}
		}
	}
	if json.Unmarshal(raw, &meta) != nil {
		return
	}
	for _, rep := range meta.Replace {
		if rep.New.Version != "" {
			continue
		}
		dir := rep.New.Path
		if !filepath.IsAbs(dir) {
			dir = filepath.Join(root, dir)
		}
		info, err := os.Stat(dir)
		if err != nil || !info.IsDir() {
			continue
		}
		var files []string
		_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil {
				return nil
			}
			if d.IsDir() {
				if d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if d.Type().IsRegular() {
				files = append(files, path)
			}
			return nil
		})
		sort.Strings(files)
		fmt.Fprintf(h, "replace\x00%s@%s=%s\x00", rep.Old.Path, rep.Old.Version, rep.New.Path)
		for _, path := range files {
			rel, _ := filepath.Rel(dir, path)
			data, err := os.ReadFile(path)
			if err != nil {
				continue
			}
			fmt.Fprintf(h, "%s\x00", filepath.ToSlash(rel))
			h.Write(data)
			h.Write([]byte{0})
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
