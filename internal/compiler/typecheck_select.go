package compiler

import (
	"go/types"
	"strings"
)

func (tc *typeChecker) selectorExpr(e *expr, scope *typedScope) Type {
	if tc.c.probe != nil && e.atom == "_gofaProbe" {
		if tc.isPackageExpr(e.base, scope) {
			return Type{}
		}
		base := tc.expr(e.base, scope, Type{})
		if e.safe {
			if elem, ok := base.OptionalElem(); ok {
				base = elem
			}
		}
		if !base.IsZero() && !isVoidType(base) {
			tc.c.probe.receiver = tc.constraintOf(base)
			tc.c.probe.found = true
		}
		return Type{}
	}
	if tc.isPackageExpr(e.base, scope) {
		pkg := e.base.atom
		if tc.c.local[pkg] {
			full := pkg + "." + e.atom
			if f := tc.c.syms.lookupFunction(full); f != nil {
				e.target = f
				return tc.functionValueType(f)
			}
			if d := tc.c.syms.lookupConst(full); d != nil {
				e.constDecl = d
				return tc.ensureConst(d)
			}
			if tc.c.syms.lookupRecord(full) != nil || tc.c.syms.lookupEnum(full) != nil {
				return Type{}
			}
			tc.diags.reportCode(e.pos, "gofa.unknown-name", "unknown symbol %s", full)
			return Type{}
		}
		if p := tc.c.packages[pkg]; p != nil {
			obj := p.Scope().Lookup(e.atom)
			if obj == nil || !obj.Exported() {
				tc.diags.reportCode(e.pos, "gofa.unknown-name", "unknown Go symbol %s.%s", pkg, e.atom)
				return Type{}
			}
			if _, ok := obj.(*types.Var); ok {
				typ, mode := tc.goInput(obj.Type())
				e.goResult = mode
				return typ
			}
			return tc.c.goType(obj.Type())
		}
		return Type{}
	}
	base := tc.expr(e.base, scope, Type{})
	if base.IsZero() || isVoidType(base) {
		return Type{}
	}
	if base.IsOptional() && !e.safe {
		tc.diags.reportCode(e.pos, CodeSemanticError, "optional receiver requires ?. or unwrapping with if let or ?? before accessing %s", e.atom)
		return Type{}
	}
	if e.safe {
		elem, ok := base.OptionalElem()
		if !ok {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "?. requires optional receiver")
			return Type{}
		}
		base = elem
	}
	// A struct method used without a call is a bound method value, e.g.
	// http.HandleFunc("/", app.hello).
	if ownerType := tc.constraintOf(base); !ownerType.IsZero() {
		if rec, b := tc.c.recordType(ownerType); rec != nil {
			if f := tc.c.syms.lookupFunction(rec.name + "." + e.atom); f != nil {
				if f.genericMethod() {
					tc.diags.reportCode(e.namePos, CodeSemanticError, "generic method %s must be called directly", f.name)
					return Type{}
				}
				tc.markMethodImport(rec.name)
				if f.mutable {
					tc.requireMutable(e.base, scope)
				}
				site := e.namePos
				if !site.IsValid() {
					site = e.pos
				}
				tc.c.use(e.atom, MethodSymbol, f.namePos, site, f.public, false)
				e.target = f
				typ := tc.boundFunctionType(f, b)
				e.selectorPlan = &selectorPlan{kind: selectorRecordMethodValue, name: f.goName(), typ: typ}
				return typ
			}
		}
	}
	fieldBound := false
	if rec, _ := tc.c.recordType(base); rec != nil {
		for _, f := range rec.fields {
			if f.name == e.atom {
				site := e.namePos
				if !site.IsValid() {
					site = e.pos
				}
				tc.c.use(f.name, FieldSymbol, f.pos, site, f.public, false)
				fieldBound = true
				break
			}
		}
	}
	if gt := tc.c.lookupType(base); gt != nil {
		obj, _, _ := types.LookupFieldOrMethod(gt, true, nil, e.atom)
		if obj != nil && obj.Exported() {
			typ := tc.c.goType(obj.Type())
			e.selectorPlan = &selectorPlan{kind: selectorGoField, typ: typ}
			if _, ok := obj.(*types.Var); ok && !e.safe {
				typ, mode := tc.goInput(obj.Type())
				e.goResult = mode
				return typ
			}
			if e.safe && !typ.IsOptional() {
				return typeOptional(typ)
			}
			return typ
		}
	}
	if rec, b := tc.c.recordType(base); rec != nil {
		for _, f := range rec.fields {
			if f.name == e.atom {
				if !fieldBound {
					site := e.namePos
					if !site.IsValid() {
						site = e.pos
					}
					tc.c.use(f.name, FieldSymbol, f.pos, site, f.public, false)
				}
				if strings.Contains(rec.name, ".") && !f.public {
					tc.diags.reportCode(e.pos, "gofa.semantic-error", "private field %s", f.name)
					return Type{}
				}
				ft := b.apply(f.typ)
				foreignPkg := ""
				if strings.Contains(rec.name, ".") && f.typ.HasOptional() {
					foreignPkg = strings.SplitN(rec.name, ".", 2)[0]
				}
				e.selectorPlan = &selectorPlan{kind: selectorRecordField, name: f.goName(), typ: ft, declared: f.typ, foreignPkg: foreignPkg}
				if e.safe {
					if ft.IsOptional() {
						return ft
					}
					return typeOptional(ft)
				}
				return ft
			}
		}
	}
	tc.diags.reportCode(e.pos, "gofa.semantic-error", "unknown field %s on %s", e.atom, base)
	return Type{}
}

