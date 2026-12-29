package compiler

import (
	"fmt"
	"strconv"
	"strings"
)

func (d *enumeration) find(name string) variant {
	for _, v := range d.variants {
		if v.name == name {
			return v
		}
	}
	return variant{}
}
func (v variant) slot(i int) string { return fmt.Sprintf("v%d_%d", v.tag, i) }

func enumPackage(d *enumeration) string {
	if i := strings.LastIndexByte(d.name, '.'); i >= 0 {
		return d.name[:i]
	}
	return ""
}
func enumTypeName(d *enumeration) string {
	if i := strings.LastIndexByte(d.name, '.'); i >= 0 {
		return d.name[i+1:]
	}
	return d.name
}
func enumConstructorName(d *enumeration, v variant) string {
	return "New" + exported(enumTypeName(d)) + exported(v.name)
}
func enumGetterName(v variant, i int) string {
	return fmt.Sprintf("GofaVariant%s%d", exported(v.name), i)
}

// enumConstructor recognizes variant construction/constant expressions for
// both local enums (E.A) and imported enums (pkg.E.A).
func (c *compiler) enumConstructor(e *expr) (*enumeration, bool) {
	if e == nil || e.kind != "" || e.left != nil || e.right != nil || e.base == nil {
		return nil, false
	}
	b := e.base
	if b.kind != "" || b.left != nil || b.right != nil || b.args != nil {
		return nil, false
	}
	if b.base == nil {
		if d := c.syms.lookupEnum(b.atom); d != nil {
			return d, true
		}
		return nil, false
	}
	pkg := b.base
	if pkg.base != nil || pkg.args != nil || pkg.kind != "" || pkg.left != nil || pkg.right != nil || !c.local[pkg.atom] {
		return nil, false
	}
	if d := c.syms.lookupEnum(pkg.atom + "." + b.atom); d != nil {
		return d, true
	}
	return nil, false
}

func (c *compiler) declareEnums(src *strings.Builder, p program) {
	for _, d := range p.enums {
		fmt.Fprintf(src, "type %s struct {\n tag int\n", d.name)
		for _, v := range d.variants {
			for i, f := range v.fields {
				fmt.Fprintln(src, v.slot(i), f.typ.String())
			}
		}
		fmt.Fprintln(src, "}")
		if d.public {
			fmt.Fprintf(src, "func (v %s) GofaTag() int { return v.tag }\n", d.name)
			for _, v := range d.variants {
				var params, init []string
				for i, p := range v.fields {
					slot := v.slot(i)
					params = append(params, slot+" "+p.typ.String())
					init = append(init, slot+":"+slot)
				}
				fmt.Fprintf(src, "func %s(%s) %s { return %s{tag:%d,%s} }\n", enumConstructorName(d, v), strings.Join(params, ","), d.name, d.name, v.tag, strings.Join(init, ","))
				fmt.Fprintf(src, "func (v %s) Is%s() bool { return v.tag==%d }\n", d.name, exported(v.name), v.tag)
				for i, p := range v.fields {
					fmt.Fprintf(src, "func (v %s) %s() %s { return v.%s }\n", d.name, enumGetterName(v, i), p.typ.String(), v.slot(i))
				}
			}
		}
	}
}
func (g *lowerer) enumValue(e *expr) value {
	d := e.enumType
	v := e.enumVariant
	if d == nil || v.tag == 0 {
		fail(e.pos, "missing enum resolution")
	}
	o := operands{g: g}
	pkg := enumPackage(d)
	for i, a := range e.args {
		typ := v.fields[i].typ
		arg := g.expected(a, typ)
		o.add(g.convertToForeign(arg, typ, pkg).code)
	}
	if pkg != "" {
		return value{irCallNamed(pkg+"."+enumConstructorName(d, v), o.values...), typeNamed(d.name, nil)}
	}
	fields := []irField{{key: "tag", value: irLit{strconv.Itoa(v.tag)}}}
	for i, arg := range o.values {
		fields = append(fields, irField{key: v.slot(i), value: arg})
	}
	return value{irComposite{typ: d.name, fields: fields}, typeNamed(d.name, nil)}
}
func (g *lowerer) matchOptional(e *expr, input value, elem Type, resultType Type) value {
	opt := g.temp()
	g.emit(irOne(":=", irIdent(opt), input.code))
	done := g.temp()
	g.emit(irOne(":=", irIdent(done), irLit{"false"}))
	result := g.temp()
	hasResult := !resultType.IsZero() && !isVoidType(resultType)
	if hasResult {
		g.emit(irVar{name: result, typ: resultType.String()})
	}
	for _, arm := range e.arms {
		restore := g.scope()
		var cond irExpr
		switch {
		case arm.nilPattern:
			cond = irNot(irSel(irIdent(opt), "ok"))
		case arm.somePattern:
			cond = irSel(irIdent(opt), "ok")
		default:
			cond = irLit{"true"}
		}
		body := g.collect(func() {
			if arm.somePattern {
				for _, name := range arm.names {
					if name != "_" {
						g.emit(irOne(":=", irIdent(name), irSel(irIdent(opt), "item")))
						g.emit(irOne("=", irIdent("_"), irIdent(name)))
						g.bind(name, elem, false)
					}
				}
			} else if arm.binding != "" && arm.binding != "_" {
				g.emit(irOne(":=", irIdent(arm.binding), irIdent(opt)))
				g.emit(irOne("=", irIdent("_"), irIdent(arm.binding)))
				g.bind(arm.binding, input.typ, false)
			}
			finish := func() {
				if hasResult {
					v := g.expected(arm.result, resultType)
					g.emit(irOne("=", irIdent(result), v.code))
				} else {
					g.eval(arm.result)
				}
				g.emit(irOne("=", irIdent(done), irLit{"true"}))
			}
			if arm.guard != nil {
				guard := g.eval(arm.guard)
				guardBody := g.collect(finish)
				g.emit(irIf{cond: guard.code, body: guardBody})
			} else {
				finish()
			}
		})
		restore()
		g.emit(irIf{cond: irNot(irIdent(done)), body: []irStmt{
			irIf{cond: cond, body: body},
		}})
	}
	if hasResult {
		return value{code: irIdent(result), typ: resultType}
	}
	return value{typ: resultType}
}

