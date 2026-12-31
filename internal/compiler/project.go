package compiler

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"go/token"
	"go/types"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"text/scanner"
	"time"
)

type cacheEntry struct {
	leaf       bool // no imports to resolve before serving an unchanged source set
	pkg        *compiledPackage
	main       bool
	testSource []byte
	err        error
	lastUsed   time.Time
}

type resolver struct {
	editor       bool // retain binding and hover indexes only for Checker clients
	ctx          context.Context
	root         string
	stdlibBase   string
	moduleRoot   string
	workspace    *workspaceInfo
	vendorDir    string
	modFlagValue string
	exports      map[string]string
	compiled     map[string]*compiledPackage
	// cache keeps completed local Gofa packages across incremental checks.
	// Keys include the package's own source bytes, overlay, dependency
	// fingerprints, module manifest and included test files.
	cache map[string]*cacheEntry
	// functionCache keeps generated Go per function across incremental checks.
	functionCache       map[string]*functionCacheEntry
	functionDiskHits    int
	diskRead            map[string]bool
	functionCacheHits   int
	functionCacheMisses int
	types.Importer
}

func (r *resolver) Import(path string) (*types.Package, error) {
	if p := r.compiled[path]; p != nil && p.typesPkg != nil {
		return p.typesPkg, nil
	}
	return r.Importer.Import(path)
}

func (r *resolver) register(pkg *compiledPackage) {
	if r.compiled == nil {
		r.compiled = map[string]*compiledPackage{}
	}
	r.compiled[pkg.path] = pkg
}

func (r *resolver) exported(path string) *compiledPackage { return r.compiled[path] }

// addStdlibFiles copies every compiled standard package (including transitive
// imports between standard packages) into the generated project.
func (p *Project) setGenerated(file string, compiled *compiledPackage) {
	if p.Files == nil {
		p.Files = map[string][]byte{}
	}
	if p.MappedFiles == nil {
		p.MappedFiles = map[string][]byte{}
	}
	p.Files[file] = compiled.source
	mapped := compiled.mapped
	if len(mapped) == 0 {
		mapped = compiled.source
	}
	p.MappedFiles[file] = mapped
}

func (p *Project) addStdlibFiles() {
	prefix := p.path(stdlibDir) + "/"
	for importPath, compiled := range p.imp.compiled {
		if !strings.HasPrefix(importPath, prefix) {
			continue
		}
		rel := strings.TrimPrefix(importPath, p.Module+"/")
		p.setGenerated(rel+"/gofa.go", compiled)
	}
}

type Project struct {
	// CheckOnly skips rendering output files after generated Go passes type checking.
	CheckOnly bool
	// FunctionCacheDir enables persistent function snapshots for project builds.
	FunctionCacheDir string
	// TestFilter selects original test labels before Go normalizes subtest names. Set before Load.
	TestFilter           *regexp.Regexp
	Overlay              map[string][]byte
	Root, Module, Target string
	Files                map[string][]byte
	MappedFiles          map[string][]byte
	main                 map[string]bool
	visiting             map[string]bool
	visitingPkgs         map[string]bool
	fingerprints         map[string]string
	cacheSeed            string
	imp                  *resolver
	tests                bool
	production           *Project
	probe                *probeState
	gofaModules          []moduleInfo
	gofaModulesLoaded    bool
}

func (p *Project) Executable() bool { return p.main[p.Target] }
func NewProject(dir string, tests bool) (*Project, error) {
	return NewProjectContext(context.Background(), dir, tests)
}