func (tc *typeChecker) isPackageExpr(e *expr, scope *typedScope) bool {
	return e != nil && e.base == nil && e.args == nil && e.kind == "" &&
		e.left == nil && e.right == nil && !scope.has(e.atom) && tc.c.packages[e.atom] != nil
}

// callableField reports a record or Go struct field whose type is callable
// (a Gofa function value or a Go function type), allowing obj.field(args).
func (tc *typeChecker) callableField(receiver Type, name string) (*selectorPlan, Type, bool) {
	if rec, b := tc.c.recordType(receiver); rec != nil {
		for _, f := range rec.fields {
			if f.name != name {
				continue
			}
			if strings.Contains(rec.name, ".") && !f.public {
				return nil, Type{}, false
			}
			typ := b.apply(f.typ)
			if _, _, ok := typ.Func(); ok {
				return &selectorPlan{kind: selectorRecordField, name: f.goName(), typ: typ}, typ, true
			}
			if _, ok := tc.goCallable(typ); ok {
				return &selectorPlan{kind: selectorRecordField, name: f.goName(), typ: typ}, typ, true
			}
			return nil, Type{}, false
		}
	}
	if gt := tc.c.lookupType(receiver); gt != nil {
		obj, _, _ := types.LookupFieldOrMethod(gt, true, nil, name)
		if field, ok := obj.(*types.Var); ok && field.Exported() {
			typ := tc.c.goType(field.Type())
			if _, ok := tc.goCallable(typ); ok {
				return &selectorPlan{kind: selectorGoField, typ: typ}, typ, true
			}
		}
	}
	return nil, Type{}, false
}

func (tc *typeChecker) methodCall(e *expr, scope *typedScope) Type {
	receiver := tc.expr(e.base, scope, Type{})
	if !e.safe {
		return tc.resolvedMethod(e, scope, receiver)
	}
	elem, ok := receiver.OptionalElem()
	if !ok {
		tc.diags.reportCode(e.pos, CodeSemanticError, "?. requires optional receiver")
		return Type{}
	}
	if e.deferred || e.async || e.raw {
		tc.diags.reportCode(e.pos, CodeSemanticError, "optional method call cannot be deferred, asynchronous or raw")
		return Type{}
	}
	e.safe = false
	result := tc.resolvedMethod(e, scope, elem)
	e.safe = true
	if e.target != nil && e.target.mutable || e.call != nil && e.call.kind == callCollection && (e.atom == "push" || e.atom == "remove") {
		tc.diags.reportCode(e.pos, CodeSemanticError, "optional call requires a non-mutating method")
	}
	if result.kind == kindTuple {
		tc.diags.reportCode(e.pos, CodeSemanticError, "optional call cannot return a tuple")
		return Type{}
	}
	if !tc.usable(result) || result.IsOptional() {
		return result
	}
	return typeOptional(result)
}

