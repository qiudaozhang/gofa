package compiler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"text/scanner"
)

// Reserved generated directories owned by the compiler. User packages may not
// import them directly; standard and cross-module packages are rewritten here.
const (
	stdlibDir      = "__gofa_std"
	gofaDepsDir    = "__gofa_deps"
	GofaVendorFile = "gofa-modules.json"
	GofaVendorSrc  = "__gofa_src"
)

// GofaVendorModule records one Gofa source module copied by `gofa vendor`.
type GofaVendorModule struct {
	Path    string `json:"path"`
	Version string `json:"version,omitempty"`
	Dir     string `json:"dir"`
}

// GofaVendorManifest is stored in vendor/gofa-modules.json. Dir is relative to
// the vendor directory and uses slash separators.
type GofaVendorManifest struct {
	Version int                `json:"version"`
	Modules []GofaVendorModule `json:"modules"`
}

type moduleInfo struct {
	Path, Version, Dir string
	Main, Workspace    bool
}

type gofaTarget struct {
	root, module, rel, importPath string
	main                          bool
}

func cleanLocalImportPath(rel string) (string, bool) {
	if rel == "" || strings.ContainsAny(rel, "\\:\x00\r\n") || strings.HasPrefix(rel, "/") {
		return "", false
	}
	clean := path.Clean(rel)
	if clean != rel || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

func reservedInternalPath(rel string) bool {
	for _, dir := range []string{stdlibDir, gofaDepsDir} {
		if rel == dir || strings.HasPrefix(rel, dir+"/") {
			return true
		}
	}
	return false
}

func readModulePath(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			return strings.Trim(fields[1], "\"")
		}
	}
	return ""
}

func readGofaVendorManifest(vendorDir string) (*GofaVendorManifest, error) {
	data, err := os.ReadFile(filepath.Join(vendorDir, GofaVendorFile))
	if err != nil {
		return nil, err
	}
	var manifest GofaVendorManifest
	if err := json.Unmarshal(data, &manifest); err != nil {
		return nil, fmt.Errorf("decode vendor/%s: %w", GofaVendorFile, err)
	}
	if manifest.Version != 1 {
		return nil, fmt.Errorf("unsupported vendor/%s version %d", GofaVendorFile, manifest.Version)
	}
	return &manifest, nil
}

// WorkspaceRoots includes the current module and the other modules in
// the active go.work. Preserve the editor's spelling of a shared symlinked
// parent so source sites and unsaved documents use the same paths.
func (p *Project) WorkspaceRoots() []string {
	roots := []string{p.Root}
	if p.imp == nil || p.imp.workspace == nil {
		return roots
	}
	base := canonicalPath(p.Root)
	for _, use := range p.imp.workspace.Uses {
		if use.Abs == base {
			continue
		}
		dir := use.Abs
		if base != p.Root {
			if rel, err := filepath.Rel(base, dir); err == nil {
				if candidate := filepath.Join(p.Root, rel); samePath(candidate, dir) {
					dir = candidate
				}
			}
		}
		roots = append(roots, dir)
	}
	return roots
}

func (p *Project) ensureGofaModules() (err error) {
	if p.gofaModulesLoaded {
		return nil
	}
	// A failed query must not publish a partial module list on retry.
	defer func() {
		if err != nil {
			p.gofaModules = nil
		} else {
			p.gofaModulesLoaded = true
		}
	}()
	add := func(m moduleInfo) {
		for i := range p.gofaModules {
			if p.gofaModules[i].Path == m.Path {
				// Workspace/main modules take precedence over vendored copies.
				if m.Workspace || (m.Main && !p.gofaModules[i].Workspace) || p.gofaModules[i].Dir == "" {
					p.gofaModules[i] = m
				}
				return
			}
		}
		p.gofaModules = append(p.gofaModules, m)
	}
	add(moduleInfo{Path: p.Module, Dir: p.Root, Main: true})
	for _, dir := range p.WorkspaceRoots()[1:] {
		if mod := readModulePath(dir); mod != "" {
			add(moduleInfo{Path: mod, Dir: dir, Workspace: true})
		}
	}
	if p.imp != nil && p.imp.vendorDir != "" {
		manifest, err := readGofaVendorManifest(p.imp.vendorDir)
		if err == nil {
			for _, m := range manifest.Modules {
				if _, ok := cleanLocalImportPath(m.Path); !ok {
					return fmt.Errorf("invalid Gofa vendor module %q", m.Path)
				}
				if !filepath.IsLocal(filepath.FromSlash(m.Dir)) {
					return fmt.Errorf("invalid Gofa vendor directory %q", m.Dir)
				}
				add(moduleInfo{Path: m.Path, Version: m.Version, Dir: filepath.Join(p.imp.vendorDir, filepath.FromSlash(m.Dir))})
			}
		} else if !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	ctx, cancel := queryContext(p.imp.ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "list", "-mod=readonly", "-m", "-json", "all")
	cmd.WaitDelay = queryWaitDelay
	cmd.Dir = canonicalPath(p.Root)
	cmd.Env = p.imp.goEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return fmt.Errorf("gofa.import-unresolved: go list -m: %w", ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("gofa.import-unresolved: go list -m: %s (%w)", strings.TrimSpace(stderr.String()), err)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	for {
		var m struct {
			Path, Version, Dir string
			Main               bool
			Replace            *struct{ Path, Version, Dir string }
		}
		if err := dec.Decode(&m); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return fmt.Errorf("gofa.import-unresolved: decode go list -m: %w", err)
		}
		dir := m.Dir
		version := m.Version
		if dir == "" && m.Replace != nil {
			dir = m.Replace.Dir
			if m.Replace.Version != "" {
				version = m.Replace.Version
			}
		}
		if m.Path == "" || dir == "" {
			continue
		}
		dir = canonicalPath(dir)
		add(moduleInfo{Path: m.Path, Version: version, Dir: dir, Main: m.Main || samePath(dir, p.Root)})
	}
	return nil
}

func (p *Project) matchGofaModule(dep string) *moduleInfo {
	var best *moduleInfo
	for i := range p.gofaModules {
		m := &p.gofaModules[i]
		if dep == m.Path || strings.HasPrefix(dep, m.Path+"/") {
			if best == nil || len(m.Path) > len(best.Path) {
				best = m
			}
		}
	}
	return best
}

func localImportDirExists(root, dep string) bool {
	if _, ok := cleanLocalImportPath(dep); !ok {
		return false
	}
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(dep)))
	return err == nil && info.IsDir()
}

