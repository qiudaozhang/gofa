package compiler

import (
	"strings"
)

type value struct {
	code string
	typ  Type
}

// A catch block either exits the surrounding function or yields its last
// expression into the success slot. No closure or panic is involved.
func (g *generator) block(body []statement, yield *value) bool {
	defer g.scope()()
	ends := false
	for i, s := range body {
		if ends {
			fail(s.pos, "unreachable statement")
		}
		g.mark(s.pos)
		switch s.kind {
		case "go":
			if s.value.args == nil || s.value.kind != "" {
				fail(s.pos, "go requires a call")
			}
			s.value.async = true
			g.call(s.value, true, false)
		case "receive", "select", "send", "loop":
			g.concurrent(s)
		case "assert":
			if g.f.test == "" {
				fail(s.pos, "assert outside test")
			}
			cond := g.eval(s.value)
			g.imports["errors"] = "__goraErrors"
			g.line("if !(%s){return __goraErrors.New(%q)}", cond.code, s.pos.String()+": assertion failed: "+s.name)
		case "defer":
			if s.value.args == nil || s.value.kind != "" || g.cleanup {
				fail(s.pos, "defer requires a call")
			}
			s.value.deferred = true
			g.call(s.value, true, false)
		case "break", "continue":
			if g.loops == 0 {
				fail(s.pos, "expected loop")
			}
			g.line("%s", s.kind)
		case "for":
			if s.target != nil {
				g.rangeLoop(s)
			} else {
				g.loop(s)
			}
		case "assign":
			g.assign(s)
		case "if":
			cond := g.eval(s.value)
			restore := g.scope()
			if s.name != "" {
				typ, ok := cond.typ.OptionalElem()
				if !ok {
					fail(s.pos, "if let requires optional value")
				}
				t := g.temp()
				g.line("if %s := %s; %s.ok {", t, cond.code, t)
				g.line("%s := %s.item", s.name, t)
				g.bind(s.name, typ, false)
			} else {
				g.line("if %s {", cond.code)
			}
			yes := g.block(s.body, nil)
			restore()
			if s.other != nil {
				g.line("} else {")
				no := g.block(s.other, nil)
				ends = yes && no
			}
			g.line("}")
		case "let":
			if len(s.names) > 1 {
				g.destructure(s)
				continue
			}
			v := g.expected(s.value, s.typ)
			g.mark(s.pos)
			if !s.typ.IsZero() {
				g.line("var %s %s = %s", s.name, s.typ.String(), v.code)
				v.typ = s.typ
			} else {
				g.line("%s := %s", s.name, v.code)
			}
			g.bind(s.name, v.typ, s.mutable)
		case "return", "arrow":
			if g.cleanup {
				fail(s.pos, "return inside deferred cleanup")
			}
			var v value
			if s.kind == "arrow" && s.value.args != nil && s.value.kind == "" && s.value.base == nil && g.vars[s.value.atom].IsZero() && g.resolve(s.value).result.IsZero() {
				g.call(s.value, true, false)
			} else if s.value != nil {
				v = g.expected(s.value, g.f.result)
			}
			if !g.f.explicit && !g.inferred {
				g.f.result = v.typ
				g.inferred = true
			}
			if v.typ.IsZero() != g.f.result.IsZero() {
				fail(s.pos, "inconsistent return in %s", g.f.name)
			}
			g.mark(s.pos)
			if g.f.throws {
				if v.code != "" {
					v.code += ","
				}
				v.code += "nil"
			}
			g.line("return %s", v.code)
			ends = true
		case "throw":
			if g.cleanup || !g.f.throws {
				fail(s.pos, "throw requires throws on %s", g.f.name)
			}
			v := g.eval(s.value)
			g.line("{\n\x00%s\n}", v.code)
			ends = true
		case "discard", "expr":
			if yield != nil && i == len(body)-1 && s.kind == "expr" {
				v := g.eval(s.value)
				g.line("%s = %s", yield.code, v.code)
				return false
			}
			if s.value.args == nil {
				fail(s.pos, "expected function call")
			}
			g.call(s.value, true, s.kind == "discard")
		}
	}
	if yield != nil && !ends {
		fail(g.f.pos, "catch must yield a value or exit the function")
	}
	return ends
}

