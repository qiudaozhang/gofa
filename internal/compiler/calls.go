package compiler

import "go/types"

// callKind records which resolution path produced a call. Lowering consumes
// this decision instead of repeating scope, receiver and method lookups.
type callKind uint8

const (
	callGofaFree callKind = iota + 1
	callGofaMethod
	callGofaOperator
	callFunctionValue
	callGoFunc
	callGoMethod
	callGoValue
	callGoConversion
	callBuiltin
	callCollection
	callChannel
)

// argMode records the conversion applied to one checked call argument.
type argMode uint8

const (
	argValue argMode = iota
	argPointer
	argNil
	argOptional
	argConvert
)

type callArg struct {
	typ  Type
	mode argMode
}

// callResolution carries the semantic result of a checked call expression to
// lowering. Go calls keep the resolved (possibly instantiated) signature.
type callResolution struct {
	kind       callKind
	result     Type
	throws     bool
	args       []callArg
	goSig      *types.Signature
	resultMode goResultMode
	tupleModes []goResultMode
}

func (tc *typeChecker) resolveCall(e *expr, kind callKind) *callResolution {
	if e.call == nil {
		e.call = &callResolution{}
	}
	e.call.kind = kind
	if len(e.call.args) != len(e.args) {
		e.call.args = make([]callArg, len(e.args))
	}
	return e.call
}

func (tc *typeChecker) planCallArg(e *expr, i int, typ Type, mode argMode) {
	if e.call == nil {
		e.call = &callResolution{}
	}
	if len(e.call.args) != len(e.args) {
		e.call.args = make([]callArg, len(e.args))
	}
	if i >= 0 && i < len(e.call.args) {
		e.call.args[i] = callArg{typ: typ, mode: mode}
	}
}

// Preserve left-to-right evaluation: a method receiver or function value
// must be captured before any argument that may change it.
func hasDefaultArgs(e *expr) bool {
	if e.call == nil || e.call.kind != callGofaFree && e.call.kind != callGofaMethod {
		return false
	}
	for _, a := range e.args {
		if a == nil {
			return true
		}
	}
	return false
}

func (g *lowerer) prepareDefaultCall(e *expr, callee irExpr, pkg string) irCall {
	f := e.target
	if f == nil {
		fail(e.pos, "missing default argument target")
	}
	var recv irExpr
	if e.call.kind == callGofaMethod {
		sel, ok := callee.(irSelector)
		if !ok {
			fail(e.pos, "missing method receiver for default arguments")
		}
		recvTemp := g.temp()
		if f.mutable {
			g.emit(irOne(":=", irIdent(recvTemp), irUnary{op: "&", x: sel.x, paren: true}))
		} else {
			g.emit(irOne(":=", irIdent(recvTemp), sel.x))
		}
		recv = irIdent(recvTemp)
		callee = irSelector{x: recv, name: sel.name}
	}
	args := make([]irExpr, len(f.params))
	order := e.sourceOrder
	if order == nil {
		for i, a := range e.args {
			if a != nil {
				order = append(order, i)
			}
		}
	}
	for _, i := range order {
		if i >= len(e.args) || e.args[i] == nil {
			continue
		}
		v := g.callArgValue(e, i)
		if pkg != "" && e.call != nil && i < len(e.call.args) {
			plan := e.call.args[i]
			if plan.mode == argValue && plan.typ.HasOptional() {
				v = g.convertToForeign(v, f.params[i].typ, pkg)
			}
		}
		t := g.temp()
		// Declare the temporary with the parameter type instead of relying on
		// Go's inference: integer literals passed to wider numeric parameters
		// (e.g. i64) would otherwise become int and fail to compile at the
		// default-argument helper call.
		typ := f.params[i].typ
		if e.call != nil && i < len(e.call.args) {
			plan := e.call.args[i]
			if !plan.typ.IsZero() {
				typ = plan.typ
			}
			if plan.mode == argPointer {
				typ = typePointer(typ)
			}
		}
		g.emit(irVar{name: t, typ: typ.String(), init: v.code})
		args[i] = irIdent(t)
	}
	for i, p := range f.params {
		if args[i] != nil {
			continue
		}
		if p.defaultRef == "" {
			fail(e.pos, "missing argument for parameter %s", p.name)
		}
		var helperArgs []irExpr
		if e.call.kind == callGofaMethod {
			helperArgs = append(helperArgs, recv)
		}
		helperArgs = append(helperArgs, args[:i]...)
		t := g.temp()
		g.emit(irOne(":=", irIdent(t), irCallNamed(p.defaultRef, helperArgs...)))
		args[i] = irIdent(t)
	}
	return irCall{callee: callee, args: args}
}

