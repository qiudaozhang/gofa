package compiler

import (
	"strings"
)

func (tc *typeChecker) binaryExpr(e *expr, scope *typedScope, want Type) Type {
	if e.left == nil {
		switch e.atom {
		case "!":
			rt := tc.expr(e.right, scope, Type{})
			if rt.IsZero() || isVoidType(rt) {
				if isVoidType(rt) {
					tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
				}
				return Type{}
			}
			if tc.isBoolType(rt) {
				return typeBasic("bool")
			}
			if tc.overloadedUnary(e, scope, rt) {
				return e.typ
			}
			tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "cannot use %s as bool after !", rt)
			return Type{}
		case "-":
			target := want
			if elem, ok := target.OptionalElem(); ok {
				target = elem
			}
			var rt Type
			if tc.isNumericType(target) {
				rt = tc.expr(e.right, scope, target)
			} else {
				rt = tc.expr(e.right, scope, Type{})
			}
			if rt.IsZero() || isVoidType(rt) {
				if isVoidType(rt) {
					tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
				}
				return Type{}
			}
			if tc.isNumericType(rt) {
				if tc.isNumericType(target) && isNumericLiteralExpr(e.right) && rt.Equal(target) {
					return target
				}
				return rt
			}
			if tc.overloadedUnary(e, scope, rt) {
				return e.typ
			}
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "operator - not defined on %s", rt)
			return Type{}
		}
	}
	op := e.atom
	switch op {
	case "&&", "||":
		lt := tc.expr(e.left, scope, typeBasic("bool"))
		tc.require(e.left, lt, typeBasic("bool"), " in "+op)
		rt := tc.expr(e.right, scope, typeBasic("bool"))
		tc.require(e.right, rt, typeBasic("bool"), " in "+op)
		return typeBasic("bool")
	case "??":
		e.left.keepOptional = true
		lt := tc.expr(e.left, scope, Type{})
		if lt.IsZero() {
			tc.expr(e.right, scope, Type{})
			return Type{}
		}
		if isVoidType(lt) {
			tc.diags.reportCode(e.left.pos, "gofa.semantic-error", "expression has no value")
			tc.expr(e.right, scope, Type{})
			return Type{}
		}
		elem, ok := lt.OptionalElem()
		if !ok {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "?? requires optional value")
			tc.expr(e.right, scope, Type{})
			return Type{}
		}
		if e.right != nil && e.right.kind == "raise" {
			tc.raiseExpr(e.right, scope)
			return elem
		}
		rt := tc.expr(e.right, scope, elem)
		if isVoidType(rt) {
			tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(e.right, rt, elem, " in ??")
		}
		return elem
	case "==", "!=":
		if isNilExpr(e.right) {
			e.left.keepOptional = true
			lt := tc.expr(e.left, scope, Type{})
			if !lt.IsOptional() && !lt.IsGoNilable() && !lt.IsZero() {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "nil requires an optional type or Go nilable type")
			}
			return typeBasic("bool")
		}
		if isNilExpr(e.left) {
			e.right.keepOptional = true
			rt := tc.expr(e.right, scope, Type{})
			if !rt.IsOptional() && !rt.IsGoNilable() && !rt.IsZero() {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "nil requires an optional type or Go nilable type")
			}
			return typeBasic("bool")
		}
	}
	if op == "==" || op == "!=" || op == "<" || op == "<=" || op == ">" || op == ">=" || op == "+" || op == "-" || op == "*" || op == "/" || op == "%" {
		return tc.binaryWithOperators(e, scope, op)
	}
	return Type{}
}

func (tc *typeChecker) hasOperator(t Type, op string, unary bool) (*function, bool) {
	if t.IsZero() || isVoidType(t) {
		return nil, false
	}
	owner := tc.constraintOf(t)
	rec, _ := tc.c.recordType(owner)
	if rec == nil {
		return nil, false
	}
	f := tc.c.syms.lookupFunction(rec.name + "." + operatorKey(op, unary))
	if f == nil || f.operator == "" || f.unary != unary || f.operator != op {
		return nil, false
	}
	return f, true
}

func (tc *typeChecker) overloadedUnary(e *expr, scope *typedScope, rt Type) bool {
	f, ok := tc.hasOperator(rt, e.atom, true)
	if !ok {
		return false
	}
	e.opTarget = f
	e.opUnary = true
	e.call = &callResolution{kind: callGofaOperator}
	result := tc.resultOfCall(f, e.pos, bindings{})
	e.typ = tc.finishCall(e, scope, result, f.throws, f.name)
	return true
}

