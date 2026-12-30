package compiler

import (
	"fmt"
	"go/types"
	"strings"
)

// goAdapter describes a generated Go struct that turns a Gofa function value
// into a single-method Go interface implementation.
type goAdapter struct {
	name          string
	methodName    string
	methodParams  []string
	methodResults []string
	fnParams      []string
	fnResult      string
	fnThrows      bool
	fnType        Type
	interfaceType Type
	liftParams    []bool
	unwrapResult  bool
	direct        bool
}

func isSimpleIdentifier(e *expr) bool {
	return e != nil && e.kind == "" && e.base == nil && e.args == nil && e.left == nil && e.right == nil && e.atom != ""
}

func goIsErrorType(t types.Type) bool {
	return t != nil && types.Identical(types.Unalias(t), types.Universe.Lookup("error").Type())
}

func (tc *typeChecker) goInterfaceValue(want Type) (*types.Interface, bool) {
	gt := tc.goTypeOf(want)
	if gt == nil {
		return nil, false
	}
	iface, ok := types.Unalias(gt).Underlying().(*types.Interface)
	if !ok {
		return nil, false
	}
	iface.Complete()
	return iface, true
}

// tryAdaptGoInterface recognizes a function value or lambda passed where a
// single-method Go interface is expected and records a callback adapter.
func (tc *typeChecker) tryAdaptGoInterface(e *expr, scope *typedScope, want Type) (Type, bool) {
	if e == nil || want.IsZero() || !tc.isGoInterfaceType(want) || tc.isGofaInterfaceType(want) {
		return Type{}, false
	}
	iface, ok := tc.goInterfaceValue(want)
	if !ok || iface.Empty() {
		return Type{}, false
	}
	candidate := false
	isLambda := e.kind == "lambda"
	var actual Type
	var f *function
	if isLambda {
		candidate = true
	} else if isSimpleIdentifier(e) {
		if b, exists := scope.lookup(e.atom); exists {
			if _, _, ok := b.typ.Func(); ok {
				actual = b.typ
				candidate = true
			}
		} else if fn := tc.c.syms.lookupFunction(e.atom); fn != nil {
			f = fn
			e.target = fn
			candidate = true
			if len(fn.generic) == 0 {
				actual = tc.functionValueType(fn)
			}
		}
	}
	if !candidate {
		return Type{}, false
	}
	reject := func(format string, args ...any) (Type, bool) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", format, args...)
		return Type{}, true
	}
	if !iface.IsMethodSet() {
		return reject("cannot use function as %s: interface has type constraints, not callable methods", want)
	}
	if iface.NumMethods() != 1 {
		return reject("cannot use function as %s: interface has %d methods; callback adaptation requires exactly one", want, iface.NumMethods())
	}
	method := iface.Method(0)
	if !method.Exported() {
		return reject("cannot use function as %s: interface method %s is unexported", want, method.Name())
	}
	sig, ok := method.Type().(*types.Signature)
	if !ok {
		return reject("cannot use function as %s: invalid interface method %s", want, method.Name())
	}
	if sig.Variadic() {
		return reject("cannot use function as %s: variadic interface method %s is not supported", want, method.Name())
	}
	if f != nil && len(f.generic) > 0 {
		return reject("cannot use generic function %s as %s without instantiation", f.name, want)
	}
	paramGo := make([]types.Type, sig.Params().Len())
	paramTypes := make([]Type, sig.Params().Len())
	methodParams := make([]string, sig.Params().Len())
	for i := range paramGo {
		paramGo[i] = sig.Params().At(i).Type()
		paramTypes[i] = tc.c.convertGoType(paramGo[i])
		methodParams[i] = tc.c.convertGoType(paramGo[i]).String()
	}
	resultGo := make([]types.Type, sig.Results().Len())
	methodResults := make([]string, sig.Results().Len())
	for i := range resultGo {
		resultGo[i] = sig.Results().At(i).Type()
		methodResults[i] = tc.c.convertGoType(resultGo[i]).String()
	}
	if isLambda {
		if len(resultGo) == 2 && goIsErrorType(resultGo[1]) {
			return reject("cannot use lambda as %s: method %s returns (T, error); use a named throws function", want, method.Name())
		}
		if len(resultGo) > 1 {
			return reject("cannot use lambda as %s: method %s returns %d values", want, method.Name(), len(resultGo))
		}
		var result Type
		if len(resultGo) == 1 {
			result = tc.c.convertGoType(resultGo[0])
		}
		fnType := typeFunc(paramTypes, result)
		fnType.origin = sig
		actual := tc.lambdaExpr(e, scope, fnType)
		if actual.IsZero() {
			return Type{}, true
		}
		fnParams := make([]string, len(paramTypes))
		for i, p := range paramTypes {
			fnParams[i] = p.String()
		}
		fnResult := ""
		if !result.IsZero() {
			fnResult = result.String()
		}
		e.goAdapter = &goAdapter{
			methodName: method.Name(), methodParams: methodParams, methodResults: methodResults,
			fnParams: fnParams, fnResult: fnResult, fnType: fnType, interfaceType: want,
		}
		return want, true
	}
	actualName := actual.String()
	params, result, ok := actual.Func()
	if !ok {
		return Type{}, false
	}
	if len(params) != len(paramGo) {
		return reject("cannot use %s as %s: callback expects %d parameters, interface method %s has %d", actualName, want, len(params), method.Name(), len(paramGo))
	}
	lift := make([]bool, len(params))
	for i := range params {
		param := params[i]
		if goNilableType(paramGo[i]) && !param.IsOptional() && actual.origin == nil {
			return reject("Go callback parameter %d of %s must be optional", i+1, method.Name())
		}
		if elem, ok := param.OptionalElem(); ok && goNilableType(paramGo[i]) {
			param = elem
			lift[i] = true
		}
		actualGo := tc.goTypeOf(param)
		if actualGo == nil || !types.AssignableTo(paramGo[i], actualGo) {
			return reject("cannot use %s as %s: parameter %d of %s cannot accept %s", actualName, want, i+1, method.Name(), tc.c.convertGoType(paramGo[i]))
		}
	}
	nativeResult := result
	unwrap := false
	if elem, ok := result.OptionalElem(); ok && len(resultGo) > 0 && goNilableType(resultGo[0]) {
		nativeResult = elem
		unwrap = true
	}
	throws := f != nil && f.throws
	fnResult := ""
	switch n := len(resultGo); {
	case n == 0:
		if throws || !result.IsZero() {
			return reject("cannot use %s as %s: method %s has no result", actualName, want, method.Name())
		}
	case n == 1 && goIsErrorType(resultGo[0]) && throws:
		if !result.IsZero() {
			return reject("cannot use %s as %s: method %s returns only error but callback has a result", actualName, want, method.Name())
		}
	case n == 1:
		if throws {
			return reject("cannot use %s as %s: throwing callback requires method %s to return (T, error)", actualName, want, method.Name())
		}
		if result.IsZero() {
			return reject("cannot use %s as %s: callback has no result for method %s", actualName, want, method.Name())
		}
		actualGo := tc.goTypeOf(nativeResult)
		if actualGo == nil || !types.AssignableTo(actualGo, resultGo[0]) {
			return reject("cannot use %s as %s: result %s is not assignable to %s", actualName, want, result, tc.c.convertGoType(resultGo[0]))
		}
		fnResult = result.String()
	case n == 2 && goIsErrorType(resultGo[1]):
		if !throws {
			return reject("cannot use %s as %s: method %s returns %s and error; callback must declare throws", actualName, want, method.Name(), tc.c.convertGoType(resultGo[0]))
		}
		if result.IsZero() {
			return reject("cannot use %s as %s: throwing callback needs a result for method %s", actualName, want, method.Name())
		}
		actualGo := tc.goTypeOf(nativeResult)
		if actualGo == nil || !types.AssignableTo(actualGo, resultGo[0]) {
			return reject("cannot use %s as %s: result %s is not assignable to %s", actualName, want, result, tc.c.convertGoType(resultGo[0]))
		}
		fnResult = result.String()
	default:
		return reject("cannot use %s as %s: interface method %s has unsupported result signature", actualName, want, method.Name())
	}
	fnParams := make([]string, len(params))
	for i, p := range params {
		fnParams[i] = p.String()
	}
	e.goAdapter = &goAdapter{
		methodName: method.Name(), methodParams: methodParams, methodResults: methodResults,
		fnParams: fnParams, fnResult: fnResult, liftParams: lift, unwrapResult: unwrap, fnThrows: throws, fnType: typeFunc(params, result), interfaceType: want,
	}
	return want, true
}

