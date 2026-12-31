package compiler

import (
	"fmt"
	"go/types"
	"text/scanner"
)

func (tc *typeChecker) callExpr(e *expr, scope *typedScope) Type {
	if e.safe && tc.isPackageExpr(e.base, scope) {
		tc.diags.reportCode(e.pos, CodeSemanticError, "?. requires optional receiver")
		return Type{}
	}
	if e.base == nil && e.atom == "channel" {
		return tc.channelCall(e, scope)
	}
	if e.base == nil {
		if b, ok := scope.lookup(e.atom); ok {
			if elem, optional := b.typ.OptionalElem(); optional {
				if _, ok := tc.goCallable(elem); ok {
					tc.diags.reportCode(e.pos, CodeSemanticError, "optional function %s requires if let or ?? before calling", e.atom)
					return Type{}
				}
			}
			if sig, ok := tc.goCallable(b.typ); ok {
				tc.c.use(e.atom, LocalSymbol, e.localDecl, e.atomPos, false, false)
				return tc.callGoValue(e, scope, sig, e.atom)
			}
			if params, result, ok := b.typ.Func(); ok {
				tc.c.use(e.atom, LocalSymbol, e.localDecl, e.atomPos, false, false)
				return tc.callFunctionValue(e, scope, params, result)
			}
		}
	}
	if e.base != nil && tc.isPackageExpr(e.base, scope) {
		pkg := e.base.atom
		if tc.c.local[pkg] {
			full := pkg + "." + e.atom
			if f := tc.c.syms.lookupFunction(full); f != nil {
				return tc.callGofaFree(e, scope, f)
			}
			tc.diags.reportCode(e.pos, "gofa.unknown-name", "unknown function %s", full)
			for _, a := range e.args {
				tc.expr(a, scope, Type{})
			}
			return Type{}
		}
		if p := tc.c.packages[pkg]; p != nil {
			switch obj := p.Scope().Lookup(e.atom).(type) {
			case *types.Func:
				if obj.Exported() {
					tc.resolveCall(e, callGoFunc)
					return tc.callGoSignature(e, scope, obj.Type().(*types.Signature), pkg+"."+e.atom)
				}
			case *types.Var:
				if _, ok := obj.Type().Underlying().(*types.Signature); ok && obj.Exported() {
					tc.diags.reportCode(e.pos, CodeSemanticError, "optional Go function %s.%s requires if let or ?? before calling", pkg, e.atom)
					return Type{}
				}
			case *types.TypeName:
				if obj.Exported() && goConversionTarget(obj.Type()) {
					return tc.callGoConversion(e, scope, obj.Type(), pkg+"."+e.atom)
				}
			}
		}
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}
	}
	if e.base != nil {
		return tc.methodCall(e, scope)
	}
	if f := tc.c.syms.lookupFunction(e.atom); f != nil {
		return tc.callGofaFree(e, scope, f)
	}
	if builtinFunctions[e.atom] || isNumericConversion(e.atom) {
		return tc.builtinCall(e, scope)
	}
	if b, ok := scope.lookup(e.atom); ok {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot call non-function %s of type %s", e.atom, b.typ)
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}
	}
	tc.diags.reportCode(e.pos, "gofa.unknown-name", "unknown function %s", e.atom)
	for _, a := range e.args {
		tc.expr(a, scope, Type{})
	}
	return Type{}
}

func (tc *typeChecker) callFunctionValue(e *expr, scope *typedScope, params []Type, result Type) Type {
	tc.resolveCall(e, callFunctionValue)
	if len(e.types) > 0 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "not a generic function")
	}
	if len(e.args) != len(params) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected %d arguments for %s", len(params), e.atom)
	}
	for i, a := range e.args {
		if i >= len(params) {
			tc.expr(a, scope, Type{})
			continue
		}
		tc.planCallArg(e, i, params[i], argValue)
		actual := tc.expr(a, scope, params[i])
		if isVoidType(actual) {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
			continue
		}
		tc.require(a, actual, params[i], " in argument to "+e.atom)
	}
	return tc.finishCall(e, scope, result, false, e.atom)
}

func (tc *typeChecker) goCallable(t Type) (*types.Signature, bool) {
	// A Gofa function can have the same structural type as a Go function.
	// Only imported signatures use the Go error convention.
	if t.kind == kindFunc {
		sig, ok := t.origin.(*types.Signature)
		return sig, ok
	}
	if t.kind != kindNamed {
		return nil, false
	}
	gt := tc.goTypeOf(t)
	if gt == nil {
		return nil, false
	}
	sig, ok := types.Unalias(gt).Underlying().(*types.Signature)
	if !ok {
		return nil, false
	}
	return sig, true
}