func (tc *typeChecker) binaryWithOperators(e *expr, scope *typedScope, op string) Type {
	rightReceiver := func(rt, lt Type, leftDone bool) (Type, bool) {
		f, ok := tc.hasOperator(rt, op, false)
		if !ok {
			return Type{}, false
		}
		param := f.params[0].typ
		if !leftDone {
			lt = tc.expr(e.left, scope, param)
		}
		if lt.IsNamed("int") && param.IsNamed("int64") {
			e.left.widenInt = true
			lt = param
		}
		if lt.IsZero() || isVoidType(lt) {
			if isVoidType(lt) {
				tc.diags.reportCode(e.left.pos, "gofa.semantic-error", "expression has no value")
			}
			return Type{}, true
		}
		tc.require(e.left, lt, param, " in "+op)
		e.opTarget = f
		e.opUnary = false
		e.opSwapped = true
		e.call = &callResolution{kind: callGofaOperator, args: []callArg{{typ: param, mode: argValue}}}
		result := tc.resultOfCall(f, e.pos, bindings{})
		return tc.finishCall(e, scope, result, f.throws, f.name), true
	}

	leftLit := isNumericLiteralExpr(e.left)
	if leftLit {
		rt := tc.expr(e.right, scope, Type{})
		if rt.IsZero() || isVoidType(rt) {
			if isVoidType(rt) {
				tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
			}
			return Type{}
		}
		if out, ok := rightReceiver(rt, Type{}, false); ok {
			return out
		}
		if isNumericLiteralExpr(e.right) {
			if isFloatLiteralExpr(e.left) || isFloatLiteralExpr(e.right) {
				want := typeBasic("float64")
				lt := tc.expr(e.left, scope, want)
				rt = tc.expr(e.right, scope, want)
				return tc.builtinBinary(e, op, lt, rt)
			}
			lt := tc.expr(e.left, scope, Type{})
			return tc.builtinBinary(e, op, lt, rt)
		}
		lt := tc.expr(e.left, scope, Type{})
		if tc.isNumericType(rt) {
			lt = tc.expr(e.left, scope, rt)
		}
		return tc.builtinBinary(e, op, lt, rt)
	}

	lt := tc.expr(e.left, scope, Type{})
	if lt.IsZero() || isVoidType(lt) {
		if isVoidType(lt) {
			tc.diags.reportCode(e.left.pos, "gofa.semantic-error", "expression has no value")
		}
		tc.expr(e.right, scope, Type{})
		return Type{}
	}
	if f, ok := tc.hasOperator(lt, op, false); ok {
		param := f.params[0].typ
		rt := tc.expr(e.right, scope, param)
		if rt.IsNamed("int") && param.IsNamed("int64") {
			e.right.widenInt = true
			rt = param
		}
		if rt.IsZero() || isVoidType(rt) {
			if isVoidType(rt) {
				tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
			}
			return Type{}
		}
		tc.require(e.right, rt, param, " in "+op)
		e.opTarget = f
		e.opUnary = false
		e.call = &callResolution{kind: callGofaOperator, args: []callArg{{typ: param, mode: argValue}}}
		result := tc.resultOfCall(f, e.pos, bindings{})
		return tc.finishCall(e, scope, result, f.throws, f.name)
	}
	var rt Type
	if isNumericLiteralExpr(e.right) && tc.isNumericType(lt) {
		rt = tc.expr(e.right, scope, lt)
	} else {
		rt = tc.expr(e.right, scope, Type{})
	}
	if rt.IsZero() || isVoidType(rt) {
		if isVoidType(rt) {
			tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
		}
		return Type{}
	}
	if lt.IsNamed("int") && rt.IsNamed("int64") {
		e.left.widenInt = true
		lt = rt
	} else if rt.IsNamed("int") && lt.IsNamed("int64") {
		e.right.widenInt = true
		rt = lt
	}
	if out, ok := rightReceiver(rt, lt, true); ok {
		return out
	}
	return tc.builtinBinary(e, op, lt, rt)
}

