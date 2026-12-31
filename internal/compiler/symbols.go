package compiler

import (
	"go/types"
	"maps"
	"slices"
	"strings"
	"text/scanner"
)

// compiledPackage is the completed result of compiling one Gofa package. It
// carries the generated Go source plus the exported metadata needed by
// importers, without exposing compiler internals for mutation.
type compiledPackage struct {
	lints      []Lint
	path       string
	name       string
	source     []byte
	mapped     []byte
	typesPkg   *types.Package
	funcs      map[string]*function
	consts     map[string]*constant
	records    map[string]*record
	enums      map[string]*enumeration
	interfaces []string
	// interfaceMethods carries the public interface method signatures of a
	// compiled package so importers can type-check calls and constraints.
	interfaceMethods map[string][]*function
	interfacePos     map[string]scanner.Position
	// typeInfo records inferred expression types for editor hover queries.
	typeInfo map[string][]typedSpan
	uses     []SymbolUse
	// qualifiers maps type qualifiers used in this package's public signatures
	// to the actual imported package path, so importers can re-qualify types.
	qualifiers map[string]string
}

// packageSymbols is the declaration table for one package. All top-level
// functions, methods and interface methods live in funcs keyed by key();
// structs, enums and interfaces are indexed separately.
type packageSymbols struct {
	funcs           map[string]*function
	consts          map[string]*constant
	records         map[string]*record
	enums           map[string]*enumeration
	interfaces      map[string][]*function
	interfacePos    map[string]scanner.Position
	interfacePublic map[string]bool
}

