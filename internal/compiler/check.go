package compiler

import (
	"go/types"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Checker is serialized by the language server. Only the imported Go
// metadata survives edits. Local Gora packages are rechecked from overlays.
type Checker struct {
	root, manifest string
	resolver       *resolver
}

func (c *Checker) Reset() { *c = Checker{} }
func (c *Checker) Check(file string, overlay map[string][]byte) error {
	dir := filepath.Dir(file)
	p, err := NewProject(dir, true)
	if err != nil {
		return err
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
	p.Overlay = overlay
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