func (g *lowerer) matchValue(e *expr, expected Type) value {
	input := g.eval(e.base)
	if elem, ok := input.typ.OptionalElem(); ok {
		return g.matchOptional(e, input, elem, e.typ)
	}
	d := e.enumType
	if len(e.arms) == 0 {
		fail(e.pos, "empty match")
	}
	subject, result := g.temp(), g.temp()
	g.emit(irOne(":=", irIdent(subject), input.code))
	g.emit(irOne("=", irIdent("_"), irIdent(subject)))
	tag := irExpr(irSel(irIdent(subject), "tag"))
	importedEnum := d != nil && enumPackage(d) != ""
	if importedEnum {
		tag = irCallExpr(irSel(irIdent(subject), "GofaTag"))
	}
	if d != nil {
		cond := irBinary{
			op: "||", bare: true,
			x: irBinary{op: "<", x: tag, y: irLit{"1"}, bare: true},
			y: irBinary{op: ">", x: tag, y: irLit{strconv.Itoa(len(d.variants))}, bare: true},
		}
		panicStmt := irExprStmt{irCallNamed("panic", irLit{strconv.Quote("invalid " + d.name + " tag")})}
		g.emit(irIf{cond: cond, body: []irStmt{panicStmt}})
	}
	// Use an ordinary switch so break leaves the match while try can still
	// return from the enclosing Gofa function.
	var body []irStmt
	sub := &lowerer{
		compiler: g.compiler, f: g.f, body: &body,
		vars: g.vars, mutable: g.mutable, ref: g.ref, iterating: g.iterating,
		seq: g.seq, cleanup: g.cleanup,
	}
	typ := expected
	for _, arm := range e.arms {
		restore := sub.scope()
		sub.mark(arm.pos)
		v := arm.resolvedVariant
		var armCond irExpr
		blockForm := false
		switch {
		case arm.owner != "":
			if v.tag == 0 {
				fail(arm.pos, "missing match resolution")
			}
			armCond = irBinary{op: "==", x: tag, y: irLit{strconv.Itoa(v.tag)}, bare: true}
		case len(arm.literals) > 0:
			var tests []irExpr
			for _, lit := range arm.literals {
				tests = append(tests, irBinary{op: "==", x: irIdent(subject), y: irLit{lit}, bare: true})
			}
			if len(tests) == 1 {
				armCond = tests[0]
			} else {
				armCond = tests[0]
				for _, t := range tests[1:] {
					armCond = irBinary{op: "||", x: armCond, y: t, bare: true}
				}
			}
		default:
			blockForm = true
			if arm.binding != "_" {
				sub.bind(arm.binding, input.typ, false)
			}
		}
		armBody := sub.collect(func() {
			switch {
			case arm.owner != "":
				for i, name := range arm.names {
					if name == "_" {
						continue
					}
					var field irExpr
					if importedEnum {
						field = irCallExpr(irSel(irIdent(subject), enumGetterName(v, i)))
						typ := v.fields[i].typ
						field = sub.convertFromForeign(value{field, typ}, typ).code
					} else {
						field = irSel(irIdent(subject), v.slot(i))
					}
					sub.emit(irOne(":=", irIdent(name), field))
					sub.emit(irOne("=", irIdent("_"), irIdent(name)))
					sub.bind(name, v.fields[i].typ, false)
				}
			case blockForm:
				if arm.binding != "_" {
					sub.emit(irOne(":=", irIdent(arm.binding), irIdent(subject)))
					sub.emit(irOne("=", irIdent("_"), irIdent(arm.binding)))
				}
			}
			finish := func() {
				v := sub.expected(arm.result, typ)
				if typ.IsZero() {
					typ = v.typ
				}
				sub.emit(irOne("=", irIdent(result), v.code))
				sub.emit(irBranch{kind: "break"})
			}
			if arm.guard != nil {
				cond := sub.eval(arm.guard)
				guardBody := sub.collect(finish)
				sub.emit(irIf{cond: cond.code, body: guardBody})
			} else {
				finish()
			}
		})
		if blockForm {
			sub.emit(irBlock{body: armBody})
		} else {
			sub.emit(irIf{cond: armCond, body: armBody})
		}
		restore()
	}
	g.seq = sub.seq
	g.emit(irVar{name: result, typ: typ.String()})
	g.emit(irSwitch{clauses: []irClause{{defaultCase: true, body: *sub.body}}})
	return value{irIdent(result), typ}
}