func (g *lowerer) prepareCall(e *expr, callee irExpr, pkg string) irCall {
	if hasDefaultArgs(e) {
		return g.prepareDefaultCall(e, callee, pkg)
	}
	o := operands{g: g}
	kind := e.call.kind
	capture := kind == callGoValue || kind == callGoMethod || kind == callFunctionValue || kind == callGofaMethod
	genericMethod := kind == callGofaMethod && e.target.genericMethod()
	if genericMethod {
		// Capture self before evaluating arguments, just like a method value.
		sel, ok := callee.(irSelector)
		if !ok {
			fail(e.pos, "missing receiver for generic method %s", e.target.name)
		}
		recv := sel.x
		if e.target.mutable {
			recv = irUnary{op: "&", x: recv, paren: true}
		}
		o.add(recv)
	} else if capture {
		o.add(callee)
	}
	g.appendCallArgs(&o, e, pkg)
	args := o.values
	if capture {
		callee, args = args[0], args[1:]
	}
	if e.sourceOrder != nil {
		ordered := make([]irExpr, len(args))
		for pos, i := range e.sourceOrder {
			ordered[i] = args[pos]
		}
		args = ordered
	}
	if genericMethod {
		name := e.target.goName()
		if pkg != "" {
			name = pkg + "." + name
		}
		_, receiverArgs, _ := e.base.typ.Instance()
		var concrete []string
		for _, arg := range receiverArgs {
			concrete = append(concrete, arg.String())
		}
		for _, tp := range e.target.generic {
			concrete = append(concrete, e.instance[tp.name].String())
		}
		args = append([]irExpr{callee}, args...)
		callee = irTypeApply{base: qualifiedIRName(name), args: concrete}
	}
	return irCall{callee: callee, args: args, ellipsis: e.spread}
}

func (g *lowerer) functionCallee(e *expr) irExpr {
	if e.base == nil {
		return irIdent(e.atom)
	}
	name := e.atom
	if e.selectorPlan != nil && e.selectorPlan.name != "" {
		name = e.selectorPlan.name
	}
	return irSel(g.eval(e.base).code, name)
}

// Older statement catches may end in a fallback literal or tuple. Keep
// type checking these as values even when their result is discarded.
func (e *expr) discardRecovery() bool {
	if e.expectThrow || len(e.recovery) == 0 {
		return true
	}
	last := e.recovery[len(e.recovery)-1]
	return last.kind != "expr" || last.value.args != nil
}

// Resolve labels before generic inference. Keep a permutation so lowering
// can evaluate arguments in their original order before making the call.
func (tc *typeChecker) orderNamed(e *expr, params []param) {
	if e.sourceOrder != nil || e.spread {
		return
	}
	hasDefault := false
	for _, p := range params {
		if p.defaultExpr != nil {
			hasDefault = true
			break
		}
	}
	if e.labels == nil && !hasDefault {
		return
	}
	if len(e.args) > len(params) && e.labels == nil || e.labels != nil && len(e.labels) != len(e.args) {
		return
	}
	indices := map[string]int{}
	for i, p := range params {
		indices[p.name] = i
	}
	args := make([]*expr, len(params))
	order := make([]int, 0, len(e.args))
	for pos, a := range e.args {
		label := ""
		if e.labels != nil {
			label = e.labels[pos]
		}
		i := pos
		if label != "" {
			var ok bool
			i, ok = indices[label]
			if !ok || args[i] != nil {
				tc.diags.reportCode(a.pos, CodeSemanticError, "unknown or repeated parameter %s", label)
				return
			}
		} else if pos >= len(params) || args[pos] != nil {
			tc.diags.reportCode(a.pos, CodeSemanticError, "expected at most %d arguments", len(params))
			return
		}
		args[i] = a
		order = append(order, i)
	}
	for i, p := range params {
		if args[i] == nil && p.defaultExpr == nil {
			tc.diags.reportCode(e.pos, CodeSemanticError, "missing argument for parameter %s", p.name)
		}
	}
	e.args, e.sourceOrder = args, order
}
