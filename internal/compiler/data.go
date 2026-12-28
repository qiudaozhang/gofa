package compiler

import (
	"fmt"
	"go/types"
	"maps"
	"strconv"
	"strings"
	"text/scanner"
	"unicode"
	"unicode/utf8"
)

func pointer(mut bool) string {
	if mut {
		return "*"
	}
	return ""
}
func (f field) goName() string {
	if !f.public {
		return f.name
	}
	r, n := utf8.DecodeRuneInString(f.name)
	return string(unicode.ToUpper(r)) + f.name[n:]
}
func (c *compiler) emitData(src *strings.Builder, prog program) {
	for _, r := range prog.records {
		fmt.Fprintf(src, "type %s struct {\n", r.name+typeDeclaration(r.generic))
		for _, f := range r.fields {
			fmt.Fprintln(src, f.goName(), f.typ.String())
		}
		fmt.Fprintln(src, "}")
	}
	if c.helpers["option"] || strings.Contains(src.String(), "__gofaOption[") || hasOptional(c.generated) {
		src.WriteString("type __gofaOption[T any] struct{item T; ok bool}\n")
	}
	for _, h := range helpers {
		if c.helpers[h.name] {
			src.WriteString(h.src + "\n")
		}
	}
}
func hasOptional(src map[string]string) bool {
	for _, s := range src {
		if strings.Contains(s, "__gofaOption[") {
			return true
		}
	}
	return false
}
func (g *lowerer) scope() func() {
	vars, mut, refs, iter := g.vars, g.mutable, g.ref, g.iterating
	g.vars = maps.Clone(vars)
	g.mutable = maps.Clone(mut)
	g.ref = maps.Clone(refs)
	g.iterating = maps.Clone(iter)
	return func() { g.vars = vars; g.mutable = mut; g.ref = refs; g.iterating = iter }
}
func (g *lowerer) bind(name string, typ Type, mut bool) {
	g.vars[name] = typ
	g.mutable[name] = mut
	g.ref[name] = false
}
func (g *lowerer) requireMutable(e *expr) {
	for e.base != nil {
		if e.args != nil || e.safe {
			fail(e.pos, "expected mutable target")
		}
		e = e.base
	}
	if e.args != nil || !g.mutable[e.atom] {
		fail(e.pos, "expected mutable target, use var or mut for %s", e.atom)
	}
}
func (g *lowerer) expected(e *expr, typ Type) value {
	if e.goAdapter != nil {
		v := g.adaptCallback(e)
		if _, optional := typ.OptionalElem(); optional {
			if v.typ.IsOptional() {
				return v
			}
			return value{irComposite{typ: typ.String(), fields: []irField{{key: "item", value: v.code}, {key: "ok", value: irLit{"true"}}}}, typ}
		}
		return v
	}
	if e.kind == "match" {
		return g.matchValue(e, typ)
	}
	if e.kind == "lambda" {
		return g.closure(e, typ)
	}
	target, optional := typ.OptionalElem()
	if e.atom == "nil" {
		if !optional {
			fail(e.pos, "nil requires an optional type")
		}
		return value{irComposite{typ: typ.String()}, typ}
	}
	var v value
	if e.kind == "list" || e.kind == "map" {
		t := typ
		if optional {
			t = target
		}
		v = g.special(e, t)
	} else {
		v = g.eval(e)
	}
	if optional && !v.typ.IsOptional() {
		return value{irComposite{typ: typ.String(), fields: []irField{{key: "item", value: v.code}, {key: "ok", value: irLit{"true"}}}}, typ}
	}
	return v
}
func (g *lowerer) special(e *expr, typ Type) value {
	switch e.kind {
	case "match":
		return g.matchValue(e, typ)
	case "record":
		recordType := typeNamed(e.atom, e.types)
		r, b := g.recordType(recordType)
		if r == nil {
			fail(e.pos, "unknown struct or wrong type arguments for %s", e.atom)
		}
		fields := map[string]field{}
		for _, f := range r.fields {
			if strings.Contains(r.name, ".") && !f.public {
				fail(e.pos, "cannot construct type with private field %s", f.name)
			}
			fields[f.name] = f
		}
		var parts []irField
		o := operands{g: g}
		for i, name := range e.names {
			f, ok := fields[name]
			if !ok {
				fail(e.pos, "unknown or repeated field %s", name)
			}
			parts = append(parts, irField{key: f.goName()})
			o.add(g.expected(e.args[i], b.apply(f.typ)).code)
			delete(fields, name)
		}
		for _, f := range r.fields {
			if _, ok := fields[f.name]; !ok {
				continue
			}
			if f.initial == nil {
				fail(e.pos, "missing field %s", f.name)
			}
			key := "default:" + r.name + "." + f.name
			if g.active[key] {
				fail(f.initial.pos, "recursive field default for %s", f.name)
			}
			g.active[key] = true
			parts = append(parts, irField{key: f.goName()})
			o.add(g.expected(f.initial, b.apply(f.typ)).code)
			delete(g.active, key)
		}
		for i := range parts {
			parts[i].value = o.values[i]
		}
		return value{irComposite{typ: recordType.String(), fields: parts}, recordType}
	case "list", "map":
		return g.literal(e, typ)
	case "slice":
		base := g.eval(e.base)
		o := operands{g: g}
		o.add(base.code)
		o.add(g.eval(e.index).code)
		o.add(g.eval(e.right).code)
		return value{irSlice{x: o.values[0], low: o.values[1], high: o.values[2]}, base.typ}
	case "index":
		return g.index(e, false)
	}
	fail(e.pos, "unexpected %s expression", e.kind)
	return value{}
}
func (g *lowerer) field(e *expr) value {
	if g.isPackage(e) {
		obj := g.packages[e.base.atom].Scope().Lookup(e.atom)
		if obj == nil || !obj.Exported() {
			fail(e.pos, "unknown Go symbol %s", e.atom)
		}
		return value{irSelector{x: irIdent(e.base.atom), name: e.atom}, g.goType(obj.Type())}
	}
	v := g.eval(e.base)
	typ := v.typ
	if t := g.lookupType(typ); t != nil {
		obj, _, _ := types.LookupFieldOrMethod(t, true, nil, e.atom)
		if obj != nil && obj.Exported() {
			return value{irSel(v.code, e.atom), g.goType(obj.Type())}
		}
	}
	if e.safe {
		elem, ok := typ.OptionalElem()
		if !ok {
			fail(e.pos, "?. requires optional receiver")
		}
		typ = elem
	}
	if r, b := g.recordType(typ); r != nil {
		for _, f := range r.fields {
			if f.name == e.atom {
				if strings.Contains(r.name, ".") && !f.public {
					fail(e.pos, "private field %s", f.name)
				}
				f.typ = b.apply(f.typ)
				if !e.safe {
					return value{irSel(v.code, f.goName()), f.typ}
				}
				result := f.typ
				rhs := irExpr(irSel(irSel(v.code, "item"), f.goName()))
				if !result.IsOptional() {
					result = typeOptional(result)
					rhs = irComposite{typ: result.String(), fields: []irField{
						{key: "item", value: rhs},
						{key: "ok", value: irLit{"true"}},
					}}
				}
				t := g.temp()
				g.emit(irVar{name: t, typ: result.String()})
				g.emit(irIf{cond: irSel(v.code, "ok"), body: []irStmt{irOne("=", irIdent(t), rhs)}})
				return value{irIdent(t), result}
			}
		}
	}
	fail(e.pos, "unknown field %s on %s", e.atom, typ.String())
	return value{}
}
func (g *lowerer) coalesce(e *expr, v value) value {
	typ, ok := v.typ.OptionalElem()
	if !ok {
		fail(e.pos, "?? requires optional value")
	}
	t := g.temp()
	g.emit(irOne(":=", irIdent(t), irSel(v.code, "item")))
	body := g.collect(func() {
		if e.right.kind == "raise" {
			if !g.f.throws {
				fail(e.pos, "throw requires throws")
			}
			err := g.eval(e.right.right)
			g.emit(irPropagate{err: err.code})
		} else {
			rhs := g.expected(e.right, typ)
			g.emit(irOne("=", irIdent(t), rhs.code))
		}
	})
	g.emit(irIf{cond: irNot(irSel(v.code, "ok")), body: body})
	return value{irIdent(t), typ}
}
func (g *lowerer) interpolate(e *expr) value {
	text, err := strconv.Unquote(e.atom)
	if err != nil {
		fail(e.pos, "invalid string")
	}
	parts := operands{g: g}
	for {
		literal, rest, found := strings.Cut(text, "${")
		if literal != "" {
			parts.add(irLit{strconv.Quote(literal)})
		}
		if !found {
			break
		}
		code, tail, ok := strings.Cut(rest, "}")
		if !ok {
			fail(e.pos, "unterminated interpolation")
		}
		p := new(parser)
		p.source = code
		p.s.Init(strings.NewReader(code))
		p.s.Filename = e.pos.Filename
		p.s.Error = func(_ *scanner.Scanner, msg string) { fail(e.pos, "%s", msg) }
		p.next()
		x := p.expression(0)
		if p.tok != scanner.EOF {
			fail(e.pos, "invalid interpolation")
		}
		x.pos = e.pos
		v := g.eval(x)
		parts.add(irCallNamed("__gofaFmt.Sprint", v.code))
		text = tail
	}
	g.imports["fmt"] = "__gofaFmt"
	return value{irConcat{parts: parts.values}, typeBasic("string")}
}
func (g *lowerer) isPackage(e *expr) bool {
	return e.base != nil && e.base.base == nil && e.base.args == nil && g.vars[e.base.atom].IsZero() && g.packages[e.base.atom] != nil
}
func (g *lowerer) destructure(s statement) {
	e := s.value
	if e.raw {
		g.rawResults(s)
		return
	}
	if e.base != nil && e.atom == "getEntry" && !e.attempt && len(e.args) == 1 && len(s.names) == 2 {
		v := g.eval(e.base)
		k, t, ok := v.typ.MapKeyVal()
		if !ok {
			fail(e.pos, "getEntry requires Map")
		}
		o := operands{g: g}
		o.add(v.code)
		o.add(g.expected(e.args[0], k).code)
		g.emit(irSimple{
			lhs: []irExpr{irIdent(s.names[0]), irIdent(s.names[1])},
			op:  ":=",
			rhs: []irExpr{irIndex{x: o.values[0], index: o.values[1]}},
		})
		g.bind(s.names[0], t, s.mutable)
		g.bind(s.names[1], typeBasic("bool"), s.mutable)
		return
	}
	if !g.isPackage(e) || e.args == nil || e.attempt {
		fail(s.pos, "expected Go multi-result function")
	}
	obj, ok := g.packages[e.base.atom].Scope().Lookup(e.atom).(*types.Func)
	if !ok || !obj.Exported() {
		fail(e.pos, "unknown Go function %s", e.atom)
	}
	sig := obj.Type().(*types.Signature)
	name := e.base.atom + "." + e.atom
	if e.goInst != nil {
		sig = e.goInst.sig
		name += g.renderGoTypeArgs(e.goInst.typeArgs)
	}
	results := sig.Results()
	if results.Len() != len(s.names) {
		fail(e.pos, "wrong number of bindings")
	}
	if types.Identical(results.At(results.Len()-1).Type(), types.Universe.Lookup("error").Type()) {
		fail(e.pos, "cannot destructure unhandled error")
	}
	args := g.evalArgs(e.args)
	var lhs []irExpr
	for _, n := range s.names {
		lhs = append(lhs, irIdent(n))
	}
	g.emit(irSimple{lhs: lhs, op: ":=", rhs: []irExpr{irCallNamed(name, args...)}})
	for i, n := range s.names {
		g.bind(n, g.goType(results.At(i).Type()), s.mutable)
	}
}
