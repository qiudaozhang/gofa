package compiler

import (
	"go/types"
	"maps"
	"slices"
	"strings"
	"text/scanner"
	"unicode"
	"unicode/utf8"
)

func (v *validator) declarations(prog program) {
	for _, rec := range prog.records {
		v.c.useType(rec.name, "struct", rec.pos, rec.pos, rec.public)
		v.typeBindings(rec.generic)
		if rec.public && !startsUpper(rec.name) {
			v.diags.reportCode(rec.pos, "gofa.semantic-error", "public struct %s must start with an uppercase letter", rec.name)
		}
		generics := map[string]Type{}
		for _, gp := range rec.generic {
			generics[gp.name] = gp.typ
		}
		for _, gp := range rec.generic {
			v.constraint(gp, generics)
		}
		fields := map[string]scanner.Position{}
		for _, f := range rec.fields {
			v.c.use(f.name, FieldSymbol, f.pos, f.pos, f.public, false)
			if _, exists := fields[f.name]; exists {
				v.diags.reportCode(f.pos, "gofa.duplicate-declaration", "duplicate field %s", f.name)
			} else {
				fields[f.name] = f.pos
			}
			v.typeReferences(f.typ)
			v.expr(f.initial, newScope(nil, 0, 0))
			v.checkType(f.typ, f.pos, generics)
		}
	}
	v.typeSites = nil
	for _, d := range prog.consts {
		if !d.typ.IsZero() {
			v.typeReferences(d.typ)
			v.checkType(d.typ, d.namePos, nil)
		}
		v.expr(d.value, newScope(nil, 0, 0))
	}
	for _, d := range prog.enums {
		v.c.useType(d.name, "enum", d.pos, d.pos, d.public)
		if d.public && !startsUpper(d.name) {
			v.diags.reportCode(d.pos, "gofa.semantic-error", "public enum %s must start with an uppercase letter", d.name)
		}
		for _, variant := range d.variants {
			for _, f := range variant.fields {
				v.typeReferences(f.typ)
				v.checkType(f.typ, f.pos, nil)
			}
		}
	}
	for _, name := range slices.Sorted(maps.Keys(prog.interfaces)) {
		v.c.useType(name, "interface", prog.interfacePos[name], prog.interfacePos[name], prog.publicInterfaces[name])
		if prog.publicInterfaces[name] && !startsUpper(name) {
			v.diags.reportCode(prog.interfacePos[name], "gofa.semantic-error", "public interface %s must start with an uppercase letter", name)
		}
		for _, m := range prog.interfaces[name] {
			v.c.use(m.name, MethodSymbol, m.namePos, m.namePos, m.public, false)
			for _, p := range m.params {
				v.typeReferences(p.typ)
				v.checkType(p.typ, p.pos, nil)
			}
			if !m.result.IsZero() {
				v.typeReferences(m.result)
				v.checkType(m.result, m.result.pos, nil)
			}
		}
	}
	for _, f := range prog.funcs {
		generics := map[string]Type{}
		for _, gp := range f.generic {
			generics[gp.name] = gp.typ
		}
		if f.owner != "" {
			if rec := v.c.syms.lookupRecord(f.owner); rec != nil {
				for _, gp := range rec.generic {
					if _, exists := generics[gp.name]; exists {
						v.diags.reportCode(f.pos, CodeSemanticError, "duplicate type parameter %s on method %s", gp.name, f.name)
					}
					generics[gp.name] = gp.typ
				}
				for _, field := range rec.fields {
					if field.goName() == f.goName() {
						v.diags.reportCode(f.pos, "gofa.duplicate-declaration", "duplicate field or method name %s on %s", f.name, rec.name)
						break
					}
				}
			}
		}
		for _, gp := range f.generic {
			v.constraint(gp, generics)
		}
		genericScope := len(f.generic) > 0
		if f.owner != "" {
			if rec := v.c.syms.lookupRecord(f.owner); rec != nil && len(rec.generic) > 0 {
				genericScope = true
			}
		}
		for _, p := range f.params {
			v.checkType(p.typ, p.pos, generics)
			if p.defaultExpr != nil && genericScope {
				v.diags.reportCode(p.pos, "gofa.semantic-error", "default parameters are not supported on generic functions or methods")
			}
		}
		if !f.result.IsZero() {
			v.checkType(f.result, f.result.pos, generics)
		}
		if f.operator != "" {
			v.operatorMethod(f)
		}
	}
}

