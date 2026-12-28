package compiler

import (
	"bytes"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// SourceImport is one import declaration found in a .gofa source tree.
type SourceImport struct {
	File   string
	Path   string
	Local  bool
	Stdlib bool
}

// ScanSourceImports parses .gofa files below root and returns their imports.
// It skips vendor, hidden directories, generated directories and nested Go
// modules so tooling sees the same source packages as the project loader.
func ScanSourceImports(root string, includeTests bool) ([]SourceImport, error) {
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	var out []SourceImport
	err = filepath.WalkDir(abs, func(path string, d os.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if d.IsDir() {
			if path != abs {
				name := d.Name()
				if strings.HasPrefix(name, ".") || name == "vendor" || name == "node_modules" || name == stdlibDir || name == gofaDepsDir {
					return filepath.SkipDir
				}
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 || !strings.HasSuffix(d.Name(), ".gofa") {
			return nil
		}
		if !includeTests && strings.HasSuffix(d.Name(), "_test.gofa") {
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		unit, err := parseUnit(path, bytes.NewReader(data))
		if err != nil {
			return err
		}
		for _, spec := range unit.imports {
			p, err := strconv.Unquote(spec.path)
			if err != nil {
				return err
			}
			out = append(out, SourceImport{File: path, Path: p, Local: spec.local, Stdlib: spec.stdlib})
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].File != out[j].File {
			return out[i].File < out[j].File
		}
		return out[i].Path < out[j].Path
	})
	return out, nil
}
