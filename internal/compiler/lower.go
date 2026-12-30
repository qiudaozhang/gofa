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

// Value blocks assign their final expression to yield. Control transfers
// stay in the enclosing function and loop.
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
			msg := irLit{strconv.Quote(s.pos.String() + ": assertion failed: " + s.name)}
			var failure irExpr
			// Capture both operands before comparing. Only format on failure.
			if cmp, ok := cond.code.(irBinary); ok && precedence[cmp.op] == 3 && !isNilExpr(s.value.left) && !isNilExpr(s.value.right) {
				cmp.x = g.snapshot(cmp.x)
				cmp.y = g.snapshot(cmp.y)
				cond.code = cmp
				g.imports["fmt"] = "__gofaFmt"
				format := "%s\n  left:  %#v\n  right: %#v"
				if cmp.op == "==" {
					format = "%s\n  got:  %#v\n  want: %#v"
				}
				failure = irCallNamed("__gofaFmt.Errorf", irLit{strconv.Quote(format)}, msg, cmp.x, cmp.y)
			} else {
				g.imports["errors"] = "__gofaErrors"
				failure = irCallNamed("__gofaErrors.New", msg)
			}
			ret := irReturn{values: []irExpr{failure}}
			g.emit(irIf{cond: irUnary{op: "!", x: irParen{cond.code}}, body: []irStmt{ret}})
		case "defer":
			if s.value.args == nil || s.value.kind != "" || g.cleanup {
				fail(s.pos, "defer requires a call")
			}
			s.value.deferred = true
			g.call(s.value, true, s.op == "discard")
		case "break", "continue":
			if g.loops == 0 {
				fail(s.pos, "expected loop")
			}
			g.emit(irBranch{kind: s.kind})
			ends = true
		case "for":
			if s.target != nil {
				g.rangeLoop(s)
			} else if len(s.names) == 0 {
				g.conditionLoop(s)
			} else {
				g.loop(s)
			}
		case "assign":
			g.assign(s)
		case "if":
			if len(s.guards) > 0 {
				ends = g.guardChain(s)
				continue
			}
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
			if s.fields != nil {
				g.destructureRecord(s)
				continue
			}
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
			if s.value != nil && s.value.typ.kind == kindTuple {
				if !g.f.explicit && !g.inferred {
					g.f.result = s.value.typ
					g.inferred = true
				}
				values := g.tupleValues(s.value)
				if g.f.throws {
					values = append(values, irLit{"nil"})
				}
				g.mark(s.pos)
				g.emit(irReturn{values: values})
				ends = true
				continue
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
		case "drop":
			v := g.eval(s.value)
			if v.code != nil {
				g.emit(irOne("=", irIdent("_"), v.code))
			}
		case "discard", "expr", "expectThrow":
			if yield != nil && i == len(body)-1 && s.kind == "expr" {
				v := g.expected(s.value, yield.typ)
				g.emit(irOne("=", yield.code, v.code))
				return false
			}
			if s.value.kind == "match" || s.value.kind == "if" {
				g.eval(s.value)
				ends = s.value.branchFlow&flowNormal == 0
				continue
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
	v := g.evalValue(e)
	if e.widenInt {
		return value{irCallNamed("int64", v.code), typeBasic("int64")}
	}
	if e.narrowed {
		return value{irSel(v.code, "item"), e.typ}
	}
	switch e.goResult {
	case goLiftNil:
		return g.liftGoNil(v.code, e.typ)
	case goConvertBasic:
		return value{irCallNamed(e.typ.String(), v.code), e.typ}
	default:
		return v
	}
}

func (g *lowerer) evalValue(e *expr) value {
	if e.opTarget != nil {
		return g.operator(e)
	}
	if e.kind != "" {
		return g.special(e, Type{})
	}
	if e.enumType != nil {
		return g.enumValue(e)
	}
	if e.args != nil {
		return g.call(e, false, false)
	}
	if e.base != nil {
		return g.field(e)
	}
	if e.right == nil {
		if e.constDecl != nil {
			name := e.constDecl.goName()
			return value{irIdent(name), e.constDecl.typ}
		}
		typ := g.vars[e.atom]
		switch {
		case e.atom == "nil":
			return value{irLit{"nil"}, Type{}}
		case e.atom == "true" || e.atom == "false":
			return value{irLit{e.atom}, typeBasic("bool")}
		case strings.HasPrefix(e.atom, "\""):
			if strings.Contains(e.atom, "${") {
				return g.interpolate(e)
			}
			return value{irLit{e.atom}, typeBasic("string")}
		case strings.HasPrefix(e.atom, "`"):
			return value{irLit{e.atom}, typeBasic("string")}
		case isRuneLiteralAtom(e.atom):
			typ := e.typ
			if typ.IsZero() {
				typ = typeBasic("rune")
			}
			return value{irLit{e.atom}, typ}
		case isIntAtom(e.atom):
			typ := e.typ
			if typ.IsZero() {
				if isFloatLiteralAtom(e.atom) {
					typ = typeBasic("float64")
				} else {
					typ = typeBasic("int")
				}
			}
			return value{irLit{e.atom}, typ}
		case typ.IsZero():
			f := e.target
			if f == nil {
				fail(e.pos, "unknown value %s", e.atom)
			}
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
			return value{irIdent(f.goName()), typeFunc(params, f.result)}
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
	if isNilExpr(e.left) && (e.atom == "==" || e.atom == "!=") && e.right.typ.IsOptional() {
		right := g.eval(e.right)
		ok := irSel(right.code, "ok")
		if e.atom == "==" {
			ok = irNot(ok)
		}
		return value{ok, typeBasic("bool")}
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
	// Keep calls and error handling on the conditional side of && and ||.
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

func (g *lowerer) callArgValue(e *expr, i int) value {
	plan := callArg{}
	if e.call != nil && i < len(e.call.args) {
		plan = e.call.args[i]
	}
	a := e.args[i]
	switch plan.mode {
	case argPointer:
		g.requireMutable(a)
		v := g.expected(a, plan.typ)
		v.code = irUnary{op: "&", x: v.code}
		return v
	case argOptional:
		return g.optionalArgument(g.eval(a), plan.typ)
	case argConvert:
		return value{irCallNamed(plan.typ.String(), g.eval(a).code), plan.typ}
	case argNil:
		return value{irLit{"nil"}, Type{}}
	default:
		return g.expected(a, plan.typ)
	}
}

func (g *lowerer) appendCallArgs(o *operands, e *expr, targetPkg string) {
	for pos := range e.args {
		i := pos
		if e.sourceOrder != nil {
			i = e.sourceOrder[pos]
		}
		v := g.callArgValue(e, i)
		if targetPkg != "" && e.call != nil && i < len(e.call.args) {
			plan := e.call.args[i]
			if plan.mode == argValue && plan.typ.HasOptional() {
				v = g.convertToForeign(v, e.target.params[i].typ, targetPkg)
			}
		}
		o.add(v.code)
		if e.sourceOrder != nil {
			// Preserve the evaluation order of indexing and pointer arguments
			// even when the eventual parameter order differs.
			o.values[len(o.values)-1] = g.snapshot(v.code)
		}
	}
}

func (g *lowerer) operator(e *expr) value {
	f := e.opTarget
	c := e.call
	if f == nil || c == nil {
		fail(e.pos, "missing operator resolution")
	}
	if !f.explicit {
		g.generate(f)
	}
	var receiver value
	var args []irExpr
	if e.opUnary {
		receiver = g.eval(e.right)
	} else if e.opSwapped {
		arg := g.expected(e.left, f.params[0].typ)
		receiver = g.eval(e.right)
		args = []irExpr{arg.code}
	} else {
		receiver = g.eval(e.left)
		arg := g.expected(e.right, f.params[0].typ)
		args = []irExpr{arg.code}
	}
	callee := irSel(receiver.code, f.goName())
	call := irCall{callee: callee, args: args}
	sig := signature{callee: callee, name: f.name, result: c.result, throws: c.throws}
	return g.finishLoweredCall(e, c, sig, call, "", false, false, f)
}

func (g *lowerer) call(e *expr, statement, discard bool) value {
	if e.safe {
		return g.optionalMethod(e, statement, discard)
	}
	if e.enumType != nil {
		return g.enumValue(e)
	}
	if e.base == nil && e.atom == "channel" {
		return g.channel(e)
	}
	c := e.call
	if c == nil {
		fail(e.pos, "missing call resolution")
	}
	if c.kind == callCollection {
		receiver := g.eval(e.base)
		if c.throws {
			code, typ := g.throwingCollection(receiver, e)
			sig := signature{result: typ, throws: true}
			return g.finishLoweredCall(e, c, sig, code, "", statement, discard, nil)
		}
		return g.collection(receiver, e, statement)
	}
	var sig signature
	var f *function
	targetPkg := ""
	switch c.kind {
	case callFunctionValue:
		sig.callee = g.functionCallee(e)
	case callGoFunc, callGoMethod, callGoValue, callGoConversion:
		sig.callee = g.goCallee(e)
	case callGofaFree:
		f = e.target
		name := e.atom
		if e.base != nil {
			name = e.base.atom + "." + name
			if g.isPackage(e) && g.local[e.base.atom] {
				targetPkg = e.base.atom
			}
		}
		copy := *e
		copy.atom = name
		sig = g.resolve(&copy)
		if f != nil && f.owner == "" && len(f.generic) > 0 {
			var concrete []string
			for _, tp := range f.generic {
				concrete = append(concrete, e.instance[tp.name].String())
			}
			if sig.callee != nil {
				sig.callee = irTypeApply{base: sig.callee, args: concrete}
			}
			sig.name += "[" + strings.Join(concrete, ",") + "]"
		}
	case callGofaMethod:
		receiver := g.eval(e.base)
		targetPkg = g.foreignPackageAlias(receiver.typ)
		f = e.target
		if !f.explicit {
			g.generate(f)
		}
		callName := renderIRExpr(receiver.code) + "." + f.goName()
		sig = signature{callee: irSel(receiver.code, f.goName()), name: callName}
	case callBuiltin:
		sig = g.resolve(e)
	default:
		fail(e.pos, "missing call resolution")
	}
	sig.result = c.result
	sig.throws = c.throws
	if sig.callee == nil {
		sig.callee = qualifiedIRName(sig.name)
	}
	call := g.prepareCall(e, sig.callee, targetPkg)
	return g.finishLoweredCall(e, c, sig, call, targetPkg, statement, discard, f)
}

func (g *lowerer) finishLoweredCall(e *expr, c *callResolution, sig signature, call irCall, targetPkg string, statement, discard bool, f *function) value {
	args := call.args
	sig.callee = call.callee
	if e.async {
		g.emit(irGo{call: call})
		return value{}
	}
	if e.deferred {
		if !sig.throws {
			g.emit(irDefer{call: call})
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
		call.callee = irIdent(delayed)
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
	g.mark(e.pos)
	if !sig.throws || (discard && e.handler == "") {
		if statement {
			g.emit(irExprStmt{call})
			return value{}
		}
		t := g.temp()
		g.emit(irOne(":=", irIdent(t), call))
		if c.resultMode == goCheckPayload {
			// A successful type assertion can still contain a typed nil.
			return g.liftGoNil(irSel(irIdent(t), "item"), sig.result)
		}
		if c.resultMode == goLiftNil {
			return g.liftGoNil(irIdent(t), sig.result)
		}
		if targetPkg != "" && sig.result.HasOptional() {
			return g.convertFromForeign(value{irIdent(t), sig.result}, f.result)
		}
		return value{irIdent(t), sig.result}
	}
	if e.expectThrow || statement && e.handler != "" && e.discardRecovery() {
		// Discard success slots without converting or inspecting their values.
		n := 1
		if sig.result.IsZero() {
			n = 0
		} else if sig.result.kind == kindTuple {
			n = len(sig.result.args)
		}
		lhs := make([]irExpr, n+1)
		for i := range lhs {
			lhs[i] = irIdent("_")
		}
		errName := g.temp()
		lhs[n] = irIdent(errName)
		g.emit(irAssign(":=", lhs, []irExpr{call}))
		if e.expectThrow {
			g.imports["errors"] = "__gofaErrors"
			msg := strconv.Quote(e.pos.String() + ": expected call to throw")
			g.emit(irIf{cond: irBinary{op: "==", x: irIdent(errName), y: irLit{"nil"}}, body: []irStmt{irReturn{values: []irExpr{irCallNamed("__gofaErrors.New", irLit{msg})}}}})
		}
		if e.handler != "" {
			restore := g.scope()
			g.bind(e.handler, typeBasic("error"), false)
			handler := g.collect(func() {
				g.emit(irOne(":=", irIdent(e.handler), irIdent(errName)))
				g.emit(irOne("=", irIdent("_"), irIdent(e.handler)))
				g.block(e.recovery, nil)
			})
			restore()
			g.emit(irIf{cond: irBinary{op: "!=", x: irIdent(errName), y: irLit{"nil"}}, body: handler})
		}
		return value{}
	}
	if statement && sig.result.kind == kindTuple {
		// Ignore all success values, but still propagate or recover the error.
		for _, slot := range g.tupleCallValues(e, call, targetPkg) {
			g.emit(irOne("=", irIdent("_"), slot))
		}
		return value{}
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
	// The recovery branch assigns a local Gofa value, so normalize the
	// success slot before lowering either branch of the error check.
	if result != nil {
		if c.resultMode == goLiftNil {
			*result = g.liftGoNil(result.code, result.typ)
		}
		if targetPkg != "" && result.typ.HasOptional() {
			*result = g.convertFromForeign(*result, f.result)
		}
	}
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
