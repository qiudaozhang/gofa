package compiler

import (
	"errors"
	"fmt"
	"go/token"
	"go/types"
)

// instantiateGoSignature resolves a generic Go function call, either from
// explicit Gofa type arguments or by inferring them from the call arguments.
// The resulting instantiated signature is attached to the expression so code
// generation does not need to repeat inference.
func (tc *typeChecker) instantiateGoSignature(e *expr, scope *typedScope, fn *types.Signature, name string, prechecked map[int]Type) (*types.Signature, bool) {
	tparams := fn.TypeParams()
	if len(e.types) > 0 {
		if len(e.types) != tparams.Len() {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "wrong type argument count for %s: got %d, want %d", name, len(e.types), tparams.Len())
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
				tc.diags.reportCode(pos, "gofa.semantic-error", "cannot use %s as Go type argument for %s: %v", typ, name, err)
				continue
			}
			targs = append(targs, gt)
		}
		if len(targs) != len(e.types) {
			return nil, false
		}
		return tc.instantiateGoTypeArgs(e, fn, name, targs, nil)
	}
	params := fn.Params()
	nparams := params.Len()
	if fn.Variadic() {
		if len(e.args) < nparams-1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected at least %d arguments for %s", nparams-1, name)
			return nil, false
		}
	} else if len(e.args) != nparams {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected %d arguments for %s", nparams, name)
		return nil, false
	}
	infer := map[*types.TypeParam]Type{}
	inferFrom := map[*types.TypeParam]int{}
	for i, arg := range e.args {
		pattern := goCallParamType(fn, i, e.spread)
		if pattern == nil || !goContainsTypeParam(pattern) || goArgNeedsContext(arg) || !goPatternHasUnbound(pattern, infer) {
			continue
		}
		actual := tc.expr(arg, scope, Type{})
		prechecked[i] = actual
		if actual.IsZero() || isVoidType(actual) {
			continue
		}
		if elem, ok := actual.OptionalElem(); ok && goNilableType(pattern) && goNilableType(tc.goTypeOf(elem)) {
			actual = elem
		}
		tc.inferGoPattern(pattern, actual, infer)
		for tp := range infer {
			if _, ok := inferFrom[tp]; !ok {
				inferFrom[tp] = i
			}
		}
	}
	tc.inferGoCallbackResults(e, scope, fn, infer, prechecked, inferFrom)
	targs := make([]types.Type, 0, tparams.Len())
	missing := false
	for i := 0; i < tparams.Len(); i++ {
		tp := tparams.At(i)
		actual, ok := infer[tp]
		if !ok {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot infer Go type argument %s for %s; provide explicit type arguments", tp.Obj().Name(), name)
			missing = true
			continue
		}
		gt, err := tc.c.goTypeFromGofa(actual)
		if err != nil {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot use inferred %s as Go type argument for %s: %v", actual, name, err)
			missing = true
			continue
		}
		targs = append(targs, gt)
	}
	if missing {
		return nil, false
	}
	return tc.instantiateGoTypeArgs(e, fn, name, targs, inferFrom)
}

func (tc *typeChecker) instantiateGoTypeArgs(e *expr, fn *types.Signature, name string, targs []types.Type, inferFrom map[*types.TypeParam]int) (*types.Signature, bool) {
	inst, err := types.Instantiate(nil, fn, targs, true)
	if err != nil {
		pos := e.pos
		detail := err
		var ae *types.ArgumentError
		if errors.As(err, &ae) {
			detail = ae.Err
			idx := ae.Index
			if len(e.types) > 0 && idx >= 0 && idx < len(e.types) {
				if p := e.types[idx].pos; p.IsValid() {
					pos = p
				}
			} else if idx >= 0 && fn.TypeParams() != nil && idx < fn.TypeParams().Len() {
				tp := fn.TypeParams().At(idx)
				if argIdx, ok := inferFrom[tp]; ok && argIdx >= 0 && argIdx < len(e.args) {
					pos = e.args[argIdx].pos
				}
			}
		}
		tc.diags.reportCode(pos, "gofa.semantic-error", "cannot instantiate Go function %s: %v", name, detail)
		return nil, false
	}
	sig, ok := inst.(*types.Signature)
	if !ok {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot instantiate Go function %s", name)
		return nil, false
	}
	e.goInst = &goInstance{typeArgs: targs, sig: sig}
	return sig, true
}

