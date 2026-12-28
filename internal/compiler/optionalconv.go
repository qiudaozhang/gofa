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
func (g *lowerer) convertFromForeign(v value, typ Type) value {
	if !typ.HasOptional() {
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
		if elem.HasOptional() {
			itemValue = g.convertFromForeign(itemValue, elem)
		}
		out := g.temp()
		g.emit(irOne(":=", irIdent(out), irComposite{
			typ: typ.String(),
			fields: []irField{
				{key: "item", value: itemValue.code},
				{key: "ok", value: irIdent(ok)},
			},
		}))
		return value{irIdent(out), typ}
	case kindList:
		elem := *typ.elem
		src := g.temp()
		g.emit(irOne(":=", irIdent(src), v.code))
		out := g.temp()
		g.emit(irOne(":=", irIdent(out), irComposite{typ: typ.String()}))
		item := g.temp()
		body := g.collect(func() {
			converted := g.convertFromForeign(value{irIdent(item), elem}, elem)
			g.emit(irOne("=", irIdent(out), irCallNamed("append", irIdent(out), converted.code)))
		})
		g.emit(irFor{rangeLHS: []string{"_", item}, rangeX: irIdent(src), body: body})
		return value{irIdent(out), typ}
	case kindMap:
		keyType, valType := *typ.key, *typ.val
		src := g.temp()
		g.emit(irOne(":=", irIdent(src), v.code))
		out := g.temp()
		g.emit(irOne(":=", irIdent(out), irComposite{typ: typ.String()}))
		key, val := g.temp(), g.temp()
		body := g.collect(func() {
			keyExpr := irExpr(irIdent(key))
			if keyType.HasOptional() {
				converted := g.convertFromForeign(value{irIdent(key), keyType}, keyType)
				keyTemp := g.temp()
				g.emit(irOne(":=", irIdent(keyTemp), converted.code))
				keyExpr = irIdent(keyTemp)
			}
			valExpr := irExpr(irIdent(val))
			if valType.HasOptional() {
				valExpr = g.convertFromForeign(value{irIdent(val), valType}, valType).code
			}
			g.emit(irOne("=", irIndex{x: irIdent(out), index: keyExpr}, valExpr))
		})
		g.emit(irFor{rangeLHS: []string{key, val}, rangeX: irIdent(src), body: body})
		return value{irIdent(out), typ}
	}
	return v
}

// convertToForeign adapts a local optional value to the representation used
// by the target Gofa package. It relies on that package's exported
// GofaMakeOption helper.
func (g *lowerer) convertToForeign(v value, typ Type, pkg string) value {
	if pkg == "" || !typ.HasOptional() {
		return v
	}
	if typ.kind == kindOptional {
		elem := *typ.elem
		tmp := g.temp()
		g.emit(irOne(":=", irIdent(tmp), v.code))
		item := value{irSel(irIdent(tmp), "item"), elem}
		if elem.HasOptional() {
			item = g.convertToForeign(item, elem, pkg)
		}
		call := irCall{
			callee: qualifiedIRName(pkg + ".GofaMakeOption"),
			args:   []irExpr{item.code, irSel(irIdent(tmp), "ok")},
		}
		return value{call, typ}
	}
	return v
}
