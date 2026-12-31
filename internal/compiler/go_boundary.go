package compiler

import "go/types"

// singleGoErrorIsStatement reports whether a Go function whose only result is
// error is being used where Gofa's throws convention applies. In other value
// contexts the call yields error?, while
// db.Close() keeps its statement-style propagation.
func (tc *typeChecker) singleGoErrorIsStatement(e *expr) bool {
	return e.handler != "" || e.deferred || e.async || e == tc.discardCall || e == tc.statementCall
}

func (tc *typeChecker) callGoValue(e *expr, scope *typedScope, fn *types.Signature, name string) Type {
	tc.resolveCall(e, callGoValue)
	return tc.callGoSignature(e, scope, fn, name)
}

func (tc *typeChecker) callGoSignature(e *expr, scope *typedScope, fn *types.Signature, name string) Type {
	prechecked := map[int]Type{}
	if tparams := fn.TypeParams(); tparams != nil && tparams.Len() > 0 {
		inst, ok := tc.instantiateGoSignature(e, scope, fn, name, prechecked)
		if !ok {
			for i, a := range e.args {
				if _, checked := prechecked[i]; !checked {
					tc.expr(a, scope, Type{})
				}
			}
			return Type{}
		}
		fn = inst
	} else if len(e.types) > 0 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "not a generic function")
	}
	e.call.goSig = fn
	tc.checkGoArgs(e, scope, fn, name, prechecked)
	return tc.finishGoCall(e, scope, fn.Results(), name)
}

// Only a trailing built-in error (including aliases) is an error channel.
// A single error in a value context remains ordinary data. Raw calls keep
// every slot, including data returned alongside a non-nil error.
func (tc *typeChecker) finishGoCall(e *expr, scope *typedScope, res *types.Tuple, name string) Type {
	count := res.Len()
	tailError := count > 0 && goIsErrorType(res.At(count-1).Type())
	if e.raw && (!tailError || count < 2) {
		tc.diags.reportCode(e.pos, CodeSemanticError, "raw requires matching Go results ending in error")
		return Type{}
	}
	// Matching the full Go result list explicitly consumes the error slot.
	// A catch block always handles the error, leaving only success values.
	keepError := e.raw
	if tailError && count > 1 && e.bindingCount > 1 && e.handler == "" && !e.raw {
		switch e.bindingCount {
		case count:
			keepError = true
		case count - 1:
			// Bind only the success results and propagate the error.
		default:
			tc.diags.reportCode(e.pos, CodeSemanticError, "wrong number of bindings for %s: got %d, want %d or %d including error", name, e.bindingCount, count-1, count)
			return Type{}
		}
	}
	throws := tailError && !keepError && (count > 1 || tc.singleGoErrorIsStatement(e))
	if throws {
		count--
	}
	var result Type
	switch count {
	case 0:
	case 1:
		result, e.call.resultMode = tc.goInput(res.At(0).Type())
		if elem, ok := result.OptionalElem(); ok && tc.nonNilGoCall(e) {
			result, e.call.resultMode = elem, goDirect
		}
	default:
		if e != tc.tupleCall && e != tc.statementCall && e != tc.discardCall && !e.deferred && !e.async {
			tc.diags.reportCode(e.pos, CodeSemanticError, "multiple value results require destructuring: %s", name)
			return Type{}
		}
		elems := make([]Type, count)
		for i := range elems {
			typ, mode := tc.goInput(res.At(i).Type())
			elems[i] = typ
			if mode != goDirect {
				if e.call.tupleModes == nil {
					e.call.tupleModes = make([]goResultMode, count)
				}
				e.call.tupleModes[i] = mode
			}
		}
		result = typeTuple(elems)
	}
	return tc.finishCall(e, scope, result, throws, name)
}

// goConversionTarget accepts Go named types over basic kinds that Gofa can
// explicitly convert between. Struct/interface conversions stay out of scope.
func goConversionTarget(t types.Type) bool {
	if t == nil {
		return false
	}
	basic, ok := types.Unalias(t).Underlying().(*types.Basic)
	if !ok {
		return false
	}
	info := basic.Info()
	return info&(types.IsNumeric|types.IsString|types.IsBoolean) != 0
}

