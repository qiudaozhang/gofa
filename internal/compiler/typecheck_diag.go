package compiler

import (
	"text/scanner"
)

// collectionPath names a mutable collection expression in the same simple
// form code generation uses for its iteration guard.
func collectionPath(e *expr) string {
	if e == nil {
		return ""
	}
	if e.base != nil {
		if e.args != nil || e.safe || e.kind != "" {
			return ""
		}
		base := collectionPath(e.base)
		if base == "" {
			return ""
		}
		return base + "." + e.atom
	}
	if e.kind == "" && e.args == nil && e.left == nil && e.right == nil && e.atom != "" {
		return e.atom
	}
	return ""
}

func (tc *typeChecker) require(e *expr, actual, want Type, context string) bool {
	if e == nil {
		return tc.checkValue(scanner.Position{}, actual, want, context)
	}
	return tc.checkValue(e.pos, actual, want, context)
}

func (tc *typeChecker) checkValue(pos scanner.Position, actual, want Type, context string) bool {
	if want.IsZero() || actual.IsZero() {
		return true
	}
	if isVoidType(actual) {
		tc.diags.reportCode(pos, "gofa.semantic-error", "cannot use () as %s%s", want, context)
		return false
	}
	if isVoidType(want) {
		return true
	}
	if tc.assignable(actual, want) {
		return true
	}
	if tc.isGofaInterfaceType(want) {
		if ok, missing := tc.implementsGofaInterface(actual, want); !ok {
			suffix := ""
			if missing != "" {
				suffix = " (missing method " + missing + ")"
			}
			tc.diags.reportCode(pos, "gofa.semantic-error", "cannot use %s as %s%s: %s does not implement %s%s", actual, want, context, actual, want, suffix)
			return false
		}
	}
	tc.diags.reportCode(pos, "gofa.semantic-error", "cannot use %s as %s%s", actual, want, context)
	return false
}