func (p *Project) resolveGofaImport(dep, importerRoot, importerModule string) (gofaTarget, error) {
	if err := p.ensureGofaModules(); err != nil {
		return gofaTarget{}, err
	}
	if _, ok := cleanLocalImportPath(dep); !ok || strings.ContainsAny(dep, "\x00\r\n\t ") {
		return gofaTarget{}, fmt.Errorf("invalid local import %q", dep)
	}
	// Prefer the longest module prefix, including modules nested under
	// the importer's own path. Preserve short local imports on ambiguity.
	root, module, rel := importerRoot, importerModule, dep
	if m := p.matchGofaModule(dep); m != nil {
		first, _, _ := strings.Cut(dep, "/")
		if m.Path == importerModule || strings.Contains(first, ".") || dep == m.Path || !localImportDirExists(importerRoot, dep) {
			if m.Path != importerModule {
				root, module = m.Dir, m.Path
			}
			rel = "."
			if dep != module {
				rel = strings.TrimPrefix(dep, module+"/")
			}
		}
	}
	if reservedInternalPath(rel) {
		return gofaTarget{}, fmt.Errorf("reserved internal import %q", rel)
	}
	return gofaTarget{root: root, module: module, rel: rel, importPath: importPathFor(module, rel), main: samePath(root, p.Root) && module == p.Module}, nil
}

func importPathFor(module, rel string) string {
	if rel == "." || rel == "" {
		return module
	}
	return module + "/" + rel
}

func generatedExternalPath(module, importPath string) (string, string) {
	rel := path.Join(gofaDepsDir, importPath)
	return rel, module + "/" + rel
}

