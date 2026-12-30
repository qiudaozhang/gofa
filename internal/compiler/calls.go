package compiler

import "go/types"

// callKind records which resolution path produced a call. Lowering consumes
// this decision instead of repeating scope, receiver and method lookups.
type callKind uint8

const (
	callGofaFree callKind = iota + 1
	callGofaMethod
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
func (g *lowerer) prepareCall(e *expr, callee irExpr, pkg string) irCall {
	o := operands{g: g}
	kind := e.call.kind
	capture := kind == callGoValue || kind == callGoMethod || kind == callFunctionValue || kind == callGofaMethod
	if capture {
		o.add(callee)
	}
	g.appendCallArgs(&o, e, pkg)
	args := o.values
	if capture {
		callee, args = args[0], args[1:]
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