func (v *validator) operatorMethod(f *function) {
	if f.owner == "" {
		v.diags.reportCode(f.pos, "gofa.semantic-error", "operator %s requires a struct receiver", f.operator)
		return
	}
	if f.mutable {
		v.diags.reportCode(f.pos, "gofa.semantic-error", "operator %s cannot be mutable", f.operator)
	}
	rec := v.c.syms.lookupRecord(f.owner)
	if rec == nil {
		v.diags.reportCode(f.pos, "gofa.semantic-error", "operator %s requires a struct receiver", f.operator)
		return
	}
	if len(rec.generic) > 0 || len(f.generic) > 0 {
		v.diags.reportCode(f.pos, "gofa.semantic-error", "operator %s is not supported on generic types", f.operator)
	}
	if f.operator == "!" && !f.unary {
		v.diags.reportCode(f.pos, "gofa.semantic-error", "operator ! is unary and takes no parameters")
	}
	if !f.explicit {
		v.diags.reportCode(f.pos, "gofa.semantic-error", "operator %s requires an explicit return type", f.operator)
	}
	for _, par := range f.params {
		if par.mutable {
			v.diags.reportCode(par.pos, "gofa.semantic-error", "operator %s cannot take a mutable parameter", f.operator)
		}
		if par.defaultExpr != nil {
			v.diags.reportCode(par.pos, "gofa.semantic-error", "operator %s cannot have default parameters", f.operator)
		}
	}
	if f.explicit && ((!f.unary && (f.operator == "==" || f.operator == "!=" || f.operator == "<" || f.operator == "<=" || f.operator == ">" || f.operator == ">=")) || f.unary && f.operator == "!") && !f.result.IsNamed("bool") {
		v.diags.reportCode(f.result.pos, "gofa.semantic-error", "operator %s must return bool", f.operator)
	}
}

func startsUpper(name string) bool {
	r, _ := utf8.DecodeRuneInString(name)
	return unicode.IsUpper(r)
}

func (v *validator) constraint(gp param, generics map[string]Type) {
	t := gp.typ
	if t.IsZero() || t.IsNamed("any") || t.IsNamed("comparable") {
		return
	}
	pos := t.pos
	if pos.Line == 0 {
		pos = gp.pos
	}
	before := len(v.diags.items)
	v.checkType(t, pos, generics)
	if len(v.diags.items) != before {
		return
	}
	if !v.isInterfaceType(t) {
		v.diags.reportCode(pos, "gofa.semantic-error", "invalid constraint %s for type parameter %s: expected any, comparable, or an interface", t, gp.name)
	}
}

func (v *validator) isInterfaceType(t Type) bool {
	name, args, ok := t.Instance()
	if !ok || len(args) != 0 {
		return false
	}
	if _, exists := v.c.syms.interfaces[name]; exists {
		return true
	}
	if gt := v.c.lookupType(t); gt != nil {
		_, ok := gt.Underlying().(*types.Interface)
		return ok
	}
	return false
}

