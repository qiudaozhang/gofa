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
)

type callArg struct {
	typ  Type
	mode argMode
}

// callResolution carries the semantic result of a checked call expression to
// lowering. Go calls keep the resolved (possibly instantiated) signature.
type callResolution struct {
	kind   callKind
	result Type
	throws bool
	args   []callArg
	goSig  *types.Signature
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
