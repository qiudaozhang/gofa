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

func (g *lowerer) matchValue(e *expr) value {
	input := g.eval(e.base)
	d := e.enumType
	if len(e.arms) == 0 {
		fail(e.pos, "empty match")
	}
	subject, done := g.temp(), g.temp()
	g.emit(irOne(":=", irIdent(subject), input.code))
	g.emit(irOne("=", irIdent("_"), irIdent(subject)))
	g.emit(irOne(":=", irIdent(done), irLit{"false"}))
	var yield *value
	if !e.typ.IsZero() && !isVoidType(e.typ) {
		result := g.temp()
		g.emit(irVar{name: result, typ: e.typ.String()})
		yield = &value{irIdent(result), e.typ}
	}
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
	// Independent ifs preserve break/continue targets in the enclosing loop.
	for _, arm := range e.arms {
		restore := g.scope()
		g.mark(arm.pos)
		var pattern irExpr
		var bind func()
		if arm.pattern != nil {
			subjectValue := value{irIdent(subject), input.typ}
			pattern = g.patternCondition(arm.pattern, subjectValue)
			bind = func() { g.patternBind(arm.pattern, subjectValue) }
		} else {
			pattern = matchPattern(arm, irIdent(subject), tag)
			bind = func() { g.bindPattern(arm, value{irIdent(subject), input.typ}, importedEnum) }
		}
		armBody := g.collect(func() {
			bind()
			finish := func() {
				g.emit(irOne("=", irIdent(done), irLit{"true"}))
				dst := yield
				if arm.flow&flowNormal == 0 {
					dst = nil
				}
				g.block(arm.body, dst)
			}
			if arm.guard != nil {
				guard := g.eval(arm.guard)
				g.emit(irIf{cond: guard.code, body: g.collect(finish)})
			} else {
				finish()
			}
		})
		cond := irNot(irIdent(done))
		if pattern != nil {
			cond = irBinary{op: "&&", bare: true, x: cond, y: irParen{pattern}}
		}
		g.emit(irIf{cond: cond, body: armBody})
		restore()
	}
	if yield != nil {
		return *yield
	}
	if e.branchFlow&flowNormal == 0 {
		// Go cannot infer exhaustiveness across independent guarded ifs.
		g.emit(irExprStmt{irCallNamed("panic", irLit{`"unreachable match fallthrough"`})})
	}
	return value{typ: typeVoid()}
}

// A nil test denotes an unconditional pattern. Guards run after binding.
func matchPattern(arm matchArm, subject, tag irExpr) irExpr {
	switch {
	case arm.nilPattern:
		return irNot(irSel(subject, "ok"))
	case arm.somePattern:
		return irSel(subject, "ok")
	case arm.owner != "":
		v := arm.resolvedVariant
		if v.tag == 0 {
			fail(arm.pos, "missing match resolution")
		}
		return irBinary{op: "==", x: tag, y: irLit{strconv.Itoa(v.tag)}, bare: true}
	}
	var test irExpr
	for _, lit := range arm.literals {
		eq := irBinary{op: "==", x: subject, y: irLit{lit}, bare: true}
		if test == nil {
			test = eq
		} else {
			test = irBinary{op: "||", x: test, y: eq, bare: true}
		}
	}
	return test
}

func andPatternCond(a, b irExpr) irExpr {
	if a == nil {
		return b
	}
	if b == nil {
		return a
	}
	return irBinary{op: "&&", x: a, y: b}
}

func orPatternCond(a, b irExpr) irExpr {
	if a == nil {
		return b
	}
	return irBinary{op: "||", x: a, y: b}
}

func (g *lowerer) enumPatternField(subject value, v variant, index int, imported bool) value {
	typ := v.fields[index].typ
	if imported {
		getter := irCallExpr(irSel(subject.code, enumGetterName(v, index)))
		return g.convertFromForeign(value{getter, typ}, typ)
	}
	return value{irSel(subject.code, v.slot(index)), typ}
}

