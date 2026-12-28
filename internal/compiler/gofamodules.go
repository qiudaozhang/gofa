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
	"slices"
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

func (p *Project) ensureGofaModules() error {
	if p.gofaModulesLoaded {
		return nil
	}
	p.gofaModulesLoaded = true
	add := func(m moduleInfo) {
		for i := range p.gofaModules {
			if p.gofaModules[i].Path == m.Path {
				// Workspace/main modules take precedence over vendored copies.
				if m.Main || m.Workspace || p.gofaModules[i].Dir == "" {
					p.gofaModules[i] = m
				}
				return
			}
		}
		p.gofaModules = append(p.gofaModules, m)
	}
	add(moduleInfo{Path: p.Module, Dir: p.Root, Main: true})
	if p.imp != nil && p.imp.workspace != nil {
		for _, use := range p.imp.workspace.Uses {
			mod := readModulePath(use.Abs)
			if mod == "" {
				continue
			}
			add(moduleInfo{Path: mod, Dir: use.Abs, Main: samePath(use.Abs, p.Root), Workspace: true})
		}
	}
	if p.imp != nil && p.imp.vendorDir != "" {
		manifest, err := readGofaVendorManifest(p.imp.vendorDir)
		if err == nil {
			for _, m := range manifest.Modules {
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
		return fmt.Errorf("E0301: go list -m: %w", ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("E0301: go list -m: %s (%w)", strings.TrimSpace(stderr.String()), err)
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
			return fmt.Errorf("E0301: decode go list -m: %w", err)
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
	if dep == "" || strings.ContainsAny(dep, "\x00\r\n\t ") {
		return gofaTarget{}, fmt.Errorf("invalid local import %q", dep)
	}
	// Full import path in the importer's own module, including the module root.
	if dep == importerModule || strings.HasPrefix(dep, importerModule+"/") {
		rel := strings.TrimPrefix(dep, importerModule)
		rel = strings.TrimPrefix(rel, "/")
		if rel == "" {
			rel = "."
		}
		if rel != "." {
			clean, ok := cleanLocalImportPath(rel)
			if !ok {
				return gofaTarget{}, fmt.Errorf("invalid local import %q", dep)
			}
			if reservedInternalPath(clean) {
				return gofaTarget{}, fmt.Errorf("reserved internal import %q", clean)
			}
			rel = clean
		}
		return gofaTarget{root: importerRoot, module: importerModule, rel: rel, importPath: dep, main: samePath(importerRoot, p.Root) && importerModule == p.Module}, nil
	}
	// A dependency module import path: prefer a module match when it is an
	// unambiguous full import path, or when no matching local directory exists.
	if m := p.matchGofaModule(dep); m != nil {
		first := strings.SplitN(dep, "/", 2)[0]
		looksLikeModule := strings.Contains(first, ".") || dep == m.Path || !localImportDirExists(importerRoot, dep)
		if looksLikeModule {
			rel := strings.TrimPrefix(dep, m.Path)
			rel = strings.TrimPrefix(rel, "/")
			if rel == "" {
				rel = "."
			}
			if rel != "." {
				clean, ok := cleanLocalImportPath(rel)
				if !ok {
					return gofaTarget{}, fmt.Errorf("invalid local import %q", dep)
				}
				if reservedInternalPath(clean) {
					return gofaTarget{}, fmt.Errorf("reserved internal import %q", clean)
				}
				rel = clean
			}
			if m.Dir == "" {
				return gofaTarget{}, fmt.Errorf("E0301: Gofa module %s is not available in vendor; run 'gofa vendor'", m.Path)
			}
			return gofaTarget{root: m.Dir, module: m.Path, rel: rel, importPath: dep, main: samePath(m.Dir, p.Root) && m.Path == p.Module}, nil
		}
	}
	// Existing local import syntax relative to the importer's module root.
	clean, ok := cleanLocalImportPath(dep)
	if !ok {
		if first := strings.SplitN(dep, "/", 2)[0]; strings.Contains(first, ".") {
			hint := "run 'go mod tidy' or add the module to go.mod"
			if p.imp != nil && p.imp.vendorDir != "" {
				hint = "run 'gofa vendor' to include Gofa source modules"
			}
			return gofaTarget{}, fmt.Errorf("E0301: cannot resolve Gofa import %q: module not found; %s", dep, hint)
		}
		return gofaTarget{}, fmt.Errorf("invalid local import %q", dep)
	}
	if reservedInternalPath(clean) {
		return gofaTarget{}, fmt.Errorf("reserved internal import %q", clean)
	}
	return gofaTarget{root: importerRoot, module: importerModule, rel: clean, importPath: importPathFor(importerModule, clean), main: samePath(importerRoot, p.Root) && importerModule == p.Module}, nil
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
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".gofa") && !strings.HasSuffix(entry.Name(), "_test.gofa") {
			names = append(names, entry.Name())
		}
	}
	slices.Sort(names)
	if len(names) == 0 {
		return "", fmt.Errorf("%s: no Gofa files", dir)
	}
	all := program{interfaces: map[string][]*function{}, interfacePos: map[string]scanner.Position{}, publicInterfaces: map[string]bool{}}
	h := sha256.New()
	fmt.Fprintf(h, "gofa-external-cache-v1\x00%s\x00%s\x00%s\x00", target.importPath, target.module, target.rel)
	var deps []string
	files := 0
	for _, name := range names {
		file := filepath.Join(dir, name)
		data, err := os.ReadFile(file)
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
			p.Files[path.Join(genRel, "gofa.go")] = entry.pkg.source
			p.imp.register(entry.pkg)
			p.addStdlibFiles()
			return genImportPath, nil
		}
	}
	compiled, err := compileUnitProbe(dir, all, genImportPath, p.imp, nil)
	if err != nil {
		p.imp.remember(key, &cacheEntry{err: err})
		return "", err
	}
	p.Files[path.Join(genRel, "gofa.go")] = compiled.source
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