// A bound method value uses the defining package just like a direct call.
func (tc *typeChecker) markMethodImport(owner string) {
	if alias, _, ok := strings.Cut(owner, "."); ok {
		tc.c.methodImports[alias] = true
	}
}

func (tc *typeChecker) resolvedMethod(e *expr, scope *typedScope, receiver Type) Type {
	if receiver.IsZero() || isVoidType(receiver) {
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}
	}
	if receiver.IsOptional() {
		tc.diags.reportCode(e.pos, CodeSemanticError, "optional receiver requires if let or ?? before calling %s", e.atom)
		return Type{}
	}
	ownerType := tc.constraintOf(receiver)
	rec, b := tc.c.recordType(ownerType)
	owner := ownerType.String()
	if rec != nil {
		owner = rec.name
	}
	if f := tc.c.syms.lookupFunction(owner + "." + e.atom); f != nil {
		e.target = f
		site := e.namePos
		if !site.IsValid() {
			site = e.pos
		}
		tc.c.use(e.atom, MethodSymbol, f.namePos, site, f.public, false)
		tc.resolveCall(e, callGofaMethod)
		tc.markMethodImport(owner)
		tc.orderNamed(e, f.params)
		if f.mutable {
			tc.requireMutable(e.base, scope)
		}
		if f.genericMethod() {
			if b == nil {
				b = bindings{}
			}
			return tc.callGeneric(e, scope, f, b)
		}
		if len(e.types) > 0 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "not a generic function")
		}
		params := make([]param, len(f.params))
		copy(params, f.params)
		var result Type
		if f.explicit {
			for i := range params {
				params[i].typ = b.apply(params[i].typ)
			}
			result = b.apply(f.result)
		} else {
			for i := range params {
				params[i].typ = b.apply(params[i].typ)
			}
			result = tc.resultOfCall(f, e.pos, b)
		}
		tc.checkFixedArgs(e, scope, params, f.name)
		return tc.finishCall(e, scope, result, f.throws, f.name)
	}
	if fn := tc.c.method(receiver, e.atom); fn != nil {
		tc.resolveCall(e, callGoMethod)
		return tc.callGoSignature(e, scope, fn, receiver.String()+"."+e.atom)
	}
	if plan, typ, ok := tc.callableField(receiver, e.atom); ok {
		if plan.kind == selectorGoField {
			tc.diags.reportCode(e.pos, CodeSemanticError, "optional Go function field %s requires if let or ?? before calling", e.atom)
			return Type{}
		}
		e.selectorPlan = plan
		if sig, ok := tc.goCallable(typ); ok {
			return tc.callGoValue(e, scope, sig, receiver.String()+"."+e.atom)
		}
		if params, result, ok := typ.Func(); ok {
			return tc.callFunctionValue(e, scope, params, result)
		}
	}
	if result, ok := tc.collectionCall(e, scope, receiver); ok {
		if e.throws {
			tc.resolveCall(e, callCollection)
			tc.planCollectionArgs(e, receiver)
			return tc.finishCall(e, scope, result, true, e.atom)
		}
		if e.handler != "" {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "invalid collection call")
			return Type{}
		}
		call := tc.resolveCall(e, callCollection)
		if !isVoidType(result) {
			call.result = result
		}
		call.throws = false
		tc.planCollectionArgs(e, receiver)
		return result
	}
	tc.diags.reportCode(e.pos, "gofa.semantic-error", "unknown method %s on %s", e.atom, receiver)
	for _, a := range e.args {
		tc.expr(a, scope, Type{})
	}
	return Type{}
}