func (g *lowerer) matchStatement(e *expr) {
	input := g.eval(e.base)
	if elem, ok := input.typ.OptionalElem(); ok {
		g.matchOptionalStatement(e, input, elem)
		return
	}
	d := e.enumType
	if len(e.arms) == 0 {
		fail(e.pos, "empty match")
	}
	subject, done := g.temp(), g.temp()
	g.emit(irOne(":=", irIdent(subject), input.code))
	g.emit(irOne("=", irIdent("_"), irIdent(subject)))
	g.emit(irOne(":=", irIdent(done), irLit{"false"}))
	tag := irExpr(irSel(irIdent(subject), "tag"))
	importedEnum := d != nil && enumPackage(d) != ""
	if importedEnum {
		tag = irCallExpr(irSel(irIdent(subject), "GofaTag"))
	}
	if d != nil {
		cond := irBinary{
			op: "||", bare: true,
			x: irBinary{op: "<", x: tag, y: irLit{"1"}, bare: true},
			y: irBinary{op: ">", x: tag, y: irLit{strconv.Itoa(len(d.variants))}, bare: true},
		}
		panicStmt := irExprStmt{irCallNamed("panic", irLit{strconv.Quote("invalid " + d.name + " tag")})}
		g.emit(irIf{cond: cond, body: []irStmt{panicStmt}})
	}
	for _, arm := range e.arms {
		restore := g.scope()
		g.mark(arm.pos)
		v := arm.resolvedVariant
		var pattern irExpr
		bind := func() {}
		switch {
		case arm.owner != "":
			if v.tag == 0 {
				fail(arm.pos, "missing match resolution")
			}
			pattern = irBinary{op: "==", x: tag, y: irLit{strconv.Itoa(v.tag)}, bare: true}
			bind = func() {
				for i, name := range arm.names {
					if name == "_" {
						continue
					}
					var field irExpr
					if importedEnum {
						field = irCallExpr(irSel(irIdent(subject), enumGetterName(v, i)))
						typ := v.fields[i].typ
						field = g.convertFromForeign(value{field, typ}, typ).code
					} else {
						field = irSel(irIdent(subject), v.slot(i))
					}
					g.emit(irOne(":=", irIdent(name), field))
					g.emit(irOne("=", irIdent("_"), irIdent(name)))
					g.bind(name, v.fields[i].typ, false)
				}
			}
		case len(arm.literals) > 0:
			var tests []irExpr
			for _, lit := range arm.literals {
				tests = append(tests, irBinary{op: "==", x: irIdent(subject), y: irLit{lit}, bare: true})
			}
			pattern = tests[0]
			for _, t := range tests[1:] {
				pattern = irBinary{op: "||", x: pattern, y: t, bare: true}
			}
		default:
			pattern = irLit{"true"}
			if arm.binding != "" && arm.binding != "_" {
				name := arm.binding
				bind = func() {
					g.emit(irOne(":=", irIdent(name), irIdent(subject)))
					g.emit(irOne("=", irIdent("_"), irIdent(name)))
					g.bind(name, input.typ, false)
				}
			}
		}
		armBody := g.collect(func() {
			bind()
			if arm.guard != nil {
				guard := g.eval(arm.guard)
				inner := g.collect(func() {
					g.block(arm.body, nil)
					g.emit(irOne("=", irIdent(done), irLit{"true"}))
				})
				g.emit(irIf{cond: guard.code, body: inner})
			} else {
				g.block(arm.body, nil)
				g.emit(irOne("=", irIdent(done), irLit{"true"}))
			}
		})
		cond := irBinary{op: "&&", bare: true, x: irNot(irIdent(done)), y: irParen{pattern}}
		g.emit(irIf{cond: cond, body: armBody})
		restore()
	}
	g.emit(irOne("=", irIdent("_"), irIdent(done)))
}