func (c *compiler) emitAdapters(src *strings.Builder) {
	for _, a := range c.adapters {
		fnType := "func(" + strings.Join(a.fnParams, ",") + ")"
		switch {
		case a.fnThrows && a.fnResult != "":
			fnType += " (" + a.fnResult + ",error)"
		case a.fnThrows:
			fnType += " error"
		case a.fnResult != "":
			fnType += " " + a.fnResult
		}
		fmt.Fprintf(src, "type %s struct { fn %s }\n", a.name, fnType)
		params := make([]string, len(a.methodParams))
		args := make([]string, len(a.methodParams))
		for i, p := range a.methodParams {
			name := fmt.Sprintf("__gofaArg%d", i)
			params[i] = name + " " + p
			args[i] = name
			if i < len(a.liftParams) && a.liftParams[i] {
				args[i] = renderIRExpr(goOption(irIdent(name), a.fnType.params[i]).code)
			}
		}
		result := ""
		switch len(a.methodResults) {
		case 0:
		case 1:
			result = " " + a.methodResults[0]
		default:
			result = " (" + strings.Join(a.methodResults, ",") + ")"
		}
		body := "a.fn(" + strings.Join(args, ",") + ")"
		if a.unwrapResult {
			suffix := ""
			if a.fnThrows {
				suffix = ",err"
			}
			body = "v" + suffix + ":=" + body + ";var out " + a.methodResults[0] + ";if v.ok {out=v.item};return out" + suffix
		} else if len(a.methodResults) > 0 {
			body = "return " + body
		}
		fmt.Fprintf(src, "func (a %s) %s(%s)%s { %s }\n", a.name, a.methodName, strings.Join(params, ", "), result, body)
	}
}