func (tc *typeChecker) callGoConversion(e *expr, scope *typedScope, target types.Type, name string) Type {
	tc.resolveCall(e, callGoConversion)
	if len(e.types) > 0 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "not a generic function")
	}
	if len(e.args) != 1 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for %s", name)
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}
	}
	expected := tc.c.convertGoType(target)
	tc.planCallArg(e, 0, expected, argValue)
	actual := tc.expr(e.args[0], scope, expected)
	if isVoidType(actual) {
		tc.diags.reportCode(e.args[0].pos, "gofa.semantic-error", "expression has no value")
		return tc.finishCall(e, scope, Type{}, false, name)
	}
	if !actual.IsZero() {
		actualGo := tc.goTypeOf(actual)
		if actualGo == nil || !types.ConvertibleTo(actualGo, target) {
			tc.diags.reportCode(e.args[0].pos, "gofa.semantic-error", "cannot convert %s to %s", actual, expected)
		}
	}
	result := tc.c.goType(target)
	return tc.finishCall(e, scope, result, false, name)
}

func isEmptyInterfaceType(t types.Type) bool {
	if t == nil {
		return false
	}
	iface, ok := t.Underlying().(*types.Interface)
	return ok && iface.Empty()
}

func goNilableType(t types.Type) bool {
	if t == nil {
		return false
	}
	switch u := t.Underlying().(type) {
	case *types.Pointer, *types.Interface, *types.Slice, *types.Map, *types.Chan, *types.Signature:
		return true
	case *types.Basic:
		return u.Kind() == types.UnsafePointer
	}
	return false
}

// goInput classifies a Go value at the point it enters Gofa, independently
// of the expected type. The payload retains the original Go identity.
func (tc *typeChecker) goInput(t types.Type) (Type, goResultMode) {
	typ := tc.c.goType(t)
	if goNilableType(t) && !typ.IsOptional() {
		return typeOptional(typ), goLiftNil
	}
	return typ, goDirect
}

// Only lambdas at a Go boundary need a native signature and optional locals.
func callbackInput(fn, t Type) Type {
	if fn.origin != nil && !t.IsOptional() && goNilableType(t.origin) {
		return typeOptional(t)
	}
	return t
}

