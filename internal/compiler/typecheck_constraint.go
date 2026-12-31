package compiler

import (
	"go/types"
)

func (tc *typeChecker) usable(t Type) bool {
	return !t.IsZero() && !isVoidType(t)
}

func (tc *typeChecker) constraintOf(t Type) Type {
	if name, args, ok := t.Instance(); ok && len(args) == 0 {
		if constraint, ok := tc.generics()[name]; ok {
			return constraint
		}
	}
	return t
}

func (tc *typeChecker) requireMutable(e *expr, scope *typedScope) {
	if e == nil {
		return
	}
	for e.base != nil {
		if e.args != nil || e.safe {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected mutable target")
			return
		}
		e = e.base
	}
	if e.args != nil || e.kind != "" || !scope.markWrite(e.atom) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected mutable target, use var or mut for %s", e.atom)
	}
}
func (tc *typeChecker) assignable(actual, want Type) bool {
	if actual.IsZero() || want.IsZero() {
		return true
	}
	if isVoidType(actual) || isVoidType(want) {
		return false
	}
	if actual.Equal(want) {
		return true
	}
	if want.IsOptional() {
		we, _ := want.OptionalElem()
		if actual.IsOptional() {
			ae, _ := actual.OptionalElem()
			return tc.assignable(ae, we)
		}
		return tc.assignable(actual, we)
	}
	if actual.IsOptional() {
		return false
	}
	if want.IsNamed("any") {
		return true
	}
	if ad, ae, ok := actual.ChanInfo(); ok {
		if wd, we, ok := want.ChanInfo(); ok {
			return ae.Equal(we) && (ad == wd || ad == chanBoth && (wd == chanSend || wd == chanRecv))
		}
	}
	if tc.isGofaInterfaceType(want) {
		ok, _ := tc.implementsGofaInterface(actual, want)
		return ok
	}
	if ag, wg := tc.goTypeOf(actual), tc.goTypeOf(want); ag != nil && wg != nil {
		return types.AssignableTo(ag, wg)
	} else if wg != nil {
		if iface, ok := wg.Underlying().(*types.Interface); ok {
			if rec, _ := tc.c.recordType(actual); rec != nil {
				ok, _ := tc.gofaImplementsGoInterface(actual, iface)
				return ok
			}
			if actual.kind == kindPointer && actual.elem != nil {
				if rec, _ := tc.c.recordType(*actual.elem); rec != nil {
					ok, _ := tc.gofaImplementsGoInterface(*actual.elem, iface)
					return ok
				}
			}
			if tc.typeParamSatisfiesGo(actual, iface) {
				return true
			}
		}
	}
	return false
}

func (tc *typeChecker) isGofaInterfaceType(t Type) bool {
	name, args, ok := t.Instance()
	if !ok || len(args) != 0 {
		return false
	}
	_, exists := tc.c.syms.interfaces[name]
	return exists
}

func (tc *typeChecker) isGoInterfaceType(t Type) bool {
	gt := tc.goTypeOf(t)
	if gt == nil {
		return false
	}
	_, ok := gt.Underlying().(*types.Interface)
	return ok
}

func (tc *typeChecker) implementsGofaInterface(actual, iface Type) (bool, string) {
	ifaceName, args, ok := iface.Instance()
	if !ok || len(args) != 0 {
		return true, ""
	}
	methods, exists := tc.c.syms.interfaces[ifaceName]
	if !exists {
		return true, ""
	}
	if actualName, aargs, ok := actual.Instance(); ok && len(aargs) == 0 {
		if constraint, exists := tc.generics()[actualName]; exists {
			if constraint.Equal(iface) {
				return true, ""
			}
			if cname, cargs, ok := constraint.Instance(); ok && len(cargs) == 0 {
				if _, exists := tc.c.syms.interfaces[cname]; exists {
					if tc.interfaceCovers(cname, ifaceName) {
						return true, ""
					}
					if len(methods) > 0 {
						return false, methods[0].name
					}
					return false, ""
				}
			}
			if len(methods) > 0 {
				return false, methods[0].name
			}
			return false, ""
		}
	}
	if actualName, aargs, ok := actual.Instance(); ok && len(aargs) == 0 {
		if _, exists := tc.c.syms.interfaces[actualName]; exists {
			if tc.interfaceCovers(actualName, ifaceName) {
				return true, ""
			}
			if len(methods) > 0 {
				return false, methods[0].name
			}
			return false, ""
		}
	}
	if rec, b := tc.c.recordType(actual); rec != nil {
		for _, im := range methods {
			mf := tc.c.syms.lookupFunction(rec.name + "." + im.name)
			if mf == nil || mf.genericMethod() || mf.public != im.public {
				return false, im.name
			}
			if len(mf.params) != len(im.params) || mf.throws != im.throws {
				return false, im.name
			}
			for i := range im.params {
				if mf.params[i].mutable != im.params[i].mutable || !b.apply(mf.params[i].typ).Equal(im.params[i].typ) {
					return false, im.name
				}
			}
			mres := tc.resultOfValue(mf, b)
			if !mres.Equal(im.result) {
				return false, im.name
			}
		}
		return true, ""
	}
	for _, im := range methods {
		fn := tc.c.method(actual, im.goName())
		if fn == nil {
			return false, im.name
		}
		if fn.Params().Len() != len(im.params) {
			return false, im.name
		}
		count := 0
		if !im.result.IsZero() {
			count++
		}
		if im.throws {
			count++
		}
		if fn.Results().Len() != count {
			return false, im.name
		}
	}
	return true, ""
}

