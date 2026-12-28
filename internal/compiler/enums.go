package compiler

import (
	"fmt"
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
func (c *compiler) declareEnums(src *strings.Builder, p program) {
	c.enums = map[string]*enumeration{}
	for _, d := range p.enums {
		if c.enums[d.name] != nil {
			fail(d.pos, "duplicate enum %s", d.name)
		}
		c.enums[d.name] = d
		fmt.Fprintf(src, "type %s struct {\n tag int\n", d.name)
		for _, v := range d.variants {
			for i, f := range v.fields {
				fmt.Fprintln(src, v.slot(i), f.typ.String())
			}
		}
		fmt.Fprintln(src, "}")
		if d.public {
			for _, v := range d.variants {
				var params, init []string
				for i, p := range v.fields {
					slot := v.slot(i)
					params = append(params, slot+" "+p.typ.String())
					init = append(init, slot+":"+slot)
				}
				fmt.Fprintf(src, "func New%s%s(%s) %s { return %s{tag:%d,%s} }\n", d.name, v.name, strings.Join(params, ","), d.name, d.name, v.tag, strings.Join(init, ","))
				fmt.Fprintf(src, "func (v %s) Is%s() bool { return v.tag==%d }\n", d.name, v.name, v.tag)
			}
		}
	}
}
func (g *generator) enumValue(e *expr, d *enumeration) value {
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
	parts := []string{fmt.Sprintf("tag:%d", v.tag)}
	for i, a := range e.args {
		parts = append(parts, v.slot(i)+":"+g.expected(a, v.fields[i].typ).code)
	}
	return value{d.name + "{" + strings.Join(parts, ",") + "}", typeNamed(d.name, nil)}
}
func (g *generator) matchValue(e *expr, expected Type) value {
	input := g.eval(e.base)
	d := g.enums[input.typ.String()]
	if len(e.arms) == 0 {
		fail(e.pos, "empty match")
	}
	subject, result := g.temp(), g.temp()
	g.line("%s := %s\n_ = %s", subject, input.code, subject)
	if d != nil {
		g.line("if %s.tag<1 || %s.tag>%d { panic(%q) }", subject, subject, len(d.variants), "invalid "+d.name+" tag")
	}
	// Use an ordinary switch so break leaves the match while try can still
	// return from the enclosing Gora function.
	sub := &generator{compiler: g.compiler, f: g.f, vars: g.vars, mutable: g.mutable, ref: g.ref, iterating: g.iterating, seq: g.seq, cleanup: g.cleanup}
	seen := map[string]bool{}
	exhaustive := false
	typ := expected
	for _, arm := range e.arms {
		if exhaustive {
			fail(arm.pos, "unreachable match arm")
		}
		restore := sub.scope()
		sub.mark(arm.pos)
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
			sub.line("if %s.tag==%d {", subject, v.tag)
			for i, name := range arm.names {
				if name == "_" {
					continue
				}
				sub.line("%s := %s.%s\n_ = %s", name, subject, v.slot(i), name)
				sub.bind(name, v.fields[i].typ, false)
			}
		case len(arm.literals) > 0:
			var tests []string
			for _, lit := range arm.literals {
				tests = append(tests, subject+"=="+lit)
			}
			sub.line("if %s {", strings.Join(tests, "||"))
		default:
			sub.line("{")
			if arm.binding != "_" {
				sub.bind(arm.binding, input.typ, false)
				sub.line("%s := %s\n_ = %s", arm.binding, subject, arm.binding)
			}
			exhaustive = arm.guard == nil
		}
		if arm.guard != nil {
			cond := sub.eval(arm.guard)
			sub.line("if %s {", cond.code)
		}
		v := sub.expected(arm.result, typ)
		if typ.IsZero() {
			typ = v.typ
		}
		sub.line("%s = %s\nbreak", result, v.code)
		if arm.guard != nil {
			sub.line("}")
		}
		sub.line("}")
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
	g.line("var %s %s\nswitch { default:\n%s}", result, typ.String(), sub.b.String())
	return value{result, typ}
}