func (g *generator) eval(e *expr) value {
	if d, ok := g.enumConstructor(e); ok {
		return g.enumValue(e, d)
	}
	if e.kind != "" {
		return g.special(e, Type{})
	}
	if e.args != nil {
		return g.call(e, false, false)
	}
	if e.base != nil {
		return g.field(e)
	}
	if e.right == nil {
		typ := g.vars[e.atom]
		switch {
		case e.atom == "true" || e.atom == "false":
			typ = typeBasic("bool")
		case strings.HasPrefix(e.atom, "\""):
			if strings.Contains(e.atom, "${") {
				return g.interpolate(e)
			}
			typ = typeBasic("string")
		case e.atom[0] >= '0' && e.atom[0] <= '9':
			typ = typeBasic("int")
		case typ.IsZero():
			if f := g.syms.lookupFunction(e.atom); f != nil {
				if !f.explicit {
					g.generate(f)
				}
				var params []Type
				for _, p := range f.params {
					paramType := p.typ
					if p.mutable {
						paramType = typePointer(p.typ)
					}
					params = append(params, paramType)
				}
				return value{g.callback(f), typeFunc(params, f.result)}
			}
			fail(e.pos, "unknown value %s", e.atom)
		}
		if g.ref[e.atom] {
			return value{"(*" + e.atom + ")", typ}
		}
		return value{e.atom, typ}
	}
	if e.left == nil {
		right := g.eval(e.right)
		return value{"(" + e.atom + right.code + ")", right.typ}
	}
	left := g.eval(e.left)
	if e.atom == "??" {
		return g.coalesce(e, left)
	}
	if _, optional := left.typ.OptionalElem(); optional && e.right.atom == "nil" && (e.atom == "==" || e.atom == "!=") {
		code := left.code + ".ok"
		if e.atom == "==" {
			code = "!" + code
		}
		return value{code, typeBasic("bool")}
	}
	// Keep calls, try and catch on the conditional side of && and ||.
	if e.atom == "&&" || e.atom == "||" {
		t := g.temp()
		g.line("%s := %s", t, left.code)
		test := t
		if e.atom == "||" {
			test = "!" + t
		}
		g.line("if %s {", test)
		right := g.eval(e.right)
		g.line("%s = %s\n}", t, right.code)
		return value{t, typeBasic("bool")}
	}
	right := g.eval(e.right)
	typ := left.typ
	if precedence[e.atom] == 3 {
		typ = typeBasic("bool")
	}
	return value{"(" + left.code + " " + e.atom + " " + right.code + ")", typ}
}
func (g *generator) call(e *expr, statement, discard bool) value {
	if d, ok := g.enumConstructor(e); ok {
		return g.enumValue(e, d)
	}
	if e.base == nil && e.atom == "channel" {
		return g.channel(e)
	}
	var sig signature
	var f *function
	foreign := false
	if _, result, ok := g.vars[e.atom].Func(); e.base == nil && ok {
		sig = signature{name: e.atom, result: result}
	} else if e.base == nil || g.isPackage(e) {
		foreign = e.base != nil && !g.local[e.base.atom]
		name := e.atom
		if e.base != nil {
			name = e.base.atom + "." + name
		}
		if e.goInst != nil {
			sig = g.goSignature(e, name, e.goInst.sig)
			sig.name = name + g.renderGoTypeArgs(e.goInst.typeArgs)
		} else {
			copy := *e
			copy.atom = name
			sig = g.resolve(&copy)
		}
		f = g.syms.lookupFunction(name)
	} else {
		receiver := g.eval(e.base)
		ownerType := g.f.constraint(receiver.typ)
		rec, b := g.recordType(ownerType)
		owner := ownerType.String()
		if rec != nil {
			owner = rec.name
		}
		f = g.syms.lookupFunction(owner + "." + e.atom)
		if f == nil {
			if fn := g.method(receiver.typ, e.atom); fn != nil {
				foreign = true
				sig = g.goSignature(e, receiver.code+"."+e.atom, fn)
			} else {
				if e.async {
					fail(e.pos, "go requires a void function")
				}
				if e.deferred {
					fail(e.pos, "cannot defer a collection operation")
				}
				return g.collection(receiver, e, statement)
			}
		} else {
			if f.mutable {
				g.requireMutable(e.base)
			}
			if !f.explicit {
				g.generate(f)
			}
			if len(b) > 0 {
				method := *f
				method.params = append([]param(nil), f.params...)
				for i, p := range method.params {
					method.params[i].typ = b.apply(p.typ)
				}
				method.result = b.apply(f.result)
				f = &method
			}
			sig = signature{name: receiver.code + "." + f.goName(), result: f.result, throws: f.throws}
		}
	}
	if e.async && (sig.throws || !sig.result.IsZero()) {
		fail(e.pos, "go requires a non-throwing function without results")
	}
	if sig.throws && !e.attempt && !discard {
		failCode(e.pos, "E0201", "unhandled error from %s; use try, try ... catch or discard", e.atom)
	}
	if !sig.throws && e.attempt {
		fail(e.pos, "%s does not throw", e.atom)
	}
	if e.attempt && e.handler == "" && (!g.f.throws || g.cleanup || e.deferred) {
		fail(e.pos, "try requires throws on %s or a catch block", g.f.name)
	}
	if !statement && sig.result.IsZero() {
		fail(e.pos, "%s has no value", e.atom)
	}
	var args []string
	if f != nil && f.owner == "" && len(f.generic) > 0 {
		args = g.genericArgs(e, f, &sig)
	} else {
		if len(e.types) > 0 && e.goInst == nil {
			fail(e.pos, "not a generic function")
		}
		for i, a := range e.args {
			var p param
			if f != nil && i < len(f.params) {
				p = f.params[i]
			} else if foreign && len(sig.params) > 0 {
				idx := i
				if sig.variadic && idx >= len(sig.params) {
					idx = len(sig.params) - 1
				}
				if idx < len(sig.params) {
					p.typ = sig.params[idx]
				}
			}
			if !foreign && p.mutable != a.mutable {
				fail(a.pos, "mut argument must match mut parameter")
			}
			if a.mutable {
				g.requireMutable(a)
				args = append(args, "&"+g.eval(a).code)
			} else {
				if foreign && a.atom == "nil" {
					args = append(args, "nil")
				} else {
					args = append(args, g.expected(a, p.typ).code)
				}
			}
		}
	}
	if e.async {
		g.line("go %s(%s)", sig.name, strings.Join(args, ","))
		return value{}
	}
	if e.deferred {
		if !sig.throws {
			g.line("defer %s(%s)", sig.name, strings.Join(args, ","))
			return value{}
		}
		// Evaluate the method value and every argument now, even if locals change later.
		delayed := g.temp()
		g.line("%s := %s", delayed, sig.name)
		for i, arg := range args {
			if arg == "nil" {
				continue
			}
			t := g.temp()
			g.line("%s := %s", t, arg)
			args[i] = t
		}
		sig.name = delayed
		g.line("defer func(){")
		g.cleanup = true
		defer func() { g.cleanup = false; g.line("}()") }()
	}
	call := sig.name + "(" + strings.Join(args, ",") + ")"
	g.mark(e.pos)
	if !e.attempt {
		if statement {
			g.line("%s", call)
			return value{}
		}
		t := g.temp()
		g.line("%s := %s", t, call)
		if e.base != nil && g.isPackage(e) && g.local[e.base.atom] {
			if _, ok := sig.result.OptionalElem(); ok {
				return g.localOptional(t, sig.result)
			}
		}
		if foreign {
			return g.foreignResult(t, sig.result)
		}
		return value{t, sig.result}
	}
	errName := g.temp()
	lhs := errName
	var result *value
	if !sig.result.IsZero() {
		result = &value{g.temp(), sig.result}
		lhs = result.code + "," + lhs
	}
	g.line("%s := %s", lhs, call)
	g.line("if %s != nil {", errName)
	if e.handler != "" {
		restore := g.scope()
		g.bind(e.handler, typeBasic("error"), false)
		g.line("%s := %s\n_ = %s", e.handler, errName, e.handler)
		g.block(e.recovery, result)
		restore()
	} else {
		g.line("\x00%s", errName)
	}
	g.line("}")
	if result == nil {
		return value{}
	}
	if statement {
		g.line("_ = %s", result.code)
	}
	if !statement && g.isPackage(e) && g.local[e.base.atom] {
		if _, ok := result.typ.OptionalElem(); ok {
			return g.localOptional(result.code, result.typ)
		}
	}
	if foreign && !statement {
		return g.foreignResult(result.code, result.typ)
	}
	return *result
}

func (g *generator) localOptional(tmp string, typ Type) value {
	v := g.temp()
	g.line("var %s %s", v, typ.String())
	g.line("%s.item,%s.ok = %s.GoraUnwrap()", v, v, tmp)
	return value{v, typ}
}