func (tc *typeChecker) checkGoArgs(e *expr, scope *typedScope, fn *types.Signature, name string, prechecked map[int]Type) {
	if fn == nil {
		return
	}
	params := fn.Params()
	nparams := params.Len()
	variadic := fn.Variadic()
	if e.spread {
		if !variadic || len(e.args) != nparams {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "spread requires one list after the fixed arguments of a variadic Go call")
			return
		}
		// Check the final argument against the whole slice, not its element.
		variadic = false
	}
	if variadic {
		if len(e.args) < nparams-1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected at least %d arguments for %s", nparams-1, name)
		}
	} else if len(e.args) != nparams {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected %d arguments for %s", nparams, name)
	}
	for i, a := range e.args {
		targetGo := goCallParamType(fn, i, e.spread)
		if targetGo == nil {
			tc.expr(a, scope, Type{})
			continue
		}
		if a.mutable {
			tc.planCallArg(e, i, Type{}, argPointer)
			tc.requireMutable(a, scope)
			actual, ok := prechecked[i]
			if !ok {
				actual = tc.expr(a, scope, Type{})
			}
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			if isEmptyInterfaceType(targetGo) {
				continue
			}
			if !tc.goAssignableToTarget(typePointer(actual), targetGo) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot use *%s as %s in argument to %s", actual, tc.c.convertGoType(targetGo), name)
			}
			continue
		}
		if isNilExpr(a) {
			if goNilableType(targetGo) {
				tc.planCallArg(e, i, Type{}, argNil)
				continue
			}
			if tc.c.isLocalOptionNamed(targetGo) {
				tc.planCallArg(e, i, tc.c.convertGoType(targetGo), argValue)
				continue
			}
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot use nil as %s in argument to %s", tc.c.convertGoType(targetGo), name)
			continue
		}
		expected := tc.c.convertGoType(targetGo)
		if sig, ok := targetGo.Underlying().(*types.Signature); ok && a.kind == "lambda" {
			expected = tc.c.goType(sig)
		}
		if isEmptyInterfaceType(targetGo) {
			expected = typeBasic("any")
			tc.planCallArg(e, i, Type{}, argValue)
		} else {
			tc.planCallArg(e, i, expected, argValue)
		}
		actual, ok := prechecked[i]
		if !ok {
			context := expected
			if goNilableType(targetGo) && (a.kind == "if" || a.kind == "match") {
				context = typeOptional(expected)
			}
			actual = tc.expr(a, scope, context)
		}
		if actual.IsZero() || isVoidType(actual) {
			if isVoidType(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
			}
			continue
		}
		if elem, optional := actual.OptionalElem(); optional && goNilableType(targetGo) && tc.goAssignableToTarget(elem, targetGo) {
			tc.planCallArg(e, i, expected, argOptional)
			continue
		}
		if sig, ok := targetGo.Underlying().(*types.Signature); ok && a.kind != "lambda" && actual.kind == kindFunc && actual.origin == nil && len(actual.params) == sig.Params().Len() {
			for j, param := range actual.params {
				if goNilableType(sig.Params().At(j).Type()) && !param.IsOptional() {
					tc.diags.reportCode(a.pos, CodeSemanticError, "Go callback parameter %d must be optional", j+1)
					break
				}
			}
		}
		if !tc.goAssignableToTarget(actual, targetGo) {
			if a.kind != "lambda" && tc.adaptGoFunction(a, actual, expected, targetGo) {
				continue
			}
			if sameBasicRepresentation(tc.goTypeOf(actual), targetGo) {
				tc.planCallArg(e, i, expected, argConvert)
				continue
			}
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot use %s as %s in argument to %s", actual, expected, name)
		}
	}
}

// goCallee uses the resolved target. Single, tuple and raw calls share
// receiver capture, argument conversions and generic instantiation.
func (g *lowerer) goCallee(e *expr) irExpr {
	switch e.call.kind {
	case callGoFunc, callGoConversion:
		name := e.base.atom + "." + e.atom
		if e.goInst != nil {
			return irName{name + g.renderGoTypeArgs(e.goInst.typeArgs)}
		}
		return qualifiedIRName(name)
	case callGoValue:
		if g.isPackage(e) {
			return qualifiedIRName(e.base.atom + "." + e.atom)
		}
		return g.functionCallee(e)
	case callGoMethod:
		return irSel(g.eval(e.base).code, e.atom)
	default:
		fail(e.pos, "missing Go call resolution")
		return nil
	}
}

// x must be a stable slot. Compare the original static Go value to nil
// before any interface conversion, preserving Go's typed-nil semantics.
func goOption(x irExpr, target Type) value {
	return value{irComposite{typ: target.String(), fields: []irField{
		{key: "item", value: x},
		{key: "ok", value: irBinary{op: "!=", x: x, y: irLit{"nil"}}},
	}}, target}
}

func (g *lowerer) optionalArgument(v value, target Type) value {
	src := g.snapshot(v.code)
	dst := g.temp()
	g.emit(irVar{name: dst, typ: target.String()})
	g.emit(irIf{cond: irSel(src, "ok"), body: []irStmt{
		irOne("=", irIdent(dst), irSel(src, "item")),
	}})
	return value{irIdent(dst), target}
}

// Only cross a named/basic boundary automatically when the representation
// is identical. Changes of width, signedness or distinct domain types
// require an explicit conversion.
func sameBasicRepresentation(from, to types.Type) bool {
	if from == nil || to == nil {
		return false
	}
	_, srcNamed := types.Unalias(from).(*types.Named)
	_, dstNamed := types.Unalias(to).(*types.Named)
	_, basic := from.Underlying().(*types.Basic)
	return srcNamed != dstNamed && basic && types.Identical(from.Underlying(), to.Underlying())
}

type goResultMode uint8

const (
	goDirect goResultMode = iota
	goLiftNil
	goConvertBasic
	goPresent
	goCheckPayload
)

