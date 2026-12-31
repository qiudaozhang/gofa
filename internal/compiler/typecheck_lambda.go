package compiler

import (
	"text/scanner"
)

func lambdaParamNames(e *expr) []string {
	if len(e.names) > 0 {
		return e.names
	}
	if e.atom != "" {
		return []string{e.atom}
	}
	return nil
}

func (tc *typeChecker) lambdaExpr(e *expr, scope *typedScope, want Type) Type {
	return tc.lambdaExprContext(e, scope, want, false)
}

func (tc *typeChecker) lambdaExprContext(e *expr, scope *typedScope, want Type, allowThrows bool) Type {
	if want.IsOptional() {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "lambda requires a matching fn type")
		return Type{}
	}
	params, result, ok := want.Func()
	if !ok {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "lambda requires a matching fn type")
		return Type{}
	}
	names := lambdaParamNames(e)
	if len(names) != len(params) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "lambda requires a matching fn type")
		return Type{}
	}
	child := newTypedScope(scope)
	for i, name := range names {
		child.declare(name, callbackInput(want, params[i]), false)
	}
	rawResult := result
	result = callbackInput(want, result)
	var actual Type
	propagates := tc.withLambdaContext(result, true, allowThrows, func() {
		actual = tc.expr(e.right, child, result)
	})
	if allowThrows {
		e.throws = propagates || allowThrows
	} else {
		e.throws = propagates
	}
	if result.IsZero() {
		if !actual.IsZero() && !isVoidType(actual) {
			tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "cannot use %s as () in lambda", actual)
		}
	} else if isVoidType(actual) {
		tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
	} else {
		tc.require(e.right, actual, result, " in lambda")
	}
	return typeFunc(params, rawResult)
}

func (tc *typeChecker) withLambdaContext(result Type, resultKnown bool, allowThrows bool, check func()) bool {
	prev := tc.current
	prevCleanup, prevLoops, prevDiscard, prevStmt := tc.cleanup, tc.loopDepth, tc.discardCall, tc.statementCall
	ctx := &funcCheckCtx{
		f:           &function{name: "lambda", explicit: resultKnown, result: result},
		result:      result,
		resultKnown: resultKnown,
		explicit:    resultKnown,
	}
	if prev != nil {
		ctx.generics = prev.generics
	}
	ctx.throws = allowThrows
	tc.current, tc.cleanup, tc.loopDepth, tc.discardCall, tc.statementCall = ctx, 0, 0, nil, nil
	check()
	tc.current, tc.cleanup, tc.loopDepth, tc.discardCall, tc.statementCall = prev, prevCleanup, prevLoops, prevDiscard, prevStmt
	return ctx.propagates
}

func (tc *typeChecker) callbackLambda(e *expr, elem Type, scope *typedScope, want Type) Type {
	if e == nil || e.kind != "lambda" {
		pos := scanner.Position{}
		if e != nil {
			pos = e.pos
		}
		tc.diags.reportCode(pos, "gofa.semantic-error", "expected arrow lambda")
		if e != nil {
			tc.expr(e, scope, Type{})
		}
		return Type{}
	}
	names := lambdaParamNames(e)
	if len(names) != 1 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected arrow lambda")
		return Type{}
	}
	child := newTypedScope(scope)
	child.declare(names[0], elem, false)
	var actual Type
	propagates := tc.withLambdaContext(want, !want.IsZero(), true, func() {
		actual = tc.expr(e.right, child, want)
	})
	e.throws = propagates
	if !want.IsZero() {
		if isVoidType(actual) {
			tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(e.right, actual, want, " in lambda")
		}
	}
	return actual
}
