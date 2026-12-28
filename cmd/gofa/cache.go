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
	return hex.EncodeToString(h.Sum(nil)), nil
}

func hashLocalReplacements(h io.Writer, root string) {
	cmd := exec.Command("go", "mod", "edit", "-json")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOWORK=off")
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