func (tc *typeChecker) resultMode(actual, want Type) goResultMode {
	if actual.IsZero() || isVoidType(actual) || want.IsZero() || actual.IsOptional() {
		return goDirect
	}
	if elem, optional := want.OptionalElem(); optional && tc.assignable(actual, elem) {
		return goPresent
	}
	if actual.origin != nil && want.kind == kindNamed && sameBasicRepresentation(actual.origin, tc.goTypeOf(want)) {
		return goConvertBasic
	}
	return goDirect
}

func (tc *typeChecker) adaptGoResult(e *expr, actual, want Type) Type {
	if want.IsZero() || actual.IsZero() || isVoidType(actual) {
		return actual
	}
	if actual.kind == kindTuple && want.kind == kindTuple && e.call != nil && e.call.goSig != nil && len(actual.args) == len(want.args) {
		// Apply contextual conversions only after handling the trailing error.
		modes := make([]goResultMode, len(actual.args))
		for i, src := range actual.args {
			dst := want.args[i]
			modes[i] = tc.resultMode(src, dst)
			if e.call.tupleModes != nil && e.call.tupleModes[i] == goLiftNil && tc.assignable(src, dst) {
				modes[i] = goLiftNil
			}
			if modes[i] == goDirect && !tc.assignable(src, dst) {
				return actual
			}
		}
		e.call.tupleModes = modes
		return want
	}
	if !e.mutable && actual.IsNamed("int") && want.IsNamed("int64") {
		e.widenInt = true
		return want
	}
	mode := tc.resultMode(actual, want)
	// Ordinary T -> T? promotion is already handled by expected().
	if mode == goConvertBasic {
		e.goResult = mode
		return want
	}
	return actual
}

func (g *lowerer) liftGoNil(code irExpr, target Type) value {
	x := g.snapshot(code)
	tmp := g.temp()
	g.emit(irOne(":=", irIdent(tmp), goOption(x, target).code))
	return value{irIdent(tmp), target}
}

// Match resolved Go identities, never source aliases or function values.
// These contracts apply only to normal returns after error propagation.
func (tc *typeChecker) nonNilGoCall(e *expr) bool {
	if e.raw || e.keepOptional || e.handler != "" {
		return false
	}
	switch e.call.kind {
	case callGoFunc:
		pkg := tc.c.packages[e.base.atom]
		if pkg == nil {
			return false
		}
		switch pkg.Path() + "." + e.atom {
		case "fmt.Errorf", "strings.Split", "strings.SplitAfter", "io.ReadAll",
			"database/sql.Open", "context.Background", "context.TODO",
			"net/http/httptest.NewServer", "net/http/httptest.NewTLSServer",
			"github.com/redis/go-redis/v9.ParseURL", "github.com/redis/go-redis/v9.NewClient",
			"net/http.Get", "net/http.Post", "net/http.PostForm",
			"net/http/httptest.NewRequest", "net/http/httptest.NewRecorder":
			return true
		}
	case callGoMethod:
		recv := e.call.goSig.Recv()
		if recv == nil {
			return false
		}
		t := types.Unalias(recv.Type())
		if ptr, ok := t.(*types.Pointer); ok {
			t = types.Unalias(ptr.Elem())
		}
		named, ok := t.(*types.Named)
		if !ok || named.Obj().Pkg() == nil {
			return false
		}
		switch named.Obj().Pkg().Path() + "." + named.Obj().Name() {
		case "database/sql.DB", "database/sql.Conn", "database/sql.Tx", "database/sql.Stmt":
			switch e.atom {
			case "QueryRow", "QueryRowContext", "Query", "QueryContext", "Exec", "ExecContext":
				return true
			}
		case "net/http/httptest.ResponseRecorder":
			return e.atom == "Header"
		case "net/http.Client":
			switch e.atom {
			case "Get", "Post", "PostForm", "Do":
				return true
			}
		case "github.com/redis/go-redis/v9.cmdable":
			switch e.atom {
			case "Get", "Set", "SetNX", "Del", "Keys", "TTL", "Ping":
				return true
			}
		}
	}
	return false
}
