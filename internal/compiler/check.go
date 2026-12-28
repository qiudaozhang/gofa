package compiler

import (
	"go/types"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Checker is serialized by the language server. Only the imported Go
// metadata survives edits. Local Gofa packages are rechecked from overlays.
type Checker struct {
	root, manifest string
	resolver       *resolver
}

func (c *Checker) Reset() { *c = Checker{} }

func (c *Checker) prepare(dir string, tests bool, overlay map[string][]byte) (*Project, error) {
	p, err := NewProject(dir, tests)
	if err != nil {
		return nil, err
	}
	mod, _ := os.ReadFile(filepath.Join(p.Root, "go.mod"))
	sum, _ := os.ReadFile(filepath.Join(p.Root, "go.sum"))
	key := string(mod) + "\x00" + string(sum)
	if c.root == p.Root && c.manifest == key && c.resolver != nil {
		p.imp = c.resolver
		p.imp.compiled = map[string]*compiledPackage{}
	}
	c.root = p.Root
	c.manifest = key
	c.resolver = p.imp
	if p.imp.cache == nil {
		p.imp.cache = map[string]*cacheEntry{}
	}
	p.cacheSeed = key
	p.Overlay = overlay
	return p, nil
}

func (c *Checker) Check(file string, overlay map[string][]byte) error {
	dir := filepath.Dir(file)
	p, err := c.prepare(dir, true, overlay)
	if err != nil {
		return err
	}
	scripts, err := IndependentCommands(dir)
	if err == nil && len(scripts) > 0 {
		src := overlay[file]
		unit, err := parse(file, strings.NewReader(string(src)))
		if err != nil {
			return err
		}
		unit.name = "main"
		_, err = compileUnit(file, unit, "main", p.imp)
		return err
	}
	return p.Load(p.Target)
}

// Hover returns inferred type information for the expression at byte offset.
// It shares the resolver's package cache with diagnostics and completion.
func (c *Checker) Hover(file string, overlay map[string][]byte, offset int) string {
	dir := filepath.Dir(file)
	p, err := c.prepare(dir, true, overlay)
	if err != nil {
		return ""
	}
	var info map[string][]typedSpan
	scripts, err := IndependentCommands(dir)
	if err == nil && len(scripts) > 0 {
		src, ok := overlay[file]
		if !ok {
			data, readErr := os.ReadFile(file)
			if readErr != nil {
				return ""
			}
			src = data
		}
		unit, err := parse(file, strings.NewReader(string(src)))
		if err != nil {
			return ""
		}
		unit.name = "main"
		compiled, err := compileUnit(file, unit, "main", p.imp)
		if err != nil {
			return ""
		}
		info = compiled.typeInfo
	} else {
		if err := p.Load(p.Target); err != nil {
			return ""
		}
		compiled := p.imp.compiled[p.path(p.Target)]
		if compiled == nil {
			return ""
		}
		info = compiled.typeInfo
	}
	return hoverTypeAt(info, file, offset)
}

// GoMembers shares the export cache with diagnostics. This also works when
// the line currently being edited ends in a dot and cannot yet parse.
func (c *Checker) GoMembers(file, path string) map[string]string {
	p, err := NewProject(filepath.Dir(file), false)
	if err != nil {
		return nil
	}
	r := p.imp
	if c.root == p.Root && c.resolver != nil {
		r = c.resolver
	}
	if r.prepare([]importSpec{{path: strconv.Quote(path)}}) != nil {
		return nil
	}
	pkg, err := r.Import(path)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if obj.Exported() {
			out[name] = types.ObjectString(obj, func(p *types.Package) string { return p.Name() })
		}
	}
	return out
}