// NewProjectContext binds Go metadata queries to the current operation.
func NewProjectContext(ctx context.Context, dir string, tests bool) (*Project, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	root := abs
	module := "gofa.local/app"
	for {
		b, err := os.ReadFile(filepath.Join(root, "go.mod"))
		if err == nil {
			for _, line := range strings.Split(string(b), "\n") {
				words := strings.Fields(line)
				if len(words) >= 2 && words[0] == "module" {
					module = strings.Trim(words[1], "\"")
					break
				}
			}
			break
		}
		if !os.IsNotExist(err) {
			return nil, err
		}
		next := filepath.Dir(root)
		if next == root {
			root = abs
			break
		}
		root = next
	}
	target, err := filepath.Rel(root, abs)
	if err != nil {
		return nil, err
	}
	target = filepath.ToSlash(target)
	imp, err := newResolverChecked(ctx, root)
	if err != nil {
		return nil, err
	}
	imp.stdlibBase = module
	return &Project{Root: root, Module: module, Target: target, tests: tests, Files: map[string][]byte{}, MappedFiles: map[string][]byte{}, main: map[string]bool{}, visiting: map[string]bool{}, visitingPkgs: map[string]bool{}, fingerprints: map[string]string{}, imp: imp}, nil
}
func (p *Project) path(rel string) string {
	if rel == "." {
		return p.Module
	}
	return p.Module + "/" + filepath.ToSlash(rel)
}
func (p *Project) Load(rel string) error {
	if rel != "." {
		clean, ok := cleanLocalImportPath(rel)
		if !ok {
			return fmt.Errorf("invalid local import %q", rel)
		}
		rel = clean
	}
	if reservedInternalPath(rel) {
		return fmt.Errorf("reserved internal import %q", rel)
	}
	if p.visiting[rel] || p.visitingPkgs[p.path(rel)] {
		return fmt.Errorf("Gofa import cycle at %s", rel)
	}
	if _, ok := p.main[rel]; ok {
		return nil
	}
	if p.visitingPkgs == nil {
		p.visitingPkgs = map[string]bool{}
	}
	p.visiting[rel] = true
	p.visitingPkgs[p.path(rel)] = true
	defer func() {
		delete(p.visiting, rel)
		delete(p.visitingPkgs, p.path(rel))
	}()
	dir := filepath.Join(p.Root, filepath.FromSlash(rel))
	names, err := p.sourceNames(dir)
	if err != nil {
		return err
	}
	if p.FunctionCacheDir != "" && p.cacheSeed == "" {
		p.cacheSeed = projectManifest(p)
	}
	if p.tests && p.probe == nil {
		// Check production independently, including transitive local imports.
		// Test-only packages have no production entry point to validate.
		for _, name := range names {
			if strings.HasSuffix(name, "_test.gofa") {
				continue
			}
			if p.production == nil {
				// Share bounded snapshots between production and test resolvers.
				if p.imp.editor && p.imp.functionCache == nil {
					p.imp.functionCache = map[string]*functionCacheEntry{}
				}
				if p.imp.editor && p.imp.diskRead == nil {
					p.imp.diskRead = map[string]bool{}
				}
				r := *p.imp
				r.compiled = map[string]*compiledPackage{}
				if r.editor {
					for name, pkg := range p.imp.compiled {
						if strings.HasPrefix(name, p.path(stdlibDir)+"/") {
							r.compiled[name] = pkg
						}
					}
				}
				p.production = &Project{
					Root: p.Root, Module: p.Module, Target: p.Target, Overlay: p.Overlay, CheckOnly: p.CheckOnly, FunctionCacheDir: p.FunctionCacheDir,
					Files: map[string][]byte{}, MappedFiles: map[string][]byte{}, main: map[string]bool{}, visiting: map[string]bool{},
					visitingPkgs: map[string]bool{}, fingerprints: map[string]string{}, imp: &r, cacheSeed: p.cacheSeed,
				}
			}
			if err := p.production.Load(rel); err != nil {
				return err
			}
			break
		}
	}
	// File names and transitive fingerprints distinguish test builds. Packages
	// with identical inputs can share their checked result across both passes.
	h := sha256.New()
	fmt.Fprintf(h, "gofa-package-cache-v2\x00%s\x00%s\x00", p.cacheSeed, p.Module)
	fmt.Fprintf(h, "%s\x00%t\x00", rel, p.CheckOnly)
	if p.TestFilter != nil {
		fmt.Fprintf(h, "filter\x00%q\x00", p.TestFilter.String())
	}
	type input struct {
		path string
		data []byte
		test bool
	}
	inputs := make([]input, 0, len(names))
	for _, name := range names {
		test := strings.HasSuffix(name, "_test.gofa")
		if test && !p.tests {
			continue
		}
		file := filepath.Join(dir, name)
		data, ok := p.Overlay[file]
		var err error
		if !ok {
			data, err = os.ReadFile(file)
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(h, "%s\x00", name)
		h.Write(data)
		h.Write([]byte{0})
		inputs = append(inputs, input{file, data, test})
	}
	probe := p.probe
	if rel != p.Target {
		probe = nil
	}
	sourceKey := fmt.Sprintf("%x", h.Sum(nil))
	// An import-free package has no transitive fingerprints. This also
	// avoids parsing it twice in the production and test passes.
	if probe == nil {
		if e := p.imp.cached(sourceKey); e != nil && e.leaf {
			return p.restorePackage(rel, sourceKey, e)
		}
	}
	all := program{interfaces: map[string][]*function{}, interfacePos: map[string]scanner.Position{}, publicInterfaces: map[string]bool{}}
	var deps []string
	for _, src := range inputs {
		file, data, test := src.path, src.data, src.test
		unit, err := parseSource(file, string(data))
		if err != nil {
			if probe == nil && len(all.imports) == 0 {
				p.imp.remember(sourceKey, &cacheEntry{err: err, leaf: true})
			}
			return err
		}
		if unit.name != "" {
			if all.name != "" && all.name != unit.name {
				return fmt.Errorf("%s: conflicting package names", file)
			}
			all.name = unit.name
		}
		for _, spec := range unit.imports {
			if spec.stdlib {
				if err := p.prepareStdlibSpec(&spec); err != nil {
					if _, ok := err.(*Diagnostic); ok {
						return err
					}
					return fmt.Errorf("%s: import std %s: %w", file, spec.path, err)
				}
				all.imports = append(all.imports, spec)
				continue
			}
			if spec.local {
				dep, err := strconv.Unquote(spec.path)
				if err != nil {
					return err
				}
				target, err := p.resolveGofaImport(dep, p.Root, p.Module)
				if err != nil {
					return fmt.Errorf("%s: %w", file, err)
				}
				if target.main {
					dir := filepath.Join(p.Root, filepath.FromSlash(target.rel))
					if _, statErr := os.Stat(dir); statErr != nil {
						return &Diagnostic{Pos: spec.pathPos, Code: "gofa.import-unresolved", Message: fmt.Sprintf("cannot resolve local Gofa package %q: %v", dep, statErr)}
					}
					if err = p.Load(target.rel); err != nil {
						return err
					}
					if p.main[target.rel] {
						return fmt.Errorf("cannot import executable %s", dep)
					}
					deps = append(deps, target.rel)
					spec.path = strconv.Quote(p.path(target.rel))
				} else {
					gen, err := p.loadExternalGofa(target)
					if err != nil {
						return err
					}
					deps = append(deps, "ext:"+target.importPath)
					spec.path = strconv.Quote(gen)
				}
			}
			all.imports = append(all.imports, spec)
		}
		for name, methods := range unit.interfaces {
			if _, ok := all.interfaces[name]; ok {
				return fmt.Errorf("duplicate interface %s", name)
			}
			all.interfaces[name] = methods
			all.interfacePos[name] = unit.interfacePos[name]
			if unit.publicInterfaces[name] {
				all.publicInterfaces[name] = true
			}
		}
		for _, f := range unit.funcs {
			if f.test != "" && !test {
				return fmt.Errorf("%s: tests belong in _test.gofa files", file)
			}
			all.funcs = append(all.funcs, f)
		}
		all.enums = append(all.enums, unit.enums...)
		all.records = append(all.records, unit.records...)
		all.consts = append(all.consts, unit.consts...)
		all.migrations = append(all.migrations, unit.migrations...)
		all.declDigests = append(all.declDigests, unit.declDigests...)
	}
	if len(inputs) == 0 {
		return fmt.Errorf("%s: no Gofa files", dir)
	}
	if all.hasMain() && all.name != "" && all.name != "main" {
		return fmt.Errorf("%s: main in a library package", dir)
	}
	if all.hasMain() {
		all.name = "main"
	} else if all.name == "" {
		all.name = filepath.Base(dir)
	}
	if !token.IsIdentifier(all.name) || all.name == "_" || all.name == "main" && !all.hasMain() {
		return fmt.Errorf("invalid package or missing main in %s", dir)
	}
	depHash := sha256.New()
	fmt.Fprintf(depHash, "seed\x00%s\x00", p.cacheSeed)
	for _, dep := range deps {
		fmt.Fprintf(h, "dep\x00%s\x00%s\x00", dep, p.fingerprints[dep])
		fmt.Fprintf(depHash, "dep\x00%s\x00%s\x00", dep, p.fingerprints[dep])
	}
	key := sourceKey
	if len(deps) > 0 {
		key = fmt.Sprintf("%x", h.Sum(nil))
	}
	depsKey := fmt.Sprintf("%x", depHash.Sum(nil))
	if probe == nil {
		if entry := p.imp.cached(key); entry != nil {
			return p.restorePackage(rel, key, entry)
		}
	}
	p.fingerprints[rel] = key
	p.fingerprints["import:"+p.path(rel)] = key
	compiled, err := compileUnitProbe(dir, all, p.path(rel), p.imp, probe, compileOptions{depsKey: depsKey, checkOnly: p.CheckOnly, cacheDir: p.FunctionCacheDir, overlay: p.Overlay != nil})
	if err != nil {
		if probe == nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
			p.imp.remember(key, &cacheEntry{err: err, leaf: len(all.imports) == 0})
		}
		return err
	}
	if probe != nil {
		return nil
	}
	p.setGenerated(path.Join(rel, "gofa.go"), compiled)
	p.imp.register(compiled)
	p.main[rel] = all.hasMain()
	var tests strings.Builder
	for _, f := range all.funcs {
		if f.test == "" {
			continue
		}
		if p.TestFilter != nil {
			label, err := strconv.Unquote(f.test)
			if err != nil {
				return err
			}
			if !p.TestFilter.MatchString(label) {
				continue
			}
		}
		if f.pos.Filename != "" && f.pos.Line > 0 {
			fmt.Fprintf(&tests, "//line %s:%d:1\n", f.pos.Filename, f.pos.Line)
		}
		fmt.Fprintf(&tests, "t.Run(%s,func(t *testing.T){ if err:=%s();err!=nil{t.Fatal(err)} })\n", f.test, f.name)
	}
	var testSource []byte
	if tests.Len() > 0 {
		testSource = []byte("package " + all.name + "\nimport \"testing\"\nimport \"os\"\nfunc TestGofa(t *testing.T){\nif err:=os.Chdir(" + strconv.Quote(dir) + ");err!=nil{t.Fatal(err)}\n" + tests.String() + "}\n")
		p.Files[path.Join(rel, "gofa_test.go")] = testSource
		p.MappedFiles[path.Join(rel, "gofa_test.go")] = testSource
	}
	p.imp.remember(key, &cacheEntry{leaf: len(all.imports) == 0, pkg: compiled, main: all.hasMain(), testSource: testSource})
	p.addStdlibFiles()
	return nil
}

