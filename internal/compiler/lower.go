package compiler

import (
	"strconv"
	"strings"
)

type value struct {
	code irExpr
	typ  Type
}

func irIdent(name string) irExpr         { return irName{name} }
func irLitExpr(text string) irExpr       { return irLit{text} }
func irSel(x irExpr, name string) irExpr { return irSelector{x: x, name: name} }
func irCallExpr(callee irExpr, args ...irExpr) irExpr {
	return irCall{callee: callee, args: args}
}
func irCallNamed(name string, args ...irExpr) irExpr {
	return irCallName{name: name, args: args}
}
func irNot(x irExpr) irExpr { return irUnary{op: "!", x: x} }
func irAssign(op string, lhs, rhs []irExpr) *irSimple {
	return &irSimple{lhs: lhs, op: op, rhs: rhs}
}
func irOne(op string, lhs, rhs irExpr) *irSimple {
	return irAssign(op, []irExpr{lhs}, []irExpr{rhs})
}

// A catch block either exits the surrounding function or yields its last
// expression into the success slot. No closure or panic is involved.
func (g *lowerer) block(body []statement, yield *value) bool {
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
			g.imports["errors"] = "__gofaErrors"
			msg := strconv.Quote(s.pos.String() + ": assertion failed: " + s.name)
			ret := irReturn{values: []irExpr{irCallNamed("__gofaErrors.New", irLit{msg})}}
			g.emit(irIf{cond: irUnary{op: "!", x: irParen{cond.code}}, body: []irStmt{ret}})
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
			g.emit(irBranch{kind: s.kind})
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
				g.bind(s.name, typ, false)
				yesEnds := false
				yes := g.collect(func() {
					g.emit(irOne(":=", irIdent(s.name), irSel(irIdent(t), "item")))
					yesEnds = g.block(s.body, nil)
				})
				restore()
				var no []irStmt
				hasElse := s.other != nil
				noEnds := false
				if hasElse {
					no = g.collect(func() { noEnds = g.block(s.other, nil) })
					ends = yesEnds && noEnds
				}
				g.emit(irIf{
					init: irOne(":=", irIdent(t), cond.code), cond: irSel(irIdent(t), "ok"),
					body: yes, other: no, hasElse: hasElse,
				})
				continue
			}
			yesEnds := false
			yes := g.collect(func() { yesEnds = g.block(s.body, nil) })
			restore()
			var no []irStmt
			hasElse := s.other != nil
			noEnds := false
			if hasElse {
				no = g.collect(func() { noEnds = g.block(s.other, nil) })
				ends = yesEnds && noEnds
			}
			g.emit(irIf{cond: cond.code, body: yes, other: no, hasElse: hasElse})
		case "let":
			if len(s.names) > 1 {
				g.destructure(s)
				continue
			}
			v := g.expected(s.value, s.typ)
			g.mark(s.pos)
			if !s.typ.IsZero() {
				g.emit(irVar{name: s.name, typ: s.typ.String(), init: v.code})
				v.typ = s.typ
			} else {
				g.emit(irOne(":=", irIdent(s.name), v.code))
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
			var values []irExpr
			if v.code != nil {
				values = append(values, v.code)
			}
			if g.f.throws {
				values = append(values, irLit{"nil"})
			}
			g.emit(irReturn{values: values})
			ends = true
		case "throw":
			if g.cleanup || !g.f.throws {
				fail(s.pos, "throw requires throws on %s", g.f.name)
			}
			v := g.eval(s.value)
			g.emit(irBlock{body: []irStmt{irPropagate{err: v.code}}})
			ends = true
		case "discard", "expr":
			if yield != nil && i == len(body)-1 && s.kind == "expr" {
				v := g.eval(s.value)
				g.emit(irOne("=", yield.code, v.code))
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

func (g *lowerer) eval(e *expr) value {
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
			return value{irLit{e.atom}, typeBasic("bool")}
		case strings.HasPrefix(e.atom, "\""):
			if strings.Contains(e.atom, "${") {
				return g.interpolate(e)
			}
			return value{irLit{e.atom}, typeBasic("string")}
		case e.atom[0] >= '0' && e.atom[0] <= '9':
			return value{irLit{e.atom}, typeBasic("int")}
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
				return value{irIdent(g.callback(f)), typeFunc(params, f.result)}
			}
			fail(e.pos, "unknown value %s", e.atom)
		}
		if g.ref[e.atom] {
			return value{irUnary{op: "*", x: irIdent(e.atom), paren: true}, typ}
		}
		return value{irIdent(e.atom), typ}
	}
	if e.left == nil {
		right := g.eval(e.right)
		return value{irUnary{op: e.atom, x: right.code, paren: true}, right.typ}
	}
	left := g.eval(e.left)
	if e.atom == "??" {
		return g.coalesce(e, left)
	}
	if _, optional := left.typ.OptionalElem(); optional && e.right.atom == "nil" && (e.atom == "==" || e.atom == "!=") {
		code := irExpr(irSel(left.code, "ok"))
		if e.atom == "==" {
			code = irNot(code)
		}
		return value{code, typeBasic("bool")}
	}
	// Keep calls, try and catch on the conditional side of && and ||.
	if e.atom == "&&" || e.atom == "||" {
		t := g.temp()
		g.emit(irOne(":=", irIdent(t), left.code))
		test := irExpr(irIdent(t))
		if e.atom == "||" {
			test = irNot(test)
		}
		var right value
		body := g.collect(func() {
			right = g.eval(e.right)
			g.emit(irOne("=", irIdent(t), right.code))
		})
		g.emit(irIf{cond: test, body: body})
		return value{irIdent(t), typeBasic("bool")}
	}
	o := operands{g: g}
	o.add(left.code)
	o.add(g.eval(e.right).code)
	typ := left.typ
	if precedence[e.atom] == 3 {
		typ = typeBasic("bool")
	}
	return value{irBinary{op: e.atom, x: o.values[0], y: o.values[1]}, typ}
}