func (tc *typeChecker) callGofaFree(e *expr, scope *typedScope, f *function) Type {
	if e.target == nil {
		pos := e.atomPos
		if e.base != nil {
			pos = e.namePos
		}
		tc.c.use(e.atom, FunctionSymbol, f.namePos, pos, f.public, false)
	}
	e.target = f
	tc.resolveCall(e, callGofaFree)
	tc.orderNamed(e, f.params)
	if f.owner == "" && len(f.generic) > 0 {
		return tc.callGeneric(e, scope, f, bindings{})
	}
	if len(e.types) > 0 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "not a generic function")
	}
	tc.checkFixedArgs(e, scope, f.params, f.name)
	result := tc.resultOfCall(f, e.pos, bindings{})
	return tc.finishCall(e, scope, result, f.throws, f.name)
}

func (tc *typeChecker) checkFixedArgs(e *expr, scope *typedScope, params []param, name string) {
	if len(e.args) != len(params) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected %d arguments for %s", len(params), name)
	}
	for i, a := range e.args {
		if i >= len(params) {
			tc.expr(a, scope, Type{})
			continue
		}
		p := params[i]
		if a == nil {
			tc.planCallArg(e, i, p.typ, argValue)
			continue
		}
		mode := argValue
		if a.mutable {
			mode = argPointer
		}
		tc.planCallArg(e, i, p.typ, mode)
		if p.mutable != a.mutable {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "mut argument must match mut parameter")
		}
		actual := tc.expr(a, scope, p.typ)
		if isVoidType(actual) {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(a, actual, p.typ, " in argument to "+name)
		}
		if a.mutable && p.mutable {
			tc.requireMutable(a, scope)
		}
	}
}

func (tc *typeChecker) hasUnresolved(want Type, b bindings) bool {
	for name, actual := range b {
		if actual.IsZero() && want.ContainsName(name) {
			return true
		}
	}
	return false
}

func (tc *typeChecker) callGeneric(e *expr, scope *typedScope, f *function, b bindings) Type {
	if len(e.types) > 0 && len(e.types) != len(f.generic) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "wrong type argument count for %s", f.name)
	}
	validated := map[string]bool{}
	for _, arg := range e.types {
		tc.validateTypeSeen(arg, e.pos, validated)
	}
	for i, tp := range f.generic {
		if i < len(e.types) {
			b[tp.name] = e.types[i]
		} else {
			b[tp.name] = Type{}
		}
	}
	if len(e.args) != len(f.params) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected %d arguments for %s", len(f.params), f.name)
	}
	startErrors := len(tc.diags.items)
	inferPos := map[string]scanner.Position{}
	for i, a := range e.args {
		if i >= len(f.params) {
			if a != nil {
				tc.expr(a, scope, Type{})
			}
			continue
		}
		if a == nil {
			continue
		}
		p := f.params[i]
		if p.mutable != a.mutable {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "mut argument must match mut parameter")
		}
		want := b.apply(p.typ)
		if tc.hasUnresolved(want, b) {
			want = Type{}
		}
		actual := tc.expr(a, scope, want)
		if isVoidType(actual) {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(a, actual, want, " in argument to "+f.name)
		}
		if a.mutable && p.mutable {
			tc.requireMutable(a, scope)
		}
		if !actual.IsZero() && !isVoidType(actual) {
			wasUnbound := map[string]bool{}
			for _, tp := range f.generic {
				if b[tp.name].IsZero() {
					wasUnbound[tp.name] = true
				}
			}
			b.infer(p.typ, actual)
			for _, tp := range f.generic {
				if wasUnbound[tp.name] && !b[tp.name].IsZero() {
					if _, ok := inferPos[tp.name]; !ok {
						inferPos[tp.name] = a.pos
					}
				}
			}
		}
	}
	if len(e.args) == len(f.params) {
		for i, tp := range f.generic {
			concrete := b[tp.name]
			if concrete.IsZero() {
				if len(tc.diags.items) == startErrors {
					tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot infer %s; provide explicit type arguments", tp.name)
				}
				continue
			}
			constraint := b.apply(tp.typ)
			if ok, reason := tc.satisfiesConstraint(concrete, constraint); !ok {
				msg := fmt.Sprintf("%s does not satisfy %s", concrete, constraint)
				if reason != "" {
					msg += " (" + reason + ")"
				}
				pos := e.pos
				if i < len(e.types) && e.types[i].pos.IsValid() {
					pos = e.types[i].pos
				} else if p, ok := inferPos[tp.name]; ok && p.IsValid() {
					pos = p
				}
				tc.diags.reportCode(pos, "gofa.semantic-error", msg)
			}
		}
	}
	for i, a := range e.args {
		if i >= len(f.params) || a == nil {
			if i < len(f.params) {
				tc.planCallArg(e, i, b.apply(f.params[i].typ), argValue)
			}
			continue
		}
		mode := argValue
		if a.mutable {
			mode = argPointer
		}
		tc.planCallArg(e, i, b.apply(f.params[i].typ), mode)
	}
	for _, p := range f.params {
		tc.validateTypeSeen(b.apply(p.typ), e.pos, validated)
	}
	e.instance = b
	result := tc.resultOfCall(f, e.pos, b)
	tc.validateTypeSeen(result, e.pos, validated)
	return tc.finishCall(e, scope, result, f.throws, f.name)
}