func (g *lowerer) adaptCallback(e *expr) value {
	a := e.goAdapter
	if a.fnType.HasOptional() {
		g.helpers["option"] = true
	}
	if a.name == "" {
		a.name = fmt.Sprintf("__gofaAdapter%d", len(g.adapters)+1)
		g.adapters = append(g.adapters, a)
	}
	var inner value
	if e.kind == "lambda" {
		inner = g.closure(e, a.fnType)
	} else {
		inner = g.eval(e)
	}
	var code irExpr = irComposite{typ: a.name, fields: []irField{{key: "fn", value: inner.code}}}
	if a.direct {
		code = irSel(code, a.methodName)
	}
	return value{code, a.interfaceType}
}

// A named Gofa callback keeps its declared optional parameters and result.
// Reuse the interface adapter's method value as the native function.
func (tc *typeChecker) adaptGoFunction(e *expr, actual, want Type, target types.Type) bool {
	sig, ok := target.Underlying().(*types.Signature)
	params, result, fn := actual.Func()
	if !ok || !fn || sig.Variadic() || len(params) != sig.Params().Len() || sig.Results().Len() > 1 || (sig.Results().Len() == 0) != result.IsZero() {
		return false
	}
	a := &goAdapter{direct: true, methodName: "Invoke", fnType: actual, interfaceType: want}
	for i, param := range params {
		gt := sig.Params().At(i).Type()
		t := param
		elem, lift := param.OptionalElem()
		if lift {
			if !goNilableType(gt) {
				return false
			}
			t = elem
		}
		pt := tc.goTypeOf(t)
		if pt == nil || !types.AssignableTo(gt, pt) {
			return false
		}
		a.liftParams = append(a.liftParams, lift)
		a.methodParams = append(a.methodParams, tc.c.goType(gt).String())
		a.fnParams = append(a.fnParams, param.String())
	}
	if !result.IsZero() {
		gt := sig.Results().At(0).Type()
		t := result
		if elem, optional := result.OptionalElem(); optional {
			if !goNilableType(gt) {
				return false
			}
			t = elem
			a.unwrapResult = true
		}
		if !tc.goAssignableToTarget(t, gt) {
			return false
		}
		a.methodResults = []string{tc.c.goType(gt).String()}
		a.fnResult = result.String()
	}
	e.goAdapter = a
	return true
}
