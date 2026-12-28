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
func optional(t string) string { return "__goraOption[" + t + "]" }
func inner(t string) string {
	if strings.HasPrefix(t, "__goraOption[") {
		return t[len("__goraOption[") : len(t)-1]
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
			fmt.Fprintln(src, f.goName(), f.typ)
		}
		fmt.Fprintln(src, "}")
	}
	if c.helpers["option"] || strings.Contains(src.String(), "__goraOption[") || hasOptional(c.generated) {
		src.WriteString("type __goraOption[T any] struct{item T; ok bool}\n")
	}
	for _, h := range helpers {
		if c.helpers[h.name] {
			src.WriteString(h.src + "\n")
		}
	}
}
func hasOptional(src map[string]string) bool {
	for _, s := range src {
		if strings.Contains(s, "__goraOption[") {
			return true
		}
	}
	return false
}
func (g *generator) scope() func() {
	vars, mut, refs, iter := g.vars, g.mutable, g.ref, g.iterating
	g.vars = maps.Clone(vars)
	g.mutable = maps.Clone(mut)
	g.ref = maps.Clone(refs)
	g.iterating = maps.Clone(iter)
	return func() { g.vars = vars; g.mutable = mut; g.ref = refs; g.iterating = iter }
}
func (g *generator) bind(name, typ string, mut bool) {
	g.vars[name] = typ
	g.mutable[name] = mut
	g.ref[name] = false
}
func (g *generator) requireMutable(e *expr) {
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
func (g *generator) expected(e *expr, typ string) value {
	if e.kind == "match" {
		return g.matchValue(e, typ)
	}
	if e.kind == "lambda" {
		return g.closure(e, typ)
	}
	target := inner(typ)
	if e.atom == "nil" {
		if target == "" {
			fail(e.pos, "nil requires an optional type")
		}
		return value{typ + "{}", typ}
	}
	var v value
	if e.kind == "list" || e.kind == "map" {
		t := typ
		if target != "" {
			t = target
		}
		v = g.special(e, t)
	} else {
		v = g.eval(e)
	}
	if target != "" && inner(v.typ) == "" {
		return value{typ + "{item:" + v.code + ",ok:true}", typ}
	}
	return v
}
func (g *generator) special(e *expr, typ string) value {
	switch e.kind {
	case "match":
		return g.matchValue(e, typ)
	case "record":
		typ := withTypes(e.atom, e.types)
		r, b := g.recordType(typ)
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
		var parts []string
		for i, name := range e.names {
			f, ok := fields[name]
			if !ok {
				fail(e.pos, "unknown or repeated field %s", name)
			}
			parts = append(parts, f.goName()+":"+g.expected(e.args[i], b.apply(f.typ)).code)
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
			parts = append(parts, f.goName()+":"+g.expected(f.initial, b.apply(f.typ)).code)
			delete(g.active, key)
		}
		return value{typ + "{" + strings.Join(parts, ",") + "}", typ}
	case "list", "map":
		return g.literal(e, typ)
	case "slice":
		base := g.eval(e.base)
		lo := g.eval(e.index)
		hi := g.eval(e.right)
		return value{base.code + "[" + lo.code + ":" + hi.code + "]", base.typ}
	case "index":
		return g.index(e, false)
	}
	fail(e.pos, "unexpected %s expression", e.kind)
	return value{}
}
func (g *generator) field(e *expr) value {
	if g.isPackage(e) {
		obj := g.packages[e.base.atom].Scope().Lookup(e.atom)
		if obj == nil || !obj.Exported() {
			fail(e.pos, "unknown Go symbol %s", e.atom)
		}
		return value{e.base.atom + "." + e.atom, g.goType(obj.Type())}
	}
	v := g.eval(e.base)
	typ := v.typ
	if t := g.lookupType(typ); t != nil {
		obj, _, _ := types.LookupFieldOrMethod(t, true, nil, e.atom)
		if obj != nil && obj.Exported() {
			return value{v.code + "." + e.atom, g.goType(obj.Type())}
		}
	}
	if e.safe {
		typ = inner(typ)
		if typ == "" {
			fail(e.pos, "?. requires optional receiver")
		}
	}
	if r, b := g.recordType(typ); r != nil {
		for _, f := range r.fields {
			if f.name == e.atom {
				if strings.Contains(r.name, ".") && !f.public {
					fail(e.pos, "private field %s", f.name)
				}
				f.typ = b.apply(f.typ)
				if !e.safe {
					return value{v.code + "." + f.goName(), f.typ}
				}
				result := f.typ
				rhs := v.code + ".item." + f.goName()
				if inner(result) == "" {
					result = optional(result)
					rhs = result + "{item:" + rhs + ",ok:true}"
				}
				t := g.temp()
				g.line("var %s %s\nif %s.ok { %s = %s }", t, result, v.code, t, rhs)
				return value{t, result}
			}
		}
	}
	fail(e.pos, "unknown field %s on %s", e.atom, typ)
	return value{}
}
func (g *generator) coalesce(e *expr, v value) value {
	typ := inner(v.typ)
	if typ == "" {
		fail(e.pos, "?? requires optional value")
	}
	t := g.temp()
	g.line("%s := %s.item\nif !%s.ok {", t, v.code, v.code)
	if e.right.kind == "raise" {
		if !g.f.throws {
			fail(e.pos, "throw requires throws")
		}
		err := g.eval(e.right.right)
		g.line("\x00%s", err.code)
	} else {
		g.line("%s = %s", t, g.expected(e.right, typ).code)
	}
	g.line("}")
	return value{t, typ}
}
func (g *generator) interpolate(e *expr) value {
	text, err := strconv.Unquote(e.atom)
	if err != nil {
		fail(e.pos, "invalid string")
	}
	var args []string
	for {
		literal, rest, found := strings.Cut(text, "${")
		if literal != "" {
			args = append(args, strconv.Quote(literal))
		}
		if !found {
			break
		}
		code, tail, ok := strings.Cut(rest, "}")
		if !ok {
			fail(e.pos, "unterminated interpolation")
		}
		p := new(parser)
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
		args = append(args, "__goraFmt.Sprint("+v.code+")")
		text = tail
	}
	g.imports["fmt"] = "__goraFmt"
	return value{"(" + strings.Join(args, " + ") + ")", "string"}
}
func (g *generator) isPackage(e *expr) bool {
	return e.base != nil && e.base.base == nil && e.base.args == nil && g.vars[e.base.atom] == "" && g.packages[e.base.atom] != nil
}
func (g *generator) destructure(s statement) {
	e := s.value
	if e.raw {
		g.rawResults(s)
		return
	}
	if e.base != nil && e.atom == "getEntry" && !e.attempt && len(e.args) == 1 && len(s.names) == 2 {
		v := g.eval(e.base)
		k, t := mapTypes(v.typ)
		if k == "" {
			fail(e.pos, "getEntry requires Map")
		}
		key := g.expected(e.args[0], k)
		g.line("%s,%s := %s[%s]", s.names[0], s.names[1], v.code, key.code)
		g.bind(s.names[0], t, s.mutable)
		g.bind(s.names[1], "bool", s.mutable)
		return
	}
	if !g.isPackage(e) || e.args == nil || e.attempt {
		fail(s.pos, "expected Go multi-result function")
	}
	obj, ok := g.packages[e.base.atom].Scope().Lookup(e.atom).(*types.Func)
	if !ok || !obj.Exported() {
		fail(e.pos, "unknown Go function %s", e.atom)
	}
	results := obj.Type().(*types.Signature).Results()
	if results.Len() != len(s.names) {
		fail(e.pos, "wrong number of bindings")
	}
	if types.Identical(results.At(results.Len()-1).Type(), types.Universe.Lookup("error").Type()) {
		fail(e.pos, "cannot destructure unhandled error")
	}
	var args []string
	for _, a := range e.args {
		args = append(args, g.eval(a).code)
	}
	g.line("%s := %s.%s(%s)", strings.Join(s.names, ","), e.base.atom, e.atom, strings.Join(args, ","))
	for i, n := range s.names {
		g.bind(n, types.TypeString(results.At(i).Type(), func(p *types.Package) string { return p.Name() }), s.mutable)
	}
}