func (g *lowerer) recordPatternField(subject value, p *pattern, pf patternField) value {
	code := irSel(subject.code, pf.field.goName())
	v := value{code, pf.typ}
	if p.resolvedRecord != nil && strings.Contains(p.resolvedRecord.name, ".") && pf.field.typ.HasOptional() {
		return g.convertFromForeign(v, pf.field.typ)
	}
	return v
}

func (g *lowerer) patternCondition(p *pattern, subject value) irExpr {
	if p == nil {
		return nil
	}
	switch p.kind {
	case patternWildcard, patternBinding, patternRecord:
		var cond irExpr
		if p.kind == patternRecord {
			for _, pf := range p.fields {
				if pf.field == nil {
					continue
				}
				cond = andPatternCond(cond, g.patternCondition(pf.pattern, g.recordPatternField(subject, p, pf)))
			}
		}
		return cond
	case patternLiteral:
		var cond irExpr
		for _, lit := range p.literals {
			cond = orPatternCond(cond, irBinary{op: "==", x: subject.code, y: irLit{lit}})
		}
		return cond
	case patternNil:
		return irNot(irSel(subject.code, "ok"))
	case patternSome:
		elem, _ := subject.typ.OptionalElem()
		inner := g.patternCondition(p.elem, value{irSel(subject.code, "item"), elem})
		return andPatternCond(irSel(subject.code, "ok"), inner)
	case patternEnum:
		v := p.resolvedVariant
		if v.tag == 0 {
			fail(p.pos, "missing match resolution")
		}
		d := g.compiler.syms.lookupEnum(subject.typ.String())
		imported := d != nil && enumPackage(d) != ""
		var tag irExpr = irSel(subject.code, "tag")
		if imported {
			tag = irCallExpr(irSel(subject.code, "GofaTag"))
		}
		var cond irExpr = irBinary{op: "==", x: tag, y: irLit{strconv.Itoa(v.tag)}}
		for i, arg := range p.args {
			cond = andPatternCond(cond, g.patternCondition(arg, g.enumPatternField(subject, v, i, imported)))
		}
		return cond
	}
	return nil
}

func (g *lowerer) patternBind(p *pattern, subject value) {
	if p == nil {
		return
	}
	switch p.kind {
	case patternBinding:
		if p.name == "" || p.name == "_" {
			return
		}
		g.emit(irOne(":=", irIdent(p.name), subject.code))
		g.emit(irOne("=", irIdent("_"), irIdent(p.name)))
		g.bind(p.name, subject.typ, false)
	case patternSome:
		elem, _ := subject.typ.OptionalElem()
		g.patternBind(p.elem, value{irSel(subject.code, "item"), elem})
	case patternEnum:
		v := p.resolvedVariant
		d := g.compiler.syms.lookupEnum(subject.typ.String())
		imported := d != nil && enumPackage(d) != ""
		for i, arg := range p.args {
			g.patternBind(arg, g.enumPatternField(subject, v, i, imported))
		}
	case patternRecord:
		for _, pf := range p.fields {
			if pf.field == nil {
				continue
			}
			g.patternBind(pf.pattern, g.recordPatternField(subject, p, pf))
		}
	}
}

func (g *lowerer) bindPattern(arm matchArm, subject value, imported bool) {
	bind := func(name string, v value) {
		if name == "" || name == "_" {
			return
		}
		g.emit(irOne(":=", irIdent(name), v.code))
		g.emit(irOne("=", irIdent("_"), irIdent(name)))
		g.bind(name, v.typ, false)
	}
	switch {
	case arm.somePattern:
		elem, _ := subject.typ.OptionalElem()
		bind(arm.names[0], value{irSel(subject.code, "item"), elem})
	case arm.owner != "":
		v := arm.resolvedVariant
		for i, name := range arm.names {
			if name == "_" {
				continue
			}
			typ := v.fields[i].typ
			field := value{irSel(subject.code, v.slot(i)), typ}
			if imported {
				getter := irCallExpr(irSel(subject.code, enumGetterName(v, i)))
				field = g.convertFromForeign(value{getter, typ}, typ)
			}
			bind(name, field)
		}
	default:
		bind(arm.binding, subject)
	}
}