func (p *Project) restorePackage(rel, key string, entry *cacheEntry) error {
	if entry.err != nil {
		return entry.err
	}
	p.fingerprints[rel] = key
	p.fingerprints["import:"+p.path(rel)] = key
	p.setGenerated(path.Join(rel, "gofa.go"), entry.pkg)
	if len(entry.testSource) > 0 {
		name := path.Join(rel, "gofa_test.go")
		p.Files[name], p.MappedFiles[name] = entry.testSource, entry.testSource
	}
	p.imp.register(entry.pkg)
	p.main[rel] = entry.main
	p.addStdlibFiles()
	return nil
}

func (p *Project) sourceNames(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	// Include new, unsaved editor documents in the same deterministic order.
	var names []string
	for _, entry := range entries {
		if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".gofa") {
			names = append(names, entry.Name())
		}
	}
	for path := range p.Overlay {
		if filepath.Dir(path) == dir && strings.HasSuffix(path, ".gofa") {
			names = append(names, filepath.Base(path))
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	return names, nil
}

func (p *Project) Write(dir string) error { return p.write(dir, false) }

// WriteMapped writes generated Go with //line directives so runtime stacks
// and Go tool diagnostics refer back to Gofa source locations.
func (p *Project) WriteMapped(dir string) error { return p.write(dir, true) }

func (p *Project) write(dir string, mapped bool) error {
	if p.CheckOnly {
		return errors.New("cannot write a check-only project")
	}
	// Only populate a fresh private directory. Create all generated files
	// before linking dependencies so writes can never follow those links.
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("expected private module directory: %s", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	if len(entries) != 0 {
		return fmt.Errorf("generated module directory must be empty: %s", dir)
	}
	for file, data := range p.Files {
		if mapped && strings.HasSuffix(file, ".go") {
			if mappedData, ok := p.MappedFiles[file]; ok {
				data = mappedData
			}
		}
		clean := path.Clean(file)
		if file == "" || clean != file || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") ||
			strings.HasPrefix(clean, "/") || strings.ContainsAny(file, "\\:\x00") || path.Ext(file) != ".go" {
			return fmt.Errorf("invalid generated file path %q", file)
		}
		target := filepath.Join(dir, filepath.FromSlash(file))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(target, data, 0600); err != nil {
			return err
		}
	}
	return p.writeModule(dir)
}

// IndependentCommands identifies a directory of standalone scripts only if
// every source declares its own entry point and none declares a package.
func IndependentCommands(dir string) ([]string, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var files []string
	for _, d := range entries {
		if d.IsDir() || !strings.HasSuffix(d.Name(), ".gofa") {
			continue
		}
		if strings.HasSuffix(d.Name(), "_test.gofa") {
			return nil, nil
		}
		files = append(files, filepath.Join(dir, d.Name()))
	}
	if len(files) < 2 {
		return nil, nil
	}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			return nil, err
		}
		if !bytes.Contains(data, []byte("main")) {
			return nil, nil
		}
		unit, err := parseSource(file, string(data))
		if err != nil {
			return nil, err
		}
		if !unit.hasMain() || unit.name != "" {
			return nil, nil
		}
	}
	return files, nil
}

// Successful and failed revisions share a bounded LRU. The production
// and test resolver views share this map, including the recency metadata.
const packageCacheLimit = 128

func (r *resolver) cached(key string) *cacheEntry {
	entry := r.cache[key]
	if entry != nil {
		entry.lastUsed = time.Now()
	}
	return entry
}
func (r *resolver) remember(key string, entry *cacheEntry) {
	if r.cache == nil {
		r.cache = map[string]*cacheEntry{}
	}
	if len(r.cache) >= packageCacheLimit && r.cache[key] == nil {
		var oldest string
		for k, e := range r.cache {
			if oldest == "" || e.lastUsed.Before(r.cache[oldest].lastUsed) {
				oldest = k
			}
		}
		delete(r.cache, oldest)
	}
	entry.lastUsed = time.Now()
	r.cache[key] = entry
}