// loadExternalGofa compiles a Gofa package from another Go module into the
// caller's generated tree under __gofa_deps. The original module path is used
// for identity and diagnostics while the generated Go import path is unique
// to the current generated module.
func (p *Project) loadExternalGofa(target gofaTarget) (string, error) {
	genRel, genImportPath := generatedExternalPath(p.Module, target.importPath)
	if p.imp.compiled[genImportPath] != nil {
		return genImportPath, nil
	}
	if p.visitingPkgs[target.importPath] || p.visitingPkgs[genImportPath] {
		return "", fmt.Errorf("Gofa import cycle at %s", target.importPath)
	}
	if p.visitingPkgs == nil {
		p.visitingPkgs = map[string]bool{}
	}
	p.visitingPkgs[target.importPath] = true
	p.visitingPkgs[genImportPath] = true
	defer func() {
		delete(p.visitingPkgs, target.importPath)
		delete(p.visitingPkgs, genImportPath)
	}()
	dir := filepath.Join(target.root, filepath.FromSlash(target.rel))
	names, err := p.sourceNames(dir)
	if err != nil {
		return "", err
	}
	all := program{interfaces: map[string][]*function{}, interfacePos: map[string]scanner.Position{}, publicInterfaces: map[string]bool{}}
	h := sha256.New()
	fmt.Fprintf(h, "gofa-external-cache-v2\x00%s\x00%s\x00%s\x00%s\x00%s\x00%s\x00", p.cacheSeed, genImportPath, dir, target.importPath, target.module, target.rel)
	var deps []string
	files := 0
	for _, name := range names {
		if strings.HasSuffix(name, "_test.gofa") {
			continue
		}
		file := filepath.Join(dir, name)
		data, ok := p.Overlay[file]
		if !ok {
			data, err = os.ReadFile(file)
		}
		if err != nil {
			return "", err
		}
		fmt.Fprintf(h, "%s\x00", name)
		h.Write(data)
		h.Write([]byte{0})
		unit, err := parseUnit(file, bytes.NewReader(data))
		if err != nil {
			return "", err
		}
		files++
		if unit.name != "" {
			if all.name != "" && all.name != unit.name {
				return "", fmt.Errorf("%s: conflicting package names", file)
			}
			all.name = unit.name
		}
		for i := range unit.imports {
			spec := &unit.imports[i]
			if spec.stdlib {
				if err := p.prepareStdlibSpec(spec); err != nil {
					if _, ok := err.(*Diagnostic); ok {
						return "", err
					}
					return "", fmt.Errorf("%s: import std %s: %w", file, spec.path, err)
				}
				all.imports = append(all.imports, *spec)
				continue
			}
			if spec.local {
				dep, err := strconv.Unquote(spec.path)
				if err != nil {
					return "", err
				}
				sub, err := p.resolveGofaImport(dep, target.root, target.module)
				if err != nil {
					return "", fmt.Errorf("%s: %w", file, err)
				}
				if sub.main {
					if err := p.Load(sub.rel); err != nil {
						return "", err
					}
					if p.main[sub.rel] {
						return "", fmt.Errorf("cannot import executable %s", dep)
					}
					spec.path = strconv.Quote(p.path(sub.rel))
					deps = append(deps, "import:"+p.path(sub.rel))
				} else {
					gen, err := p.loadExternalGofa(sub)
					if err != nil {
						return "", err
					}
					spec.path = strconv.Quote(gen)
					deps = append(deps, "ext:"+sub.importPath)
				}
			}
			all.imports = append(all.imports, *spec)
		}
		for name, methods := range unit.interfaces {
			if _, ok := all.interfaces[name]; ok {
				return "", fmt.Errorf("duplicate interface %s", name)
			}
			all.interfaces[name] = methods
			all.interfacePos[name] = unit.interfacePos[name]
			if unit.publicInterfaces[name] {
				all.publicInterfaces[name] = true
			}
		}
		for _, f := range unit.funcs {
			if f.test != "" {
				return "", fmt.Errorf("%s: tests belong in _test.gofa files", file)
			}
			all.funcs = append(all.funcs, f)
		}
		all.enums = append(all.enums, unit.enums...)
		all.records = append(all.records, unit.records...)
		all.consts = append(all.consts, unit.consts...)
		all.declDigests = append(all.declDigests, unit.declDigests...)
	}
	if files == 0 {
		return "", fmt.Errorf("%s: no Gofa files", dir)
	}
	if all.hasMain() || all.name == "main" {
		return "", fmt.Errorf("%s: main in an imported library package", dir)
	}
	if all.name == "" {
		all.name = filepath.Base(dir)
	}
	if !token.IsIdentifier(all.name) || all.name == "_" {
		return "", fmt.Errorf("invalid package name in %s", dir)
	}
	for _, dep := range deps {
		fmt.Fprintf(h, "dep\x00%s\x00%s\x00", dep, p.fingerprints[dep])
	}
	key := fmt.Sprintf("%x", h.Sum(nil))
	if p.fingerprints == nil {
		p.fingerprints = map[string]string{}
	}
	p.fingerprints["ext:"+target.importPath] = key
	p.fingerprints["import:"+genImportPath] = key
	if entry := p.imp.cached(key); entry != nil {
		if entry.err != nil {
			return "", entry.err
		}
		if entry.pkg != nil {
			p.setGenerated(path.Join(genRel, "gofa.go"), entry.pkg)
			p.imp.register(entry.pkg)
			p.addStdlibFiles()
			return genImportPath, nil
		}
	}
	compiled, err := compileUnitProbe(dir, all, genImportPath, p.imp, nil, compileOptions{})
	if err != nil {
		if !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			p.imp.remember(key, &cacheEntry{err: err})
		}
		return "", err
	}
	p.setGenerated(path.Join(genRel, "gofa.go"), compiled)
	p.imp.register(compiled)
	p.imp.remember(key, &cacheEntry{pkg: compiled})
	p.addStdlibFiles()
	return genImportPath, nil
}

// ResolveGofaSourceDir resolves a Gofa import to its source directory for
// editor navigation. It follows the same module, workspace and vendor rules
// as compilation.
func ResolveGofaSourceDir(file, importPath string) (string, error) {
	p, err := NewProjectContext(context.Background(), filepath.Dir(file), false)
	if err != nil {
		return "", err
	}
	target, err := p.resolveGofaImport(importPath, p.Root, p.Module)
	if err != nil {
		return "", err
	}
	return filepath.Join(target.root, filepath.FromSlash(target.rel)), nil
}