func (v *validator) checkType(t Type, fallback scanner.Position, generics map[string]Type) {
	if t.IsZero() {
		return
	}
	pos := t.pos
	if pos.Line == 0 {
		pos = fallback
	}
	switch t.kind {
	case kindNamed:
		for _, arg := range t.args {
			v.checkType(arg, pos, generics)
		}
		name := t.name
		if _, exists := generics[name]; exists {
			if len(t.args) > 0 {
				v.diags.reportCode(pos, "gofa.semantic-error", "type parameter %s cannot take type arguments", name)
			}
			return
		}
		if name == "any" || name == "error" {
			if len(t.args) > 0 {
				v.diags.reportCode(pos, "gofa.semantic-error", "%s is not a generic type", name)
			}
			return
		}
		if _, ok := goBasicKinds[name]; ok {
			if len(t.args) > 0 {
				v.diags.reportCode(pos, "gofa.semantic-error", "%s is not a generic type", name)
			}
			return
		}
		if name == "comparable" {
			v.diags.reportCode(pos, "gofa.semantic-error", "comparable is only valid as a type constraint")
			return
		}
		if rec := v.c.syms.lookupRecord(name); rec != nil {
			if len(t.args) != len(rec.generic) {
				v.diags.reportCode(pos, "gofa.semantic-error", "wrong number of type arguments for %s: got %d, want %d", name, len(t.args), len(rec.generic))
			}
			return
		}
		if v.c.syms.lookupEnum(name) != nil {
			if len(t.args) > 0 {
				v.diags.reportCode(pos, "gofa.semantic-error", "%s is not a generic type", name)
			}
			return
		}
		if _, exists := v.c.syms.interfaces[name]; exists {
			if len(t.args) > 0 {
				v.diags.reportCode(pos, "gofa.semantic-error", "%s is not a generic type", name)
			}
			return
		}
		pkg, member, qualified := strings.Cut(name, ".")
		if !qualified {
			v.diags.reportCode(pos, "gofa.unknown-name", "unknown type %s", name)
			return
		}
		if v.c.local[pkg] {
			v.diags.reportCode(pos, "gofa.unknown-name", "unknown type %s", name)
			return
		}
		p := v.c.packages[pkg]
		if p == nil {
			v.diags.reportCode(pos, "gofa.unknown-name", "unknown type %s", name)
			return
		}
		obj := p.Scope().Lookup(member)
		tn, ok := obj.(*types.TypeName)
		if !ok || !tn.Exported() {
			v.diags.reportCode(pos, "gofa.unknown-name", "unknown type %s", name)
			return
		}
		if want := goTypeParamCount(tn.Type()); len(t.args) != want {
			v.diags.reportCode(pos, "gofa.semantic-error", "wrong number of type arguments for %s: got %d, want %d", name, len(t.args), want)
		}
	case kindOptional, kindList, kindPointer:
		if t.elem != nil {
			v.checkType(*t.elem, pos, generics)
		}
	case kindMap:
		if t.key != nil {
			v.checkType(*t.key, pos, generics)
		}
		if t.val != nil {
			v.checkType(*t.val, pos, generics)
		}
		if t.key != nil && !v.comparableType(*t.key, generics) {
			keyPos := t.key.pos
			if keyPos.Line == 0 {
				keyPos = pos
			}
			v.diags.reportCode(keyPos, "gofa.semantic-error", "map key type %s is not comparable", t.key)
		}
	case kindChan:
		if t.elem != nil {
			v.checkType(*t.elem, pos, generics)
		}
	case kindFunc:
		for _, p := range t.params {
			v.checkType(p, pos, generics)
		}
		if t.result != nil {
			v.checkType(*t.result, pos, generics)
		}
	case kindTuple:
		for _, elem := range t.args {
			v.checkType(elem, pos, generics)
		}
	}
}

func goTypeParamCount(t types.Type) int {
	switch u := t.(type) {
	case *types.Named:
		return u.TypeParams().Len()
	case *types.Alias:
		return u.TypeParams().Len()
	}
	return 0
}

func (v *validator) comparableType(t Type, generics map[string]Type) bool {
	return v.comparableTypeSeen(t, generics, map[string]bool{})
}

func (v *validator) comparableTypeSeen(t Type, generics map[string]Type, seen map[string]bool) bool {
	if t.IsZero() {
		return true
	}
	switch t.kind {
	case kindOptional:
		return t.elem == nil || v.comparableTypeSeen(*t.elem, generics, seen)
	case kindList, kindMap, kindFunc:
		return false
	case kindChan, kindPointer:
		return true
	case kindTuple:
		for _, elem := range t.args {
			if !v.comparableTypeSeen(elem, generics, seen) {
				return false
			}
		}
		return true
	case kindNamed:
		if constraint, exists := generics[t.name]; exists {
			// A type parameter is a comparable map key only when its constraint
			// explicitly promises comparable; interface constraints may admit
			// non-comparable named types in Go.
			return constraint.IsNamed("comparable")
		}
		if t.name == "error" || t.name == "any" {
			return true
		}
		if _, ok := goBasicKinds[t.name]; ok {
			return len(t.args) == 0
		}
		key := t.String()
		if seen[key] {
			return true
		}
		if rec := v.c.syms.lookupRecord(t.name); rec != nil {
			if len(t.args) != len(rec.generic) {
				return false
			}
			seen[key] = true
			b := bindings{}
			for i, gp := range rec.generic {
				b[gp.name] = t.args[i]
			}
			for _, f := range rec.fields {
				if !v.comparableTypeSeen(b.apply(f.typ), generics, seen) {
					return false
				}
			}
			return true
		}
		if enum := v.c.syms.lookupEnum(t.name); enum != nil {
			if len(t.args) > 0 {
				return false
			}
			seen[key] = true
			for _, variant := range enum.variants {
				for _, f := range variant.fields {
					if !v.comparableTypeSeen(f.typ, generics, seen) {
						return false
					}
				}
			}
			return true
		}
		if _, exists := v.c.syms.interfaces[t.name]; exists {
			return len(t.args) == 0
		}
		if strings.Contains(t.name, ".") && v.c.local[strings.SplitN(t.name, ".", 2)[0]] {
			return false
		}
		if gt := v.c.lookupType(t); gt != nil {
			return types.Comparable(gt)
		}
		// Unknown or unsupported types are diagnosed by checkType.
		return true
	}
	return true
}
