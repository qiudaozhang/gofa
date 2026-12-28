package compiler

import "strings"

type bindings map[string]Type

func (b bindings) apply(typ Type) Type { return typ.Substitute(b) }

func (f *function) genericDecl() string {
	if f.owner != "" {
		return ""
	}
	return typeDeclaration(f.generic)
}

func typeDeclaration(params []param) string {
	var decl []string
	for _, t := range params {
		decl = append(decl, t.name+" "+t.typ.String())
	}
	if len(decl) == 0 {
		return ""
	}
	return "[" + strings.Join(decl, ",") + "]"
}

func (f *function) constraint(typ Type) Type {
	if name, args, ok := typ.Instance(); ok && len(args) == 0 {
		for _, p := range f.generic {
			if p.name == name {
				return p.typ
			}
		}
	}
	return typ
}

func (g *lowerer) genericArgs(e *expr, f *function, sig *signature) []irExpr {
	if len(e.args) != len(f.params) {
		fail(e.pos, "expected %d arguments for %s", len(f.params), f.name)
	}
	if len(e.types) != 0 && len(e.types) != len(f.generic) {
		fail(e.pos, "wrong type argument count for %s", f.name)
	}
	bind := bindings{}
	for i, t := range f.generic {
		if i < len(e.types) {
			bind[t.name] = e.types[i]
		} else {
			bind[t.name] = Type{}
		}
	}
	var args []irExpr
	for i, a := range e.args {
		p := f.params[i]
		if p.mutable != a.mutable {
			fail(a.pos, "mut argument must match mut parameter")
		}
		want := bind.apply(p.typ)
		for name, actual := range bind {
			if actual.IsZero() && want.ContainsName(name) {
				want = Type{}
				break
			}
		}
		v := g.expected(a, want)
		bind.infer(p.typ, v.typ)
		if a.mutable {
			g.requireMutable(a)
			v.code = irUnary{op: "&", x: v.code}
		}
		args = append(args, v.code)
	}
	var concrete []string
	for _, t := range f.generic {
		if bind[t.name].IsZero() {
			fail(e.pos, "cannot infer %s; provide explicit type arguments", t.name)
		}
		concrete = append(concrete, bind[t.name].String())
	}
	sig.name += "[" + strings.Join(concrete, ",") + "]"
	if sig.callee != nil {
		sig.callee = irTypeApply{base: sig.callee, args: concrete}
	}
	sig.result = bind.apply(sig.result)
	if elem, ok := sig.result.OptionalElem(); ok {
		if _, nested := elem.OptionalElem(); nested {
			fail(e.pos, "nested optional result")
		}
	}
	return args
}

func (b bindings) infer(pattern, actual Type) {
	if pattern.IsZero() || actual.IsZero() {
		return
	}
	if name, args, ok := pattern.Instance(); ok && len(args) == 0 {
		if _, tracked := b[name]; tracked {
			if b[name].IsZero() {
				b[name] = actual
			}
			return
		}
	}
	if pe, ok := pattern.OptionalElem(); ok {
		if ae, ok := actual.OptionalElem(); ok {
			b.infer(pe, ae)
		}
		return
	}
	if pe, ok := pattern.ListElem(); ok {
		if ae, ok := actual.ListElem(); ok {
			b.infer(pe, ae)
		}
		return
	}
	if pk, pv, ok := pattern.MapKeyVal(); ok {
		if ak, av, ok := actual.MapKeyVal(); ok {
			b.infer(pk, ak)
			b.infer(pv, av)
		}
		return
	}
	if pd, pe, ok := pattern.ChanInfo(); ok {
		if ad, ae, ok := actual.ChanInfo(); ok && pd == ad {
			b.infer(pe, ae)
		}
		return
	}
	if pp, pr, ok := pattern.Func(); ok {
		if ap, ar, ok := actual.Func(); ok && len(pp) == len(ap) {
			for i := range pp {
				b.infer(pp[i], ap[i])
			}
			b.infer(pr, ar)
		}
		return
	}
	if pn, pa, ok := pattern.Instance(); ok {
		if an, aa, ok := actual.Instance(); ok && pn == an && len(pa) > 0 && len(pa) == len(aa) {
			for i := range pa {
				b.infer(pa[i], aa[i])
			}
		}
	}
}

func (r *record) receiver() string {
	var names []Type
	for _, t := range r.generic {
		names = append(names, typeNamed(t.name, nil))
	}
	return typeNamed(r.name, names).String()
}

func (c *compiler) recordType(typ Type) (*record, bindings) {
	name, args, ok := typ.Instance()
	if !ok {
		return nil, nil
	}
	rec := c.syms.lookupRecord(name)
	if rec == nil || len(args) != len(rec.generic) {
		return nil, nil
	}
	b := bindings{}
	for i, t := range rec.generic {
		b[t.name] = args[i]
	}
	return rec, b
}

func (p *parser) typeParams() []param {
	if !p.take("<") {
		return nil
	}
	var out []param
	seen := map[string]bool{}
	for {
		t := param{name: p.ident(), typ: typeBasic("any"), pos: p.pos}
		if seen[t.name] {
			fail(p.pos, "duplicate type parameter %s", t.name)
		}
		seen[t.name] = true
		if p.take(":") {
			t.typ = p.typeName()
		}
		out = append(out, t)
		if !p.take(",") {
			break
		}
	}
	p.need(">")
	return out
}