func (tc *typeChecker) finishCall(e *expr, scope *typedScope, result Type, throws bool, name string) Type {
	noResult := result.IsZero() || isVoidType(result)
	if e.call == nil {
		e.call = &callResolution{}
	}
	if e.call.kind != callGofaOperator && len(e.call.args) != len(e.args) {
		e.call.args = make([]callArg, len(e.args))
	}
	e.call.throws = throws
	if noResult {
		e.call.result = Type{}
	} else {
		e.call.result = result
	}
	if e.async {
		if throws || !noResult {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "go requires a non-throwing function without results")
			return typeVoid()
		}
	}
	if e.handler != "" && !throws {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "%s does not throw", name)
	}
	if throws && e.handler == "" && e != tc.discardCall {
		canPropagate := tc.current != nil && tc.current.throws && tc.cleanup == 0 && !e.deferred
		if canPropagate {
			tc.current.propagates = true
		}
		if !canPropagate {
			message := "unhandled error from %s; declare throws or use a catch block"
			if e.deferred || tc.cleanup > 0 {
				message = "unhandled error from %s; deferred cleanup requires a catch block or discard"
			}
			d := tc.diags.reportCode(e.pos, CodeUnhandledError, message, name)
			if e == tc.statementCall || e.deferred {
				d.CatchOffset = e.callEnd
			}
		}
	}
	if e.handler != "" {
		yield := result
		if noResult || (e == tc.statementCall || e.deferred) && e.discardRecovery() {
			yield = Type{}
		}
		tc.recovery(e, scope, yield)
	}
	if noResult {
		return typeVoid()
	}
	return result
}

func (tc *typeChecker) recovery(e *expr, scope *typedScope, yield Type) {
	child := newTypedScope(scope)
	if e.handler != "" {
		child.declare(e.handler, typeBasic("error"), false)
	}
	prevCleanup := tc.cleanup
	if e.deferred {
		tc.cleanup++
	}
	flow, yielded := tc.blockWithYield(e.recovery, child, yield)
	tc.cleanup = prevCleanup
	if !yield.IsZero() && !yielded && flow != flowReturn {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "catch must yield a value or exit the function")
	}
}
func (tc *typeChecker) channelCall(e *expr, scope *typedScope) Type {
	call := tc.resolveCall(e, callChannel)
	if len(e.types) != 1 || len(e.args) > 1 || e.handler != "" || e.async || e.deferred {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected channel<T>(capacity)")
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		if len(e.types) != 1 {
			return Type{}
		}
	}
	if len(e.types) == 1 {
		tc.validateTypeSeen(e.types[0], e.pos, map[string]bool{})
	}
	if len(e.args) == 1 {
		tc.planCallArg(e, 0, typeBasic("int"), argValue)
		actual := tc.expr(e.args[0], scope, typeBasic("int"))
		tc.require(e.args[0], actual, typeBasic("int"), " in channel capacity")
	}
	call.result = typeChan(chanBoth, e.types[0])
	call.throws = false
	return call.result
}

