package compiler

import (
	"go/token"
	"go/types"
	"strings"
	"unicode"
	"unicode/utf8"
)

func (tc *typeChecker) goAssignableToTarget(actual Type, targetGo types.Type) bool {
	if isEmptyInterfaceType(targetGo) {
		return true
	}
	if actualGo := tc.goTypeOf(actual); actualGo != nil {
		if types.AssignableTo(actualGo, targetGo) {
			return true
		}
	}
	if iface, ok := targetGo.Underlying().(*types.Interface); ok {
		if ok, _ := tc.gofaImplementsGoInterface(actual, iface); ok {
			return true
		}
		if actual.kind == kindPointer && actual.elem != nil {
			ok, _ := tc.gofaImplementsGoInterface(*actual.elem, iface)
			return ok
		}
		if tc.typeParamSatisfiesGo(actual, iface) {
			return true
		}
		return false
	}
	return false
}

// typeParamSatisfiesGo checks whether a Gofa type parameter's constraint
// guarantees implementing a Go interface (Go method sets, not just the
// constraint declaration name).
func (tc *typeChecker) typeParamSatisfiesGo(actual Type, iface *types.Interface) bool {
	name, args, ok := actual.Instance()
	if !ok || len(args) != 0 {
		return false
	}
	constraint, exists := tc.generics()[name]
	if !exists || constraint.IsZero() {
		return false
	}
	if constraint.IsNamed("comparable") {
		return false
	}
	cg := tc.goTypeOf(constraint)
	if cg == nil {
		return false
	}
	if cgIface, ok := types.Unalias(cg).Underlying().(*types.Interface); ok {
		cgIface.Complete()
		iface.Complete()
		if types.Implements(cgIface, iface) {
			return true
		}
		// An interface constraint covers the target when every target method
		// is present with an identical signature.
		for i := 0; i < iface.NumMethods(); i++ {
			want := iface.Method(i)
			found := false
			for j := 0; j < cgIface.NumMethods(); j++ {
				got := cgIface.Method(j)
				if got.Name() == want.Name() && types.Identical(got.Type(), want.Type()) {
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
	return types.AssignableTo(cg, iface)
}
func (tc *typeChecker) gofaImplementsGoInterface(actual Type, iface *types.Interface) (bool, string) {
	rec, binding := tc.c.recordType(actual)
	if rec == nil {
		return false, ""
	}
	iface.Complete()
	for i := 0; i < iface.NumMethods(); i++ {
		m := iface.Method(i)
		name := m.Name()
		var mf *function
		for _, cand := range []string{name, lowerFirst(name)} {
			if f := tc.c.syms.lookupFunction(rec.name + "." + cand); f != nil && !f.genericMethod() {
				mf = f
				break
			}
		}
		if mf == nil {
			return false, name
		}
		sig, ok := m.Type().(*types.Signature)
		if !ok {
			return false, name
		}
		if sig.Variadic() || len(mf.params) != sig.Params().Len() {
			return false, name
		}
		for j, p := range mf.params {
			pt, err := tc.c.goTypeSubst(binding.apply(p.typ), nil)
			if err != nil {
				return false, name
			}
			if p.mutable {
				pt = types.NewPointer(pt)
			}
			if !types.Identical(pt, sig.Params().At(j).Type()) {
				return false, name
			}
		}
		var result Type
		if mf.explicit {
			result = binding.apply(mf.result)
		} else if r, ok := tc.results[mf]; ok {
			result = binding.apply(r)
		} else {
			result = tc.resultOfCall(mf, mf.pos, binding)
		}
		results := sig.Results()
		wanted := results.Len()
		if mf.throws {
			if wanted == 0 || !goIsErrorType(results.At(wanted-1).Type()) {
				return false, name
			}
			wanted--
			if !result.IsZero() && !isVoidType(result) {
				if wanted != 1 {
					return false, name
				}
				rt, err := tc.c.goTypeSubst(result, nil)
				if err != nil || !types.Identical(rt, results.At(0).Type()) {
					return false, name
				}
			} else if wanted != 0 {
				return false, name
			}
			continue
		}
		if result.IsZero() || isVoidType(result) {
			if wanted != 0 {
				return false, name
			}
			continue
		}
		if wanted != 1 {
			return false, name
		}
		rt, err := tc.c.goTypeSubst(result, nil)
		if err != nil || !types.Identical(rt, results.At(0).Type()) {
			return false, name
		}
	}
	return true, ""
}

func lowerFirst(s string) string {
	if s == "" {
		return s
	}
	r, n := utf8.DecodeRuneInString(s)
	return string(unicode.ToLower(r)) + s[n:]
}

var goBasicKinds = map[string]types.BasicKind{
	"bool":       types.Bool,
	"int":        types.Int,
	"int8":       types.Int8,
	"int16":      types.Int16,
	"int32":      types.Int32,
	"int64":      types.Int64,
	"uint":       types.Uint,
	"uint8":      types.Uint8,
	"uint16":     types.Uint16,
	"uint32":     types.Uint32,
	"uint64":     types.Uint64,
	"uintptr":    types.Uintptr,
	"float32":    types.Float32,
	"float64":    types.Float64,
	"complex64":  types.Complex64,
	"complex128": types.Complex128,
	"string":     types.String,
	"byte":       types.Uint8,
	"rune":       types.Int32,
}

func (tc *typeChecker) goTypeOf(t Type) types.Type {
	if t.origin != nil && t.kind == kindFunc {
		return t.origin
	}
	if t.IsZero() || isVoidType(t) {
		return nil
	}
	switch t.kind {
	case kindNamed:
		if t.name == "error" {
			return types.Universe.Lookup("error").Type()
		}
		if t.name == "any" {
			return types.Universe.Lookup("any").Type()
		}
		if kind, ok := goBasicKinds[t.name]; ok {
			return types.Typ[kind]
		}
		return tc.c.lookupType(t)
	case kindOptional:
		gt, err := tc.c.goTypeSubst(t, nil)
		if err != nil {
			return nil
		}
		return gt
	case kindList:
		if t.elem == nil {
			return nil
		}
		elem := tc.goTypeOf(*t.elem)
		if elem == nil {
			return nil
		}
		return types.NewSlice(elem)
	case kindMap:
		if t.key == nil || t.val == nil {
			return nil
		}
		key := tc.goTypeOf(*t.key)
		val := tc.goTypeOf(*t.val)
		if key == nil || val == nil {
			return nil
		}
		return types.NewMap(key, val)
	case kindChan:
		if t.elem == nil {
			return nil
		}
		elem := tc.goTypeOf(*t.elem)
		if elem == nil {
			return nil
		}
		dir := types.SendRecv
		switch t.dir {
		case chanSend:
			dir = types.SendOnly
		case chanRecv:
			dir = types.RecvOnly
		}
		return types.NewChan(dir, elem)
	case kindFunc:
		vars := make([]*types.Var, len(t.params))
		for i, p := range t.params {
			pt := tc.goTypeOf(p)
			if pt == nil {
				return nil
			}
			vars[i] = types.NewParam(token.NoPos, nil, "", pt)
		}
		results := types.NewTuple()
		if t.result != nil {
			rt := tc.goTypeOf(*t.result)
			if rt == nil {
				return nil
			}
			results = types.NewTuple(types.NewParam(token.NoPos, nil, "", rt))
		}
		return types.NewSignatureType(nil, nil, nil, types.NewTuple(vars...), results, false)
	case kindPointer:
		if gt := tc.c.lookupType(t); gt != nil {
			return gt
		}
		if t.elem == nil {
			return nil
		}
		elem := tc.goTypeOf(*t.elem)
		if elem == nil {
			return nil
		}
		return types.NewPointer(elem)
	}
	return nil
}

func (tc *typeChecker) moneyType(t Type) bool {
	alias, name, ok := strings.Cut(t.name, ".")
	if !ok || name != "Money" {
		return false
	}
	pkg := tc.c.packages[alias]
	r, ok := tc.c.imp.(*resolver)
	return ok && pkg != nil && pkg.Path() == r.stdlibImportPath("money")
}
