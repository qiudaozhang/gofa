package compiler

import "strings"

// Optional values use a package-local __gofaOption[T] representation in the
// generated Go code. At Gofa package boundaries values are converted through
// the generated GofaUnwrap/GofaMakeOption helpers so optionals can cross
// packages without exposing unexported Go types.

// foreignPackageAlias returns the import alias embedded in a qualified type.
func (g *lowerer) foreignPackageAlias(t Type) string {
	name := t.String()
	if dot := strings.IndexByte(name, '.'); dot > 0 {
		pkg := name[:dot]
		if g.local[pkg] {
			return pkg
		}
	}
	return ""
}

// convertFromForeign adapts a value produced by another Gofa package (whose
// optional representation belongs to that package) to this package's local
// representation. Values without optional components are untouched.
// Only optionals written in the declaration belong to the foreign package.
// An optional supplied as a type argument for T already uses the caller's type.
func (g *lowerer) convertFromForeign(v value, declared Type) value {
	typ := v.typ
	if !declared.HasOptional() || typ.kind != declared.kind {
		return v
	}
	switch typ.kind {
	case kindOptional:
		elem := *typ.elem
		item, ok := g.temp(), g.temp()
		g.emit(irSimple{
			lhs: []irExpr{irIdent(item), irIdent(ok)},
			op:  ":=",
			rhs: []irExpr{irCall{callee: irSel(v.code, "GofaUnwrap")}},
		})
		itemValue := value{irIdent(item), elem}
		itemValue = g.convertFromForeign(itemValue, *declared.elem)
		out := g.temp()
		g.emit(irOne(":=", irIdent(out), irComposite{
			typ: typ.String(),
			fields: []irField{
				{key: "item", value: itemValue.code},
				{key: "ok", value: irIdent(ok)},
			},
		}))
		return value{irIdent(out), typ}
	case kindList, kindMap:
		return g.convertContainer(v, declared, "")
	}
	return v
}

// Infer the destination container's type from zero values. The foreign
// option type is private, so it cannot appear in a Go make expression here.
func (g *lowerer) foreignZero(typ, declared Type, pkg string) irExpr {
	if declared.HasOptional() && typ.kind == declared.kind {
		switch typ.kind {
		case kindOptional:
			return irCallExpr(qualifiedIRName(pkg+".GofaMakeOption"), g.foreignZero(*typ.elem, *declared.elem, pkg), irLit{"false"})
		case kindList:
			g.helpers["emptyList"] = true
			return irCallNamed("__gofaEmptyList", g.foreignZero(*typ.elem, *declared.elem, pkg))
		case kindMap:
			g.helpers["emptyMap"] = true
			return irCallNamed("__gofaEmptyMap", g.foreignZero(*typ.key, *declared.key, pkg), g.foreignZero(*typ.val, *declared.val, pkg))
		}
	}
	name := g.temp()
	g.emit(irVar{name: name, typ: typ.String()})
	return irIdent(name)
}

// An empty destination package means conversion into the current package.
func (g *lowerer) convertContainer(v value, declared Type, pkg string) value {
	typ := v.typ
	src, out := g.temp(), g.temp()
	g.emit(irOne(":=", irIdent(src), v.code))
	var empty irExpr = irComposite{typ: typ.String()}
	if pkg != "" {
		empty = g.foreignZero(typ, declared, pkg)
	}
	g.emit(irOne(":=", irIdent(out), empty))
	convert := func(name string, t, pattern Type) irExpr {
		item := value{irIdent(name), t}
		if pkg != "" {
			return g.convertToForeign(item, pattern, pkg).code
		}
		return g.convertFromForeign(item, pattern).code
	}
	key, item := "_", g.temp()
	if typ.kind == kindMap {
		key = g.temp()
	}
	body := g.collect(func() {
		if typ.kind == kindList {
			elem := convert(item, *typ.elem, *declared.elem)
			g.emit(irOne("=", irIdent(out), irCallNamed("append", irIdent(out), elem)))
			return
		}
		k, val := convert(key, *typ.key, *declared.key), convert(item, *typ.val, *declared.val)
		g.emit(irOne("=", irIndex{x: irIdent(out), index: k}, val))
	})
	g.emit(irFor{rangeLHS: []string{key, item}, rangeX: irIdent(src), body: body})
	return value{irIdent(out), typ}
}

// convertToForeign adapts a local optional value to the representation used
// by the target Gofa package. It relies on that package's exported
// GofaMakeOption helper.
func (g *lowerer) convertToForeign(v value, declared Type, pkg string) value {
	typ := v.typ
	if pkg == "" || !declared.HasOptional() || typ.kind != declared.kind {
		return v
	}
	if typ.kind == kindList || typ.kind == kindMap {
		return g.convertContainer(v, declared, pkg)
	}
	if typ.kind == kindOptional {
		elem := *typ.elem
		tmp := g.temp()
		g.emit(irOne(":=", irIdent(tmp), v.code))
		item := value{irSel(irIdent(tmp), "item"), elem}
		item = g.convertToForeign(item, *declared.elem, pkg)
		call := irCall{
			callee: qualifiedIRName(pkg + ".GofaMakeOption"),
			args:   []irExpr{item.code, irSel(irIdent(tmp), "ok")},
		}
		return value{call, typ}
	}
	return v
}
