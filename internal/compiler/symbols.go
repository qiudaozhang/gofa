package compiler

import (
	"go/types"
	"maps"
	"slices"
)

// compiledPackage is the completed result of compiling one Gora package. It
// carries the generated Go source plus the exported metadata needed by
// importers, without exposing compiler internals for mutation.
type compiledPackage struct {
	path       string
	name       string
	source     []byte
	typesPkg   *types.Package
	funcs      map[string]*function
	records    map[string]*record
	interfaces []string
}

// packageSymbols is the declaration table for one package. All top-level
// functions, methods and interface methods live in funcs keyed by key();
// structs, enums and interfaces are indexed separately.
type packageSymbols struct {
	funcs      map[string]*function
	records    map[string]*record
	enums      map[string]*enumeration
	interfaces map[string][]*function
}

// collectSymbols validates and indexes all declarations in a package before
// code generation begins. Declaration conflicts are diagnosed here rather than
// being discovered as a side effect of emitting Go code.
func collectSymbols(prog program) (*packageSymbols, error) {
	s := &packageSymbols{
		funcs:      map[string]*function{},
		records:    map[string]*record{},
		enums:      map[string]*enumeration{},
		interfaces: map[string][]*function{},
	}
	var diags collector
	for _, d := range prog.enums {
		if s.enums[d.name] != nil {
			diags.report(d.pos, "duplicate enum %s", d.name)
			continue
		}
		s.enums[d.name] = d
	}
	for _, rec := range prog.records {
		if s.records[rec.name] != nil {
			diags.report(rec.pos, "duplicate struct %s", rec.name)
			continue
		}
		s.records[rec.name] = rec
	}
	ifaceNames := slices.Sorted(maps.Keys(prog.interfaces))
	for _, name := range ifaceNames {
		s.interfaces[name] = prog.interfaces[name]
	}
	generated := map[string]bool{}
	add := func(f *function) {
		key := f.key()
		if s.funcs[key] != nil {
			diags.report(f.pos, "duplicate function %s", key)
			return
		}
		generatedName := f.owner + "." + f.goName()
		if generated[generatedName] {
			diags.report(f.pos, "duplicate generated name %s", f.goName())
		}
		generated[generatedName] = true
		s.funcs[key] = f
	}
	for _, f := range prog.funcs {
		add(f)
	}
	for _, name := range ifaceNames {
		for _, m := range prog.interfaces[name] {
			add(m)
		}
	}
	return s, diags.err()
}

// bindLocalImport copies the public declarations of a compiled Gora package
// under the import alias and qualifies their local type references.
func (s *packageSymbols) bindLocalImport(alias string, exports *compiledPackage) {
	qualify := bindings{}
	for name := range exports.records {
		qualify[name] = typeNamed(alias+"."+name, nil)
	}
	for _, name := range exports.interfaces {
		qualify[name] = typeNamed(alias+"."+name, nil)
	}
	for name, rec := range exports.records {
		aliasName := alias + "." + name
		if s.records[aliasName] != nil {
			continue
		}
		copy := *rec
		copy.name = aliasName
		copy.fields = append([]field(nil), rec.fields...)
		for i := range copy.fields {
			copy.fields[i].typ = qualify.apply(copy.fields[i].typ)
		}
		s.records[aliasName] = &copy
	}
	for name, f := range exports.funcs {
		key := alias + "." + name
		if s.funcs[key] != nil {
			fail(f.pos, "duplicate function %s", key)
		}
		imported := *f
		imported.explicit = true
		imported.result = qualify.apply(f.result)
		imported.params = append([]param(nil), f.params...)
		for i, par := range imported.params {
			imported.params[i].typ = qualify.apply(par.typ)
		}
		s.funcs[key] = &imported
	}
}

func (s *packageSymbols) lookupFunction(key string) *function { return s.funcs[key] }
func (s *packageSymbols) lookupRecord(name string) *record    { return s.records[name] }
func (s *packageSymbols) lookupEnum(name string) *enumeration { return s.enums[name] }