func (g *lowerer) matchOptionalStatement(e *expr, input value, elem Type) {
	opt, done := g.temp(), g.temp()
	g.emit(irOne(":=", irIdent(opt), input.code))
	g.emit(irOne(":=", irIdent(done), irLit{"false"}))
	for _, arm := range e.arms {
		restore := g.scope()
		var pattern irExpr
		switch {
		case arm.nilPattern:
			pattern = irNot(irSel(irIdent(opt), "ok"))
		case arm.somePattern:
			pattern = irSel(irIdent(opt), "ok")
		default:
			pattern = irLit{"true"}
		}
		armBody := g.collect(func() {
			if arm.somePattern {
				for _, name := range arm.names {
					if name != "_" {
						g.emit(irOne(":=", irIdent(name), irSel(irIdent(opt), "item")))
						g.emit(irOne("=", irIdent("_"), irIdent(name)))
						g.bind(name, elem, false)
					}
				}
			} else if arm.binding != "" && arm.binding != "_" {
				g.emit(irOne(":=", irIdent(arm.binding), irIdent(opt)))
				g.emit(irOne("=", irIdent("_"), irIdent(arm.binding)))
				g.bind(arm.binding, input.typ, false)
			}
			if arm.guard != nil {
				guard := g.eval(arm.guard)
				inner := g.collect(func() {
					g.block(arm.body, nil)
					g.emit(irOne("=", irIdent(done), irLit{"true"}))
				})
				g.emit(irIf{cond: guard.code, body: inner})
			} else {
				g.block(arm.body, nil)
				g.emit(irOne("=", irIdent(done), irLit{"true"}))
			}
		})
		cond := irBinary{op: "&&", bare: true, x: irNot(irIdent(done)), y: irParen{pattern}}
		g.emit(irIf{cond: cond, body: armBody})
		restore()
	}
	g.emit(irOne("=", irIdent("_"), irIdent(done)))
}