func (tc *typeChecker) builtinBinary(e *expr, op string, lt, rt Type) Type {
	if e.handler != "" {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "operator %s does not throw", op)
	}
	switch op {
	case "==", "!=":
		if lt.IsZero() || rt.IsZero() || isVoidType(lt) || isVoidType(rt) {
			if isVoidType(lt) || isVoidType(rt) {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "expression has no value")
			}
			return typeBasic("bool")
		}
		if !tc.comparableOperands(lt, rt) {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot compare %s and %s with %s", lt, rt, op)
		}
		return typeBasic("bool")
	case "<", "<=", ">", ">=":
		if lt.IsZero() || rt.IsZero() || isVoidType(lt) || isVoidType(rt) {
			if isVoidType(lt) || isVoidType(rt) {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "expression has no value")
			}
			return typeBasic("bool")
		}
		if !lt.Equal(rt) || !tc.isOrderedType(lt) {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot compare %s and %s with %s", lt, rt, op)
		}
		return typeBasic("bool")
	case "+", "-", "*", "/", "%":
		if lt.IsZero() || rt.IsZero() || isVoidType(lt) || isVoidType(rt) {
			if isVoidType(lt) || isVoidType(rt) {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "expression has no value")
			}
			return Type{}
		}
		if op == "+" && tc.isStringType(lt) && tc.isStringType(rt) {
			if !lt.Equal(rt) {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot use %s as %s in +", rt, lt)
				return Type{}
			}
			return lt
		}
		if tc.isNumericType(lt) && tc.isNumericType(rt) {
			if !lt.Equal(rt) {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot use %s as %s in %s", rt, lt, op)
				return Type{}
			}
			return lt
		}
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot use %s as %s in %s", rt, lt, op)
		return Type{}
	}
	return Type{}
}

func (tc *typeChecker) binaryOperands(e *expr, scope *typedScope) (Type, Type) {
	if isNumericLiteralExpr(e.left) && isNumericLiteralExpr(e.right) {
		if isFloatLiteralExpr(e.left) || isFloatLiteralExpr(e.right) {
			want := typeBasic("float64")
			return tc.expr(e.left, scope, want), tc.expr(e.right, scope, want)
		}
		return tc.expr(e.left, scope, Type{}), tc.expr(e.right, scope, Type{})
	}
	if isNumericLiteralExpr(e.left) {
		rt := tc.expr(e.right, scope, Type{})
		if tc.isNumericType(rt) {
			lt := tc.expr(e.left, scope, rt)
			return lt, rt
		}
		lt := tc.expr(e.left, scope, Type{})
		return lt, rt
	}
	if isNumericLiteralExpr(e.right) {
		lt := tc.expr(e.left, scope, Type{})
		if tc.isNumericType(lt) {
			rt := tc.expr(e.right, scope, lt)
			return lt, rt
		}
		rt := tc.expr(e.right, scope, Type{})
		return lt, rt
	}
	lt, rt := tc.expr(e.left, scope, Type{}), tc.expr(e.right, scope, Type{})
	if lt.IsNamed("int") && rt.IsNamed("int64") {
		e.left.widenInt = true
		lt = rt
	} else if rt.IsNamed("int") && lt.IsNamed("int64") {
		e.right.widenInt = true
		rt = lt
	}
	return lt, rt
}

func isIntAtom(s string) bool {
	return len(s) > 0 && s[0] >= '0' && s[0] <= '9'
}

func isRuneLiteralAtom(s string) bool {
	return len(s) >= 2 && s[0] == '\''
}

func isFloatLiteralAtom(s string) bool {
	if !isIntAtom(s) {
		return false
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") || strings.HasPrefix(s, "0b") || strings.HasPrefix(s, "0B") || strings.HasPrefix(s, "0o") || strings.HasPrefix(s, "0O") {
		return false
	}
	return strings.ContainsAny(s, ".eE")
}

func isFloatLiteralExpr(e *expr) bool {
	if e == nil {
		return false
	}
	if e.kind == "" && e.base == nil && e.args == nil && e.left == nil && e.right == nil && isFloatLiteralAtom(e.atom) {
		return true
	}
	if e.kind == "" && e.left == nil && e.atom == "-" && isFloatLiteralExpr(e.right) {
		return true
	}
	return false
}

func isNumericLiteralExpr(e *expr) bool {
	if e == nil {
		return false
	}
	if e.kind == "" && e.base == nil && e.args == nil && e.left == nil && e.right == nil && isIntAtom(e.atom) {
		return true
	}
	if e.kind == "" && e.left == nil && e.atom == "-" && isNumericLiteralExpr(e.right) {
		return true
	}
	return false
}

func (tc *typeChecker) comparableOperands(lt, rt Type) bool {
	if lt.Equal(rt) {
		return tc.isComparable(lt)
	}
	if lt.IsOptional() || rt.IsOptional() {
		return false
	}
	if tc.isGoInterfaceType(lt) || tc.isGoInterfaceType(rt) || tc.isGofaInterfaceType(lt) || tc.isGofaInterfaceType(rt) {
		return tc.assignable(lt, rt) || tc.assignable(rt, lt)
	}
	return false
}
