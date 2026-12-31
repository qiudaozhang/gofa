package compiler

import (
	"context"
	"embed"
	"fmt"
	"io"
	"path/filepath"
	"strconv"
	"strings"
)

// Standard library packages are ordinary Gofa packages embedded in the
// compiler. They are compiled through the same pipeline as user packages and
// emitted next to the program in the generated module.
//
//go:embed stdlibsrc/*/*.gofa
var stdlibFiles embed.FS

//go:embed stdlibsrc/json/strict.go.txt
var strictJSONSource string

//go:embed stdlibsrc/sql/scan.go.txt
var scanSQLSource string

//go:embed stdlibsrc/decimal/decimal.go.txt
var decimalSource string

func standardLibrarySource(name string) ([]byte, error) {
	if name == "" || strings.ContainsAny(name, "/\\.:") || name[0] == '_' {
		return nil, fmt.Errorf("unknown standard library package %q", name)
	}
	data, err := stdlibFiles.ReadFile("stdlibsrc/" + name + "/" + name + ".gofa")
	if err != nil {
		return nil, fmt.Errorf("unknown standard library package %q", name)
	}
	return data, nil
}

func stdlibImportPath(name string) string {
	return "gofa/std/" + name
}

func (r *resolver) stdlibImportPath(name string) string {
	if r != nil && r.stdlibBase != "" {
		return r.stdlibBase + "/" + stdlibDir + "/" + name
	}
	return stdlibImportPath(name)
}

// stdPackage compiles one embedded package at the requested generated Go
// import path. Resolver-level caching keeps its symbol table and type
// identity shared by every importer in the same compilation.
func (r *resolver) stdPackage(name, importPath string) (*compiledPackage, error) {
	if p := r.compiled[importPath]; p != nil {
		return p, nil
	}
	source, err := standardLibrarySource(name)
	if err != nil {
		return nil, err
	}
	file := "std/" + name + ".gofa"
	unit, err := parseUnit(file, strings.NewReader(string(source)))
	if err != nil {
		return nil, err
	}
	if unit.name == "" {
		unit.name = name
	}
	unit.embeddedStdlib = name
	compiled, err := compileUnitProbe(file, unit, importPath, r, nil, compileOptions{})
	if err != nil {
		return nil, err
	}
	r.register(compiled)
	return compiled, nil
}

// compileStdlibSpec resolves a std import for standalone compilation and
// compiler probes. Project builds rewrite imports to module-local packages so
// the generated Go tree contains the library sources as well.
func compileStdlibSpec(r *resolver, spec *importSpec) (*compiledPackage, error) {
	name, err := strconv.Unquote(spec.path)
	if err != nil {
		return nil, err
	}
	path := r.stdlibImportPath(name)
	return r.stdPackage(name, path)
}

// prepareStdlibSpec compiles an embedded package into the project generator
// and rewrites the source import to the module-local Go package path.
func (p *Project) prepareStdlibSpec(spec *importSpec) error {
	name, err := strconv.Unquote(spec.path)
	if err != nil {
		return err
	}
	rel := stdlibDir + "/" + name
	importPath := p.path(rel)
	compiled, err := p.imp.stdPackage(name, importPath)
	if err != nil {
		return &Diagnostic{Pos: spec.pathPos, Code: "gofa.unknown-name", Message: err.Error()}
	}
	p.setGenerated(rel+"/gofa.go", compiled)
	spec.path = strconv.Quote(importPath)
	spec.stdlib = false
	spec.local = true
	return nil
}

// CompileStandalone compiles one standalone .gofa file into a generated
// project, including embedded standard library packages required by its
// standard imports. The root package is written as main.go.
func CompileStandalone(file string, r io.Reader) (*Project, error) {
	return CompileStandaloneWithCache(file, r, "", false)
}

// CompileStandaloneWithCache enables optional CLI snapshots. Reader-based
// library callers default to no persistence, since their input may be private.
func CompileStandaloneWithCache(file string, r io.Reader, cacheDir string, checkOnly bool) (p *Project, err error) {
	defer recoverDiagnostic(&err)
	if strings.ContainsAny(file, "\r\n") {
		return nil, fmt.Errorf("invalid source filename")
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil, err
	}
	p, err = NewProjectContext(context.Background(), filepath.Dir(file), false)
	if err != nil {
		return nil, err
	}
	p.Target = "."
	p.main = map[string]bool{".": true}
	p.Files = map[string][]byte{}
	p.MappedFiles = map[string][]byte{}
	p.visiting = map[string]bool{}
	p.fingerprints = map[string]string{}
	p.CheckOnly = checkOnly
	unit, err := parseSource(file, string(data))
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(file, "_test.gofa") {
		for _, f := range unit.funcs {
			if f.test != "" {
				return nil, fmt.Errorf("%s: tests belong in _test.gofa files", file)
			}
		}
	}
	if unit.name == "" {
		unit.name = "main"
	}
	for i := range unit.imports {
		spec := &unit.imports[i]
		if !spec.stdlib {
			continue
		}
		name, err := strconv.Unquote(spec.path)
		if err != nil {
			return nil, err
		}
		rel := stdlibDir + "/" + name
		importPath := p.path(rel)
		compiled, err := p.imp.stdPackage(name, importPath)
		if err != nil {
			return nil, &Diagnostic{Pos: spec.pathPos, Code: "gofa.unknown-name", Message: err.Error()}
		}
		p.setGenerated(rel+"/gofa.go", compiled)
		spec.path = strconv.Quote(importPath)
		spec.stdlib = false
		spec.local = true
	}
	opts := compileOptions{checkOnly: checkOnly, cacheDir: cacheDir}
	if cacheDir != "" {
		abs, err := filepath.Abs(file)
		if err != nil {
			return nil, err
		}
		opts.depsKey = abs + "\x00" + projectManifest(p)
	}
	compiled, err := compileUnitProbe(file, unit, p.Module, p.imp, nil, opts)
	if err != nil {
		return nil, err
	}
	p.imp.register(compiled)
	p.setGenerated("main.go", compiled)
	p.addStdlibFiles()
	return p, nil
}