func (tc *typeChecker) interfaceCovers(subName, reqName string) bool {
	req, ok := tc.c.syms.interfaces[reqName]
	if !ok {
		return true
	}
	sub, ok := tc.c.syms.interfaces[subName]
	if !ok {
		return false
	}
	for _, im := range req {
		found := false
		for _, sm := range sub {
			if sm.name != im.name || sm.public != im.public || sm.throws != im.throws || len(sm.params) != len(im.params) || !sm.result.Equal(im.result) {
				continue
			}
			match := true
			for i := range im.params {
				if sm.params[i].mutable != im.params[i].mutable || !sm.params[i].typ.Equal(im.params[i].typ) {
					match = false
					break
				}
			}
			if match {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
func (tc *typeChecker) satisfiesConstraint(actual, constraint Type) (bool, string) {
	if actual.IsZero() || constraint.IsZero() {
		return true, ""
	}
	if constraint.IsNamed("any") {
		return true, ""
	}
	if actualName, args, ok := actual.Instance(); ok && len(args) == 0 {
		if c, exists := tc.generics()[actualName]; exists {
			if c.Equal(constraint) {
				return true, ""
			}
			if constraint.IsNamed("comparable") {
				if c.IsNamed("comparable") || tc.isComparable(c) && !tc.isGofaInterfaceType(c) && !tc.isGoInterfaceType(c) {
					return true, ""
				}
				return false, "not comparable"
			}
			if cname, cargs, ok := c.Instance(); ok && len(cargs) == 0 {
				if reqName, _, ok := constraint.Instance(); ok {
					if _, exists := tc.c.syms.interfaces[cname]; exists {
						if tc.interfaceCovers(cname, reqName) {
							return true, ""
						}
					}
				}
			}
		}
	}
	if constraint.IsNamed("comparable") {
		if tc.isComparable(actual) {
			return true, ""
		}
		return false, "not comparable"
	}
	if tc.isGofaInterfaceType(constraint) {
		if ok, missing := tc.implementsGofaInterface(actual, constraint); ok {
			return true, ""
		} else {
			if missing != "" {
				return false, "missing method " + missing
			}
			return false, "does not implement " + constraint.String()
		}
	}
	if gt := tc.c.lookupType(constraint); gt != nil {
		if iface, ok := gt.Underlying().(*types.Interface); ok {
			reason := ""
			if text := goConstraintTypeSet(iface); text != "" {
				reason = "requires " + text
			}
			if actualGo := tc.goTypeOf(actual); actualGo != nil {
				if types.Satisfies(actualGo, iface) {
					return true, ""
				}
				return false, reason
			}
			if rec, _ := tc.c.recordType(actual); rec != nil {
				ok, _ := tc.gofaImplementsGoInterface(actual, iface)
				if ok {
					return true, ""
				}
				return false, reason
			}
		}
	}
	return true, ""
}

func (tc *typeChecker) isComparable(t Type) bool {
	if t.IsZero() || isVoidType(t) {
		return false
	}
	switch t.kind {
	case kindOptional:
		return t.elem != nil && tc.isComparable(*t.elem)
	case kindList, kindMap, kindFunc:
		return false
	case kindChan, kindPointer:
		return true
	case kindTuple:
		for _, a := range t.args {
			if !tc.isComparable(a) {
				return false
			}
		}
		return true
	}
	if gt := tc.goTypeOf(t); gt != nil {
		return types.Comparable(gt)
	}
	if name, args, ok := t.Instance(); ok {
		if c, exists := tc.generics()[name]; exists && len(args) == 0 {
			// Match Go's generic rules: an interface-constrained type parameter
			// is not comparable until its constraint promises comparable types.
			if c.IsNamed("comparable") {
				return true
			}
			return tc.constraintComparable(t)
		}
		if rec := tc.c.syms.lookupRecord(name); rec != nil {
			if len(args) != len(rec.generic) {
				return false
			}
			b := bindings{}
			for i, gp := range rec.generic {
				b[gp.name] = args[i]
			}
			for _, f := range rec.fields {
				if !tc.isComparable(b.apply(f.typ)) {
					return false
				}
			}
			return true
		}
		if enum := tc.c.syms.lookupEnum(name); enum != nil {
			for _, v := range enum.variants {
				for _, f := range v.fields {
					if !tc.isComparable(f.typ) {
						return false
					}
				}
			}
			return true
		}
		if _, exists := tc.c.syms.interfaces[name]; exists {
			return true
		}
	}
	return false
}

func (tc *typeChecker) basicInfo(t Type) types.BasicInfo {
	if t.IsZero() || isVoidType(t) || t.kind != kindNamed {
		return 0
	}
	gt := tc.goTypeOf(t)
	if gt != nil {
		b, ok := gt.Underlying().(*types.Basic)
		if !ok {
			return 0
		}
		return b.Info()
	}
	if info, ok := tc.constraintBasicInfo(t); ok {
		return info
	}
	return 0
}

func (tc *typeChecker) isNumericType(t Type) bool {
	return tc.basicInfo(t)&types.IsNumeric != 0
}

func numericConversionName(name string) (string, bool) {
	name = canonicalTypeName(name)
	kind, ok := goBasicKinds[name]
	if !ok || name == "bool" || name == "string" {
		return "", false
	}
	return name, types.Typ[kind].Info()&types.IsNumeric != 0
}

func isNumericConversion(name string) bool {
	_, ok := numericConversionName(name)
	return ok
}

func (tc *typeChecker) isStringType(t Type) bool {
	return tc.basicInfo(t)&types.IsString != 0
}

func (tc *typeChecker) isBoolType(t Type) bool {
	return tc.basicInfo(t)&types.IsBoolean != 0
}

func (tc *typeChecker) isOrderedType(t Type) bool {
	return tc.basicInfo(t)&types.IsOrdered != 0
}