func (g *lowerer) call(e *expr, statement, discard bool) value {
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
		sig = signature{callee: irIdent(e.atom), name: e.atom, result: result}
	} else if e.base == nil || g.isPackage(e) {
		foreign = e.base != nil && !g.local[e.base.atom]
		name := e.atom
		if e.base != nil {
			name = e.base.atom + "." + name
		}
		if e.goInst != nil {
			sig = g.goSignature(e, name, e.goInst.sig)
			sig.name = name + g.renderGoTypeArgs(e.goInst.typeArgs)
			sig.callee = irName{sig.name}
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
				sig = g.goSignature(e, renderIRExpr(receiver.code)+"."+e.atom, fn)
				sig.callee = irSel(receiver.code, e.atom)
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
			callName := renderIRExpr(receiver.code) + "." + f.goName()
			sig = signature{callee: irSel(receiver.code, f.goName()), name: callName, result: f.result, throws: f.throws}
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
	var args []irExpr
	if f != nil && f.owner == "" && len(f.generic) > 0 {
		args = g.genericArgs(e, f, &sig)
	} else {
		if len(e.types) > 0 && e.goInst == nil {
			fail(e.pos, "not a generic function")
		}
		o := operands{g: g}
		capture := e.base != nil && !g.isPackage(e) || e.base == nil && !g.vars[e.atom].IsZero()
		if capture {
			o.add(sig.callee)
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
				o.add(irUnary{op: "&", x: g.eval(a).code})
			} else {
				if foreign && a.atom == "nil" && !p.typ.IsOptional() {
					o.add(irLit{"nil"})
				} else {
					o.add(g.expected(a, p.typ).code)
				}
			}
		}
		args = o.values
		if capture {
			sig.callee, args = args[0], args[1:]
		}
	}
	if sig.callee == nil {
		sig.callee = qualifiedIRName(sig.name)
	}
	if e.async {
		g.emit(irGo{call: irCallExpr(sig.callee, args...)})
		return value{}
	}
	if e.deferred {
		if !sig.throws {
			g.emit(irDefer{call: irCallExpr(sig.callee, args...)})
			return value{}
		}
		// Evaluate the method value and every argument now, even if locals change later.
		delayed := g.temp()
		g.emit(irOne(":=", irIdent(delayed), sig.callee))
		for i, arg := range args {
			if lit, ok := arg.(irLit); ok && lit.text == "nil" {
				continue
			}
			t := g.temp()
			g.emit(irOne(":=", irIdent(t), arg))
			args[i] = irIdent(t)
		}
		sig.callee = irIdent(delayed)
		sig.name = delayed
		outer := g.body
		var deferredBody []irStmt
		g.body = &deferredBody
		g.cleanup = true
		defer func() {
			g.cleanup = false
			g.body = outer
			g.emit(irDeferFunc{body: deferredBody})
		}()
	}
	call := irCallExpr(sig.callee, args...)
	g.mark(e.pos)
	if !e.attempt {
		if statement {
			g.emit(irExprStmt{call})
			return value{}
		}
		t := g.temp()
		g.emit(irOne(":=", irIdent(t), call))
		if e.base != nil && g.isPackage(e) && g.local[e.base.atom] {
			if _, ok := sig.result.OptionalElem(); ok {
				return g.localOptional(irIdent(t), sig.result)
			}
		}
		if foreign {
			return g.foreignResult(irIdent(t), sig.result)
		}
		return value{irIdent(t), sig.result}
	}
	errName := g.temp()
	lhs := []irExpr{irIdent(errName)}
	var result *value
	if !sig.result.IsZero() {
		r := g.temp()
		result = &value{irIdent(r), sig.result}
		lhs = append([]irExpr{irIdent(r)}, lhs...)
	}
	g.emit(irAssign(":=", lhs, []irExpr{call}))
	var handlerStmts []irStmt
	if e.handler != "" {
		restore := g.scope()
		g.bind(e.handler, typeBasic("error"), false)
		handlerStmts = g.collect(func() {
			g.emit(irOne(":=", irIdent(e.handler), irIdent(errName)))
			g.emit(irOne("=", irIdent("_"), irIdent(e.handler)))
			g.block(e.recovery, result)
		})
		restore()
	} else {
		handlerStmts = []irStmt{irPropagate{err: irIdent(errName)}}
	}
	g.emit(irIf{cond: irBinary{op: "!=", x: irIdent(errName), y: irLit{"nil"}}, body: handlerStmts})
	if result == nil {
		return value{}
	}
	if statement {
		g.emit(irOne("=", irIdent("_"), result.code))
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

func (g *lowerer) localOptional(tmp irExpr, typ Type) value {
	v := g.temp()
	g.emit(irVar{name: v, typ: typ.String()})
	g.emit(irSimple{
		lhs: []irExpr{irSel(irIdent(v), "item"), irSel(irIdent(v), "ok")},
		op:  "=",
		rhs: []irExpr{irCall{callee: irSel(tmp, "GofaUnwrap")}},
	})
	return value{irIdent(v), typ}
}
