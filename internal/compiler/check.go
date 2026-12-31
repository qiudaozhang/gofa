package compiler

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

// Checker is serialized by the language server. Reuse Go metadata and
// bounded package results while checking the current document overlays.
type Checker struct {
	Lints          []Lint
	ctx            context.Context
	root, manifest string
	resolver       *resolver
}

func (c *Checker) Reset() { *c = Checker{ctx: c.ctx} }

// SetContext sets the lifetime of subsequent serialized editor queries.
func (c *Checker) SetContext(ctx context.Context) { c.ctx = ctx }

func appendManifestFile(b *strings.Builder, label, path string) {
	b.WriteString(label)
	b.WriteByte(0)
	if data, err := os.ReadFile(path); err == nil {
		b.Write(data)
	} else {
		b.WriteString("!missing")
	}
	b.WriteByte(0)
}

// projectManifest identifies the Go module inputs that invalidate resolver
// and package caches: module files, the active workspace file and the vendor
// module manifest when present.
func projectManifest(p *Project) string {
	var b strings.Builder
	appendManifestFile(&b, "go.mod", filepath.Join(p.Root, "go.mod"))
	appendManifestFile(&b, "go.sum", filepath.Join(p.Root, "go.sum"))
	if p.imp != nil && p.imp.workspace != nil {
		b.WriteString("workspace=")
		b.WriteString(p.imp.workspace.Path)
		b.WriteByte(0)
		appendManifestFile(&b, "go.work", p.imp.workspace.Path)
		appendManifestFile(&b, "go.work.sum", p.imp.workspace.Path+".sum")
		for _, use := range p.imp.workspace.Uses {
			if samePath(use.Abs, p.Root) {
				continue
			}
			for _, name := range []string{"go.mod", "go.sum"} {
				path := filepath.Join(use.Abs, name)
				appendManifestFile(&b, path, path)
			}
		}
	}
	if p.imp != nil && p.imp.vendorDir != "" {
		b.WriteString("vendor=")
		b.WriteString(p.imp.vendorDir)
		b.WriteByte(0)
		appendManifestFile(&b, GofaVendorFile, filepath.Join(p.imp.vendorDir, GofaVendorFile))
		appendManifestFile(&b, "modules.txt", filepath.Join(p.imp.vendorDir, "modules.txt"))
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:])
}

func (c *Checker) prepare(dir string, tests bool, overlay map[string][]byte) (*Project, error) {
	p, err := NewProjectContext(c.ctx, dir, tests)
	if err != nil {
		return nil, err
	}
	key := projectManifest(p)
	if c.root == p.Root && c.manifest == key && c.resolver != nil {
		c.resolver.ctx = p.imp.ctx
		p.imp = c.resolver
		// Embedded packages are immutable for the resolver's lifetime. Keep
		// their type identity while replacing editable project packages.
		for name := range p.imp.compiled {
			if !strings.HasPrefix(name, p.path(stdlibDir)+"/") {
				delete(p.imp.compiled, name)
			}
		}
	}
	c.root = p.Root
	c.manifest = key
	c.resolver = p.imp
	p.imp.editor = true
	if p.imp.cache == nil {
		p.imp.cache = map[string]*cacheEntry{}
	}
	p.cacheSeed = key
	p.Overlay = overlay
	if overlay != nil {
		p.FunctionCacheDir = FunctionCacheRoot()
	}
	return p, nil
}

func (c *Checker) Check(file string, overlay map[string][]byte) error {
	_, err := c.CheckDocument(file, overlay)
	return err
}

// CheckDocument reports whether this check covers all open files in the
// directory. Directories of independent main scripts need one check per file.
func (c *Checker) CheckDocument(file string, overlay map[string][]byte) (bool, error) {
	c.Lints = nil
	dir := filepath.Dir(file)
	p, err := c.prepare(dir, true, overlay)
	if err != nil {
		return false, err
	}
	scripts, err := IndependentCommands(dir)
	if err == nil && len(scripts) > 0 {
		src := overlay[file]
		unit, err := parse(file, strings.NewReader(string(src)))
		if err != nil {
			return false, err
		}
		unit.name = "main"
		pkg, err := compileUnit(file, unit, "main", p.imp)
		if err == nil {
			c.Lints = pkg.lints
		}
		return false, err
	}
	p.CheckOnly = true
	err = p.Load(p.Target)
	if err == nil {
		c.Lints = p.Lints(p.Target)
	}
	return true, err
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
		p.CheckOnly = true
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
	p, err := NewProjectContext(c.ctx, filepath.Dir(file), false)
	if err != nil {
		return nil
	}
	r := p.imp
	if c.root == p.Root && c.resolver != nil && c.manifest == projectManifest(p) {
		c.resolver.ctx = p.imp.ctx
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

// StdlibMembers returns public declarations of an embedded standard library
// package for editor completion and hover.
func (c *Checker) StdlibMembers(file, name string) map[string]string {
	p, err := NewProjectContext(c.ctx, filepath.Dir(file), false)
	if err != nil {
		return nil
	}
	r := p.imp
	if c.root == p.Root && c.resolver != nil && c.manifest == projectManifest(p) {
		r = c.resolver
	}
	compiled, err := r.stdPackage(name, r.stdlibImportPath(name))
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for name, f := range compiled.funcs {
		out[name] = formatMethod(f, nil)
	}
	for name := range compiled.records {
		out[name] = "struct " + name
	}
	for name := range compiled.enums {
		out[name] = "enum " + name
	}
	for _, name := range compiled.interfaces {
		out[name] = "interface " + name
	}
	return out
}

// GoWatchRoots includes sibling workspace modules even when VS Code opens
// only one module. Keep the manifest directory watched while it is invalid.
func GoWatchRoots(ctx context.Context, files []string) []string {
	roots := map[string]bool{}
	for _, file := range files {
		root, _ := findModuleRoot(filepath.Dir(file))
		if ctx != nil && ctx.Err() != nil {
			break
		}
		roots[root] = true
		env, err := detectGoEnvironment(ctx, root)
		if err != nil {
			work := os.Getenv("GOWORK")
			if work == "" {
				work = findGoWorkUp(root)
			}
			if filepath.IsAbs(work) {
				roots[filepath.Dir(work)] = true
			}
			continue
		}
		if ws := env.Workspace; ws != nil {
			roots[ws.Root] = true
			for _, u := range ws.Uses {
				roots[u.Abs] = true
			}
			for _, r := range ws.Replaces {
				if p := r.localTarget(ws.Root); p != "" {
					roots[p] = true
				}
			}
		}
	}
	out := []string{}
	for root := range roots {
		if filepath.Dir(root) == root {
			continue
		}
		nested := false
		for parent := filepath.Dir(root); parent != filepath.Dir(parent); parent = filepath.Dir(parent) {
			if roots[parent] {
				nested = true
				break
			}
		}
		if !nested {
			out = append(out, root)
		}
	}
	sort.Strings(out)
	return out
}
