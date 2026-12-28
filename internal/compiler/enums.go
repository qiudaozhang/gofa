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
func (g *lowerer) enumValue(e *expr, d *enumeration) value {
	v := d.find(e.atom)
	if v.tag == 0 {
		fail(e.pos, "unknown variant %s.%s", d.name, e.atom)
	}
	if len(e.args) != len(v.fields) {
		fail(e.pos, "%s.%s requires %d values", d.name, e.atom, len(v.fields))
	}
	if e.attempt {
		fail(e.pos, "enum construction does not throw")
	}
	if pkg := enumPackage(d); pkg != "" {
		var args []irExpr
		for i, a := range e.args {
			args = append(args, g.expected(a, v.fields[i].typ).code)
		}
		return value{irCallNamed(pkg+"."+enumConstructorName(d, v), args...), typeNamed(d.name, nil)}
	}
	fields := []irField{{key: "tag", value: irLit{strconv.Itoa(v.tag)}}}
	for i, a := range e.args {
		fields = append(fields, irField{key: v.slot(i), value: g.expected(a, v.fields[i].typ).code})
	}
	return value{irComposite{typ: d.name, fields: fields}, typeNamed(d.name, nil)}
}
func (g *lowerer) matchValue(e *expr, expected Type) value {
	input := g.eval(e.base)
	d := g.syms.lookupEnum(input.typ.String())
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
	seen := map[string]bool{}
	exhaustive := false
	typ := expected
	for _, arm := range e.arms {
		if exhaustive {
			fail(arm.pos, "unreachable match arm")
		}
		restore := sub.scope()
		sub.mark(arm.pos)
		var armCond irExpr
		blockForm := false
		switch {
		case arm.owner != "":
			if d == nil || arm.owner != input.typ.String() {
				fail(arm.pos, "expected pattern for %s", input.typ.String())
			}
			v := d.find(arm.variant)
			if v.tag == 0 || len(v.fields) != len(arm.names) {
				fail(arm.pos, "invalid pattern %s.%s", d.name, arm.variant)
			}
			if seen[arm.variant] {
				fail(arm.pos, "unreachable variant %s", arm.variant)
			}
			if arm.guard == nil {
				seen[arm.variant] = true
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
			exhaustive = arm.guard == nil
		}
		armBody := sub.collect(func() {
			switch {
			case arm.owner != "":
				v := d.find(arm.variant)
				for i, name := range arm.names {
					if name == "_" {
						continue
					}
					var field irExpr
					if importedEnum {
						field = irCallExpr(irSel(irIdent(subject), enumGetterName(v, i)))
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
	if !exhaustive {
		if d == nil {
			fail(e.pos, "non-exhaustive match: missing _")
		}
		var missing []string
		for _, v := range d.variants {
			if !seen[v.name] {
				missing = append(missing, d.name+"."+v.name)
			}
		}
		if len(missing) > 0 {
			fail(e.pos, "non-exhaustive match: missing %s", strings.Join(missing, ", "))
		}
	}
	g.seq = sub.seq
	g.emit(irVar{name: result, typ: typ.String()})
	g.emit(irSwitch{clauses: []irClause{{defaultCase: true, body: *sub.body}}})
	return value{irIdent(result), typ}
}
