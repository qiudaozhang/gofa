package compiler

import "go/types"

// instantiateGoSignature resolves a generic Go function call, either from
// explicit Gofa type arguments or by inferring them from the call arguments.
// The resulting instantiated signature is attached to the expression so code
// generation does not need to repeat inference.
func (tc *typeChecker) instantiateGoSignature(e *expr, scope *typedScope, fn *types.Signature, name string, prechecked map[int]Type) (*types.Signature, bool) {
	tparams := fn.TypeParams()
	if len(e.types) > 0 {
		if len(e.types) != tparams.Len() {
			tc.diags.reportCode(e.pos, "E0103", "wrong type argument count for %s: got %d, want %d", name, len(e.types), tparams.Len())
			return nil, false
		}
		seen := map[string]bool{}
		targs := make([]types.Type, 0, len(e.types))
		for _, typ := range e.types {
			tc.validateTypeSeen(typ, e.pos, seen)
			pos := typ.pos
			if pos.Line == 0 {
				pos = e.pos
			}
			gt, err := tc.c.goTypeFromGofa(typ)
			if err != nil {
				tc.diags.reportCode(pos, "E0103", "cannot use %s as Go type argument for %s: %v", typ, name, err)
				continue
			}
			targs = append(targs, gt)
		}
		if len(targs) != len(e.types) {
			return nil, false
		}
		return tc.instantiateGoTypeArgs(e, fn, name, targs)
	}
	params := fn.Params()
	nparams := params.Len()
	if fn.Variadic() {
		if len(e.args) < nparams-1 {
			tc.diags.reportCode(e.pos, "E0103", "expected at least %d arguments for %s", nparams-1, name)
			return nil, false
		}
	} else if len(e.args) != nparams {
		tc.diags.reportCode(e.pos, "E0103", "expected %d arguments for %s", nparams, name)
		return nil, false
	}
	infer := map[*types.TypeParam]Type{}
	for i, arg := range e.args {
		pattern := goCallParamType(fn, i)
		if pattern == nil || !goContainsTypeParam(pattern) || goArgNeedsContext(arg) || !goPatternHasUnbound(pattern, infer) {
			continue
		}
		actual := tc.expr(arg, scope, Type{})
		prechecked[i] = actual
		if actual.IsZero() || isVoidType(actual) {
			continue
		}
		tc.inferGoPattern(pattern, actual, infer)
	}
	targs := make([]types.Type, 0, tparams.Len())
	missing := false
	for i := 0; i < tparams.Len(); i++ {
		tp := tparams.At(i)
		actual, ok := infer[tp]
		if !ok {
			tc.diags.reportCode(e.pos, "E0103", "cannot infer Go type argument %s for %s; provide explicit type arguments", tp.Obj().Name(), name)
			missing = true
			continue
		}
		gt, err := tc.c.goTypeFromGofa(actual)
		if err != nil {
			tc.diags.reportCode(e.pos, "E0103", "cannot use inferred %s as Go type argument for %s: %v", actual, name, err)
			missing = true
			continue
		}
		targs = append(targs, gt)
	}
	if missing {
		return nil, false
	}
	return tc.instantiateGoTypeArgs(e, fn, name, targs)
}

func (tc *typeChecker) instantiateGoTypeArgs(e *expr, fn *types.Signature, name string, targs []types.Type) (*types.Signature, bool) {
	inst, err := types.Instantiate(nil, fn, targs, true)
	if err != nil {
		tc.diags.reportCode(e.pos, "E0103", "cannot instantiate Go function %s: %v", name, err)
		return nil, false
	}
	sig, ok := inst.(*types.Signature)
	if !ok {
		tc.diags.reportCode(e.pos, "E0103", "cannot instantiate Go function %s", name)
		return nil, false
	}
	e.goInst = &goInstance{typeArgs: targs, sig: sig}
	return sig, true
}