// inferGoCallbackResults checks lambda arguments whose parameter types are
// already known but whose result determines one or more unbound Go type
// parameters. The lambda body is checked once and cached in prechecked so the
// later argument pass does not report or record the same expression twice.
func (tc *typeChecker) inferGoCallbackResults(e *expr, scope *typedScope, fn *types.Signature, infer map[*types.TypeParam]Type, prechecked map[int]Type, inferFrom map[*types.TypeParam]int) {
	for {
		progress := false
		for i, arg := range e.args {
			if arg == nil || arg.kind != "lambda" {
				continue
			}
			if _, done := prechecked[i]; done {
				continue
			}
			pattern := goCallParamType(fn, i, e.spread)
			if pattern == nil {
				continue
			}
			sig, ok := types.Unalias(pattern).(*types.Signature)
			if !ok || sig.Results().Len() != 1 {
				continue
			}
			resultPattern := sig.Results().At(0).Type()
			if !goPatternHasUnbound(resultPattern, infer) {
				continue
			}
			if sig.Params() == nil {
				continue
			}
			hasUnboundParam := false
			for j := 0; j < sig.Params().Len(); j++ {
				if goPatternHasUnbound(sig.Params().At(j).Type(), infer) {
					hasUnboundParam = true
					break
				}
			}
			if hasUnboundParam {
				continue
			}
			names := lambdaParamNames(arg)
			if len(names) != sig.Params().Len() {
				continue
			}
			params := make([]Type, 0, sig.Params().Len())
			resolved := true
			for j := 0; j < sig.Params().Len(); j++ {
				gt, err := tc.c.goSubstituteTypeParams(sig.Params().At(j).Type(), infer)
				if err != nil {
					resolved = false
					break
				}
				params = append(params, tc.c.convertGoType(gt))
			}
			if !resolved {
				continue
			}
			child := newTypedScope(scope)
			for j, name := range names {
				child.declare(name, callbackInput(Type{origin: sig}, params[j]), false)
			}
			var actual Type
			tc.withLambdaContext(Type{}, false, false, func() {
				actual = tc.expr(arg.right, child, Type{})
			})
			actualFunc := typeFunc(params, Type{})
			if !actual.IsZero() && !isVoidType(actual) {
				actualFunc = typeFunc(params, actual)
				tc.inferGoPattern(resultPattern, actual, infer)
				for tp := range infer {
					if _, ok := inferFrom[tp]; !ok {
						inferFrom[tp] = i
					}
				}
				progress = true
			}
			prechecked[i] = actualFunc
		}
		if !progress {
			return
		}
	}
}

// goSubstituteTypeParams resolves Go type parameters to the Gofa types
// inferred for them, returning Go types ready for convertGoType.
func (c *compiler) goSubstituteTypeParams(t types.Type, infer map[*types.TypeParam]Type) (types.Type, error) {
	if t == nil {
		return nil, nil
	}
	t = types.Unalias(t)
	switch u := t.(type) {
	case *types.Basic:
		return u, nil
	case *types.TypeParam:
		actual, ok := infer[u]
		if !ok || actual.IsZero() {
			return nil, fmt.Errorf("unresolved type parameter %s", u.Obj().Name())
		}
		return c.goTypeFromGofa(actual)
	case *types.Pointer:
		elem, err := c.goSubstituteTypeParams(u.Elem(), infer)
		if err != nil {
			return nil, err
		}
		return types.NewPointer(elem), nil
	case *types.Slice:
		elem, err := c.goSubstituteTypeParams(u.Elem(), infer)
		if err != nil {
			return nil, err
		}
		return types.NewSlice(elem), nil
	case *types.Array:
		elem, err := c.goSubstituteTypeParams(u.Elem(), infer)
		if err != nil {
			return nil, err
		}
		return types.NewArray(elem, u.Len()), nil
	case *types.Map:
		key, err := c.goSubstituteTypeParams(u.Key(), infer)
		if err != nil {
			return nil, err
		}
		val, err := c.goSubstituteTypeParams(u.Elem(), infer)
		if err != nil {
			return nil, err
		}
		return types.NewMap(key, val), nil
	case *types.Chan:
		elem, err := c.goSubstituteTypeParams(u.Elem(), infer)
		if err != nil {
			return nil, err
		}
		return types.NewChan(u.Dir(), elem), nil
	case *types.Signature:
		var params []*types.Var
		if u.Params() != nil {
			params = make([]*types.Var, u.Params().Len())
			for i := range params {
				pt, err := c.goSubstituteTypeParams(u.Params().At(i).Type(), infer)
				if err != nil {
					return nil, err
				}
				params[i] = types.NewParam(token.NoPos, nil, u.Params().At(i).Name(), pt)
			}
		}
		var results []*types.Var
		if u.Results() != nil {
			results = make([]*types.Var, u.Results().Len())
			for i := range results {
				rt, err := c.goSubstituteTypeParams(u.Results().At(i).Type(), infer)
				if err != nil {
					return nil, err
				}
				results[i] = types.NewParam(token.NoPos, nil, u.Results().At(i).Name(), rt)
			}
		}
		return types.NewSignatureType(nil, nil, nil, types.NewTuple(params...), types.NewTuple(results...), u.Variadic()), nil
	case *types.Named:
		if u.TypeArgs() == nil || u.TypeArgs().Len() == 0 {
			return u, nil
		}
		args := make([]types.Type, u.TypeArgs().Len())
		for i := range args {
			arg, err := c.goSubstituteTypeParams(u.TypeArgs().At(i), infer)
			if err != nil {
				return nil, err
			}
			args[i] = arg
		}
		return types.Instantiate(nil, u.Origin(), args, true)
	case *types.Interface, *types.Struct, *types.Tuple, *types.Union:
		return u, nil
	default:
		return t, nil
	}
}

func goCallParamType(fn *types.Signature, i int, spread bool) types.Type {
	params := fn.Params()
	if params == nil || params.Len() == 0 {
		return nil
	}
	if !spread && fn.Variadic() && i >= params.Len()-1 {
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
	case *types.Tuple:
		for i := 0; i < u.Len(); i++ {
			if goPatternHasUnboundSeen(u.At(i).Type(), infer, seen) {
				return true
			}
		}
	case *types.Interface:
		for i := 0; i < u.NumEmbeddeds(); i++ {
			if goPatternHasUnboundSeen(u.EmbeddedType(i), infer, seen) {
				return true
			}
		}
	case *types.Union:
		for i := 0; i < u.Len(); i++ {
			if goPatternHasUnboundSeen(u.Term(i).Type(), infer, seen) {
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