func (tc *typeChecker) builtinCall(e *expr, scope *typedScope) Type {
	tc.resolveCall(e, callBuiltin)
	if target, ok := numericConversionName(e.atom); ok {
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for %s", e.atom)
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			if !tc.isNumericType(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot convert %s to %s", actual, e.atom)
			}
		}
		return tc.finishCall(e, scope, typeBasic(target), false, e.atom)
	}
	switch e.atom {
	case "typeAs":
		if len(e.types) != 1 || len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected typeAs<T>(value)")
			return Type{}
		}
		target := e.types[0]
		tc.validateTypeSeen(target, e.pos, map[string]bool{})
		if target.IsOptional() || isVoidType(target) {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "typeAs requires a non-optional value type")
			return Type{}
		}
		input := tc.expr(e.args[0], scope, Type{})
		if !input.IsZero() && !input.IsNamed("any") {
			tc.diags.reportCode(e.args[0].pos, "gofa.semantic-error", "typeAs requires an any value, got %s", input)
		}
		tc.planCallArg(e, 0, typeBasic("any"), argValue)
		if goNilableType(tc.goTypeOf(target)) {
			e.call.resultMode = goCheckPayload
		}
		return tc.finishCall(e, scope, typeOptional(target), false, e.atom)
	case "channel":
		return tc.channelCall(e, scope)
	case "println":
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if isVoidType(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
			}
		}
		return tc.finishCall(e, scope, Type{}, false, "println")
	case "close":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for close")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if len(e.args) == 1 {
				dir, _, ok := actual.ChanInfo()
				if !actual.IsZero() && (!ok || dir == chanRecv) {
					tc.diags.reportCode(a.pos, "gofa.semantic-error", "close requires a writable channel")
				}
			}
		}
		return tc.finishCall(e, scope, Type{}, false, "close")
	case "error":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for error")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, typeBasic("string"))
			tc.require(a, actual, typeBasic("string"), " in argument to error")
		}
		return tc.finishCall(e, scope, typeBasic("error"), false, "error")
	case "wrap":
		if len(e.args) != 2 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 2 arguments for wrap")
		}
		for i, a := range e.args {
			if i == 0 {
				actual := tc.expr(a, scope, typeBasic("error"))
				tc.require(a, actual, typeBasic("error"), " in argument to wrap")
			} else if i == 1 {
				actual := tc.expr(a, scope, typeBasic("string"))
				tc.require(a, actual, typeBasic("string"), " in argument to wrap")
			} else {
				tc.expr(a, scope, Type{})
			}
		}
		return tc.finishCall(e, scope, typeBasic("error"), false, "wrap")
	case "bytes":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for bytes")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			ok := false
			if tc.isStringType(actual) {
				ok = true
			} else if elem, ok2 := actual.ListElem(); ok2 && elem.IsNamed("byte") {
				ok = true
			}
			if !ok {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot convert %s to bytes", actual)
			}
		}
		return tc.finishCall(e, scope, typeList(typeBasic("byte")), false, "bytes")
	case "string":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for string")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			ok := tc.isStringType(actual)
			if elem, ok2 := actual.ListElem(); ok2 && (elem.IsNamed("byte") || elem.IsNamed("uint8") || elem.IsNamed("int") || elem.IsNamed("int32") || elem.IsNamed("rune")) {
				ok = true
			}
			if tc.isNumericType(actual) {
				ok = true
			}
			if !ok {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot convert %s to string", actual)
			}
		}
		return tc.finishCall(e, scope, typeBasic("string"), false, "string")
	case "bool":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for bool")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			if !tc.isBoolType(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot convert %s to bool", actual)
			}
		}
		return tc.finishCall(e, scope, typeBasic("bool"), false, "bool")
	case "len":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for len")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			if !tc.lenSupported(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "invalid argument to len: %s", actual)
			}
		}
		return tc.finishCall(e, scope, typeBasic("int"), false, "len")
	}
	tc.diags.reportCode(e.pos, "gofa.unknown-name", "unknown function %s", e.atom)
	return Type{}
}

func (tc *typeChecker) lenSupported(t Type) bool {
	if _, ok := t.ListElem(); ok {
		return true
	}
	if _, _, ok := t.MapKeyVal(); ok {
		return true
	}
	if tc.isStringType(t) {
		return true
	}
	if _, _, ok := t.ChanInfo(); ok {
		return true
	}
	if gt := tc.c.lookupType(t); gt != nil {
		switch u := gt.Underlying().(type) {
		case *types.Slice, *types.Map, *types.Chan, *types.Array:
			return true
		case *types.Basic:
			return u.Info()&types.IsString != 0
		case *types.Pointer:
			_, ok := u.Elem().Underlying().(*types.Array)
			return ok
		}
	}
	return false
}