// collectSymbols validates and indexes all declarations in a package before
// code generation begins. Declaration conflicts are diagnosed here rather than
// being discovered as a side effect of emitting Go code.
func collectSymbols(prog program) (*packageSymbols, error) {
	s := &packageSymbols{
		funcs:           map[string]*function{},
		consts:          map[string]*constant{},
		records:         map[string]*record{},
		enums:           map[string]*enumeration{},
		interfaces:      map[string][]*function{},
		interfacePos:    map[string]scanner.Position{},
		interfacePublic: map[string]bool{},
	}
	var diags collector
	for _, d := range prog.enums {
		if s.enums[d.name] != nil {
			diags.report(d.pos, "duplicate enum %s", d.name)
			continue
		}
		if _, exists := prog.interfaces[d.name]; exists {
			diags.report(d.pos, "duplicate type %s", d.name)
			continue
		}
		s.enums[d.name] = d
	}
	for _, rec := range prog.records {
		if s.records[rec.name] != nil {
			diags.report(rec.pos, "duplicate struct %s", rec.name)
			continue
		}
		if s.enums[rec.name] != nil {
			diags.report(rec.pos, "duplicate type %s", rec.name)
			continue
		}
		if _, exists := prog.interfaces[rec.name]; exists {
			diags.report(rec.pos, "duplicate type %s", rec.name)
			continue
		}
		s.records[rec.name] = rec
	}
	ifaceNames := slices.Sorted(maps.Keys(prog.interfaces))
	for _, name := range ifaceNames {
		s.interfaces[name] = prog.interfaces[name]
		s.interfacePos[name] = prog.interfacePos[name]
		s.interfacePublic[name] = prog.publicInterfaces[name]
	}
	packageNames := map[string]bool{}
	for name := range s.enums {
		packageNames[name] = true
	}
	for name := range s.records {
		packageNames[name] = true
	}
	for name := range s.interfaces {
		packageNames[name] = true
	}
	for _, d := range prog.consts {
		if s.consts[d.name] != nil || packageNames[d.name] {
			diags.report(d.pos, "duplicate constant %s", d.name)
			continue
		}
		s.consts[d.name] = d
		packageNames[d.name] = true
	}
	generated := map[string]bool{}
	add := func(f *function) {
		key := f.key()
		if s.funcs[key] != nil {
			diags.report(f.pos, "duplicate function %s", key)
			return
		}
		owner := f.owner
		if f.genericMethod() {
			owner = ""
		}
		generatedName := owner + "." + f.goName()
		if generated[generatedName] {
			diags.report(f.pos, "duplicate generated name %s", f.goName())
		}
		if owner == "" && packageNames[f.goName()] {
			diags.report(f.pos, "duplicate package name %s", f.goName())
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

// bindLocalImport copies the public declarations of a compiled Gofa package
// under the import alias and qualifies their local and imported type
// references.
func (s *packageSymbols) bindLocalImport(alias string, exports *compiledPackage, aliasFor func(string) string) {
	qualify := bindings{}
	for name := range exports.records {
		qualify[name] = typeNamed(alias+"."+name, nil)
	}
	for name := range exports.enums {
		qualify[name] = typeNamed(alias+"."+name, nil)
	}
	for _, name := range exports.interfaces {
		qualify[name] = typeNamed(alias+"."+name, nil)
	}
	// Receiver and method type parameters shadow package-level declarations.
	// Clone only on a collision, keeping the export table immutable.
	scoped := func(groups ...[]param) func(Type) Type {
		names := qualify
		cloned := false
		for _, group := range groups {
			for _, gp := range group {
				if _, ok := names[gp.name]; !ok {
					continue
				}
				if !cloned {
					names = maps.Clone(qualify)
					cloned = true
				}
				delete(names, gp.name)
			}
		}
		return func(t Type) Type {
			return names.apply(requalifyType(t, exports.qualifiers, aliasFor))
		}
	}
	applyType := scoped()
	for name, d := range exports.consts {
		aliasName := alias + "." + name
		if s.consts[aliasName] != nil {
			continue
		}
		cp := *d
		cp.typ = applyType(d.typ)
		s.consts[aliasName] = &cp
	}
	for name, d := range exports.enums {
		aliasName := alias + "." + name
		if s.enums[aliasName] != nil {
			continue
		}
		cp := *d
		cp.name = aliasName
		cp.variants = make([]variant, len(d.variants))
		for i, variant := range d.variants {
			cv := variant
			cv.fields = append([]param(nil), variant.fields...)
			for j := range cv.fields {
				cv.fields[j].typ = applyType(cv.fields[j].typ)
			}
			cp.variants[i] = cv
		}
		s.enums[aliasName] = &cp
	}
	for name, rec := range exports.records {
		aliasName := alias + "." + name
		if s.records[aliasName] != nil {
			continue
		}
		applyType := scoped(rec.generic)
		copy := *rec
		copy.name = aliasName
		copy.fields = append([]field(nil), rec.fields...)
		for i := range copy.fields {
			copy.fields[i].typ = applyType(copy.fields[i].typ)
		}
		copy.generic = append([]param(nil), rec.generic...)
		for i := range copy.generic {
			copy.generic[i].typ = applyType(copy.generic[i].typ)
		}
		s.records[aliasName] = &copy
	}
	for name, f := range exports.funcs {
		key := alias + "." + name
		if s.funcs[key] != nil {
			fail(f.pos, "duplicate function %s", key)
		}
		var receiver []param
		if rec := exports.records[f.owner]; rec != nil {
			receiver = rec.generic
		}
		applyType := scoped(receiver, f.generic)
		imported := *f
		imported.explicit = true
		imported.result = applyType(f.result)
		imported.params = append([]param(nil), f.params...)
		for i, par := range imported.params {
			imported.params[i].typ = applyType(par.typ)
			if par.defaultRef != "" {
				imported.params[i].defaultRef = alias + "." + par.defaultRef
			}
		}
		imported.generic = append([]param(nil), f.generic...)
		for i := range imported.generic {
			imported.generic[i].typ = applyType(imported.generic[i].typ)
		}
		s.funcs[key] = &imported
	}
	for _, name := range exports.interfaces {
		aliasName := alias + "." + name
		var copied []*function
		for _, m := range exports.interfaceMethods[name] {
			cp := *m
			cp.owner = aliasName
			cp.explicit = true
			cp.result = applyType(m.result)
			cp.params = append([]param(nil), m.params...)
			for i := range cp.params {
				cp.params[i].typ = applyType(cp.params[i].typ)
			}
			cp.generic = append([]param(nil), m.generic...)
			for i := range cp.generic {
				cp.generic[i].typ = applyType(cp.generic[i].typ)
			}
			key := cp.key()
			if s.funcs[key] != nil {
				fail(m.pos, "duplicate function %s", key)
			}
			s.funcs[key] = &cp
			copied = append(copied, &cp)
		}
		s.interfaces[aliasName] = copied
		if pos, ok := exports.interfacePos[name]; ok {
			s.interfacePos[aliasName] = pos
		}
		s.interfacePublic[aliasName] = true
	}
}

func (s *packageSymbols) lookupFunction(key string) *function { return s.funcs[key] }
func (s *packageSymbols) lookupConst(name string) *constant   { return s.consts[name] }
func (s *packageSymbols) lookupRecord(name string) *record    { return s.records[name] }
func (s *packageSymbols) lookupEnum(name string) *enumeration { return s.enums[name] }

func requalifyType(t Type, qualifiers map[string]string, aliasFor func(string) string) Type {
	requalifyName := func(name string) string {
		q, member, ok := strings.Cut(name, ".")
		if !ok || q == "" {
			return name
		}
		target := qualifiers[q]
		if target == "" || aliasFor == nil {
			return name
		}
		alias := aliasFor(target)
		if alias == "" || alias == q {
			return name
		}
		return alias + "." + member
	}
	switch t.kind {
	case kindNamed:
		args := make([]Type, len(t.args))
		for i, arg := range t.args {
			args[i] = requalifyType(arg, qualifiers, aliasFor)
		}
		return typeNamed(requalifyName(t.name), args)
	case kindOptional:
		if t.elem == nil {
			return Type{}
		}
		return typeOptional(requalifyType(*t.elem, qualifiers, aliasFor))
	case kindList:
		if t.elem == nil {
			return Type{}
		}
		return typeList(requalifyType(*t.elem, qualifiers, aliasFor))
	case kindMap:
		if t.key == nil || t.val == nil {
			return Type{}
		}
		return typeMap(requalifyType(*t.key, qualifiers, aliasFor), requalifyType(*t.val, qualifiers, aliasFor))
	case kindChan:
		if t.elem == nil {
			return Type{}
		}
		return typeChan(t.dir, requalifyType(*t.elem, qualifiers, aliasFor))
	case kindFunc:
		params := make([]Type, len(t.params))
		for i, p := range t.params {
			params[i] = requalifyType(p, qualifiers, aliasFor)
		}
		if t.result == nil {
			return typeFunc(params, Type{})
		}
		return typeFunc(params, requalifyType(*t.result, qualifiers, aliasFor))
	case kindPointer:
		if t.elem == nil {
			return Type{}
		}
		return typePointer(requalifyType(*t.elem, qualifiers, aliasFor))
	case kindTuple:
		args := make([]Type, len(t.args))
		for i, arg := range t.args {
			args[i] = requalifyType(arg, qualifiers, aliasFor)
		}
		return typeTuple(args)
	default:
		return t
	}
}