func goCallParamType(fn *types.Signature, i int) types.Type {
	params := fn.Params()
	if params == nil || params.Len() == 0 {
		return nil
	}
	if fn.Variadic() && i >= params.Len()-1 {
		last := params.At(params.Len() - 1).Type()
		if slice, ok := types.Unalias(last).Underlying().(*types.Slice); ok {
			return slice.Elem()
		}
		return last
	}
	if i < params.Len() {
		return params.At(i).Type()
	}
	return nil
}

func goArgNeedsContext(e *expr) bool {
	if e == nil {
		return false
	}
	if isNilExpr(e) {
		return true
	}
	switch e.kind {
	case "lambda":
		return true
	case "list", "map":
		return len(e.args) == 0
	}
	return false
}

func goContainsTypeParam(t types.Type) bool {
	return goContainsTypeParamSeen(t, map[types.Type]bool{})
}

func goContainsTypeParamSeen(t types.Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.(type) {
	case *types.TypeParam:
		return true
	case *types.Pointer:
		return goContainsTypeParamSeen(u.Elem(), seen)
	case *types.Slice:
		return goContainsTypeParamSeen(u.Elem(), seen)
	case *types.Array:
		return goContainsTypeParamSeen(u.Elem(), seen)
	case *types.Map:
		return goContainsTypeParamSeen(u.Key(), seen) || goContainsTypeParamSeen(u.Elem(), seen)
	case *types.Chan:
		return goContainsTypeParamSeen(u.Elem(), seen)
	case *types.Signature:
		if u.Params() != nil {
			for i := 0; i < u.Params().Len(); i++ {
				if goContainsTypeParamSeen(u.Params().At(i).Type(), seen) {
					return true
				}
			}
		}
		if u.Results() != nil {
			for i := 0; i < u.Results().Len(); i++ {
				if goContainsTypeParamSeen(u.Results().At(i).Type(), seen) {
					return true
				}
			}
		}
	case *types.Named:
		args := u.TypeArgs()
		for i := 0; i < args.Len(); i++ {
			if goContainsTypeParamSeen(args.At(i), seen) {
				return true
			}
		}
	case *types.Struct:
		for i := 0; i < u.NumFields(); i++ {
			if goContainsTypeParamSeen(u.Field(i).Type(), seen) {
				return true
			}
		}
	case *types.Tuple:
		for i := 0; i < u.Len(); i++ {
			if goContainsTypeParamSeen(u.At(i).Type(), seen) {
				return true
			}
		}
	case *types.Union:
		for i := 0; i < u.Len(); i++ {
			if goContainsTypeParamSeen(u.Term(i).Type(), seen) {
				return true
			}
		}
	}
	return false
}

func goPatternHasUnbound(t types.Type, infer map[*types.TypeParam]Type) bool {
	return goPatternHasUnboundSeen(t, infer, map[types.Type]bool{})
}

func goPatternHasUnboundSeen(t types.Type, infer map[*types.TypeParam]Type, seen map[types.Type]bool) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	if seen[t] {
		return false
	}
	seen[t] = true
	switch u := t.(type) {
	case *types.TypeParam:
		_, bound := infer[u]
		return !bound
	case *types.Pointer:
		return goPatternHasUnboundSeen(u.Elem(), infer, seen)
	case *types.Slice:
		return goPatternHasUnboundSeen(u.Elem(), infer, seen)
	case *types.Array:
		return goPatternHasUnboundSeen(u.Elem(), infer, seen)
	case *types.Map:
		return goPatternHasUnboundSeen(u.Key(), infer, seen) || goPatternHasUnboundSeen(u.Elem(), infer, seen)
	case *types.Chan:
		return goPatternHasUnboundSeen(u.Elem(), infer, seen)
	case *types.Signature:
		if u.Params() != nil {
			for i := 0; i < u.Params().Len(); i++ {
				if goPatternHasUnboundSeen(u.Params().At(i).Type(), infer, seen) {
					return true
				}
			}
		}
		if u.Results() != nil {
			for i := 0; i < u.Results().Len(); i++ {
				if goPatternHasUnboundSeen(u.Results().At(i).Type(), infer, seen) {
					return true
				}
			}
		}
	case *types.Named:
		args := u.TypeArgs()
		for i := 0; i < args.Len(); i++ {
			if goPatternHasUnboundSeen(args.At(i), infer, seen) {
				return true
			}
		}
	}
	return false
}

func (tc *typeChecker) inferGoPattern(pattern types.Type, actual Type, infer map[*types.TypeParam]Type) {
	if pattern == nil || actual.IsZero() || isVoidType(actual) {
		return
	}
	pattern = types.Unalias(pattern)
	switch p := pattern.(type) {
	case *types.TypeParam:
		if _, bound := infer[p]; !bound {
			infer[p] = actual
		}
		tc.inferGoConstraint(p.Constraint(), actual, infer, map[types.Type]bool{})
	case *types.Pointer:
		if actual.kind == kindPointer && actual.elem != nil {
			tc.inferGoPattern(p.Elem(), *actual.elem, infer)
		}
	case *types.Slice:
		if elem, ok := actual.ListElem(); ok {
			tc.inferGoPattern(p.Elem(), elem, infer)
		}
	case *types.Map:
		if key, val, ok := actual.MapKeyVal(); ok {
			tc.inferGoPattern(p.Key(), key, infer)
			tc.inferGoPattern(p.Elem(), val, infer)
		}
	case *types.Chan:
		if _, elem, ok := actual.ChanInfo(); ok {
			tc.inferGoPattern(p.Elem(), elem, infer)
		}
	case *types.Named:
		if p.TypeArgs().Len() == 0 {
			return
		}
		name := p.Obj().Name()
		if p.Obj().Pkg() != nil {
			name = tc.c.qualifier(p.Obj().Pkg()) + "." + name
		}
		aname, aargs, ok := actual.Instance()
		if !ok || aname != name || len(aargs) != p.TypeArgs().Len() {
			return
		}
		for i, arg := range aargs {
			tc.inferGoPattern(p.TypeArgs().At(i), arg, infer)
		}
	case *types.Signature:
		params, result, ok := actual.Func()
		if !ok || len(params) != p.Params().Len() {
			return
		}
		for i, arg := range params {
			tc.inferGoPattern(p.Params().At(i).Type(), arg, infer)
		}
		if p.Results().Len() == 1 && !result.IsZero() {
			tc.inferGoPattern(p.Results().At(0).Type(), result, infer)
		}
	}
}

func (tc *typeChecker) inferGoConstraint(constraint types.Type, actual Type, infer map[*types.TypeParam]Type, seen map[types.Type]bool) {
	if constraint == nil || actual.IsZero() || isVoidType(actual) {
		return
	}
	if seen[constraint] {
		return
	}
	seen[constraint] = true
	constraint = types.Unalias(constraint)
	switch u := constraint.(type) {
	case *types.Interface:
		for i := 0; i < u.NumEmbeddeds(); i++ {
			tc.inferGoConstraint(u.EmbeddedType(i), actual, infer, seen)
		}
	case *types.Union:
		for i := 0; i < u.Len(); i++ {
			term := u.Term(i).Type()
			if goContainsTypeParam(term) {
				tc.inferGoPattern(term, actual, infer)
			}
		}
	case *types.Named:
		if iface, ok := u.Underlying().(*types.Interface); ok {
			tc.inferGoConstraint(iface, actual, infer, seen)
		} else if goContainsTypeParam(u) {
			tc.inferGoPattern(u, actual, infer)
		}
	case *types.TypeParam:
		tc.inferGoConstraint(u.Constraint(), actual, infer, seen)
	default:
		if goContainsTypeParam(constraint) {
			tc.inferGoPattern(constraint, actual, infer)
		}
	}
}
