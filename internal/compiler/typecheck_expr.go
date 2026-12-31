package compiler

import (
	"go/types"
	"strings"
	"text/scanner"
)

// match arms; callers check the returned type against want with require.
func (tc *typeChecker) expr(e *expr, scope *typedScope, want Type) Type {
	if e == nil {
		return Type{}
	}
	if typ, handled := tc.tryAdaptGoInterface(e, scope, want); handled {
		if !typ.IsZero() && !isVoidType(typ) && tc.c != nil {
			e.typ = typ
			recordExprType(tc.c, e, typ)
		}
		return typ
	}
	if want.IsOptional() {
		e.keepOptional = true
	}
	typ := tc.exprInner(e, scope, want)
	if e.labels != nil && (e.call == nil || e.call.kind != callGofaFree && e.call.kind != callGofaMethod) {
		tc.diags.reportCode(e.pos, CodeSemanticError, "named arguments require a declared Gofa function or method")
	}
	typ = tc.adaptGoResult(e, typ, want)
	if !typ.IsZero() && !isVoidType(typ) && tc.c != nil {
		e.typ = typ
		recordExprType(tc.c, e, typ)
	}
	return typ
}

func (tc *typeChecker) exprInner(e *expr, scope *typedScope, want Type) Type {
	if d, ok := tc.c.enumConstructor(e); ok {
		e.enumType = d
		return tc.enumExpr(e, scope, d)
	}
	if e.kind != "" {
		switch e.kind {
		case "if":
			return tc.ifExpr(e, scope, want)
		case "match":
			return tc.matchExpr(e, scope, want)
		case "list":
			return tc.listExpr(e, scope, want)
		case "tuple":
			return tc.tupleExpr(e, scope, want)
		case "map":
			return tc.mapExpr(e, scope, want)
		case "record":
			return tc.recordExpr(e, scope)
		case "lambda":
			return tc.lambdaExpr(e, scope, want)
		case "slice":
			return tc.sliceExpr(e, scope)
		case "index":
			return tc.indexExpr(e, scope, Type{}, false)
		case "raise":
			return tc.raiseExpr(e, scope)
		default:
			return Type{}
		}
	}
	if e.args != nil {
		outer := tc.tupleCall
		if want.kind == kindTuple {
			tc.tupleCall = e
		}
		result := tc.callExpr(e, scope)
		tc.tupleCall = outer
		if e.spread && (e.call == nil || e.call.goSig == nil) {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "spread requires a variadic Go function or method")
		}
		return result
	}
	if e.base != nil {
		return tc.selectorExpr(e, scope)
	}
	if e.left != nil || e.right != nil {
		return tc.binaryExpr(e, scope, want)
	}
	return tc.atomExpr(e, scope, want)
}

func isNilExpr(e *expr) bool {
	return e != nil && e.atom == "nil" && e.kind == "" && e.base == nil &&
		e.args == nil && e.left == nil && e.right == nil
}

func (tc *typeChecker) atomExpr(e *expr, scope *typedScope, want Type) Type {
	atom := e.atom
	switch atom {
	case "true", "false":
		return tc.contextualBasic(want, typeBasic("bool"), "bool")
	case "nil":
		if want.IsOptional() || want.IsGoNilable() {
			return want
		}
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "nil requires an optional type or Go nilable type")
		return Type{}
	}
	if strings.HasPrefix(atom, "\"") {
		if strings.Contains(atom, "${") {
			return tc.interpolationExpr(e, scope)
		}
		return tc.contextualBasic(want, typeBasic("string"), "string")
	}
	if isRuneLiteralAtom(atom) {
		target := want
		if elem, ok := target.OptionalElem(); ok {
			target = elem
		}
		if tc.isNumericType(target) {
			return target
		}
		return typeBasic("rune")
	}
	if strings.HasPrefix(atom, "`") {
		return typeBasic("string")
	}
	if isIntAtom(atom) {
		if isFloatLiteralAtom(atom) {
			return tc.contextualBasic(want, typeBasic("float64"), "float")
		}
		return tc.contextualBasic(want, typeBasic("int"), "int")
	}
	if b, ok := scope.lookup(atom); ok {
		if b.present && !want.IsZero() && !want.IsOptional() {
			if elem, ok := b.typ.OptionalElem(); ok && tc.assignable(elem, want) {
				e.narrowed = true
				return elem
			}
		}
		return b.typ
	}
	if f := tc.c.syms.lookupFunction(atom); f != nil {
		e.target = f
		return tc.functionValueType(f)
	}
	if d := tc.c.syms.lookupConst(atom); d != nil {
		e.constDecl = d
		return tc.ensureConst(d)
	}
	tc.diags.reportCode(e.pos, "gofa.unknown-name", "unknown value %s", atom)
	return Type{}
}

func (tc *typeChecker) contextualBasic(want, fallback Type, kind string) Type {
	target := want
	if elem, ok := target.OptionalElem(); ok {
		target = elem
	}
	var ok bool
	switch kind {
	case "int":
		ok = tc.isNumericType(target)
	case "float":
		info := tc.basicInfo(target)
		ok = info&(types.IsFloat|types.IsComplex) != 0
	case "string":
		ok = tc.isStringType(target)
	case "bool":
		ok = tc.isBoolType(target)
	}
	if ok {
		return target
	}
	return fallback
}

func (tc *typeChecker) interpolationExpr(e *expr, scope *typedScope) Type {
	for _, part := range e.stringParts() {
		if part.value != nil && isVoidType(tc.expr(part.value, scope, Type{})) {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expression has no value")
		}
	}
	return typeBasic("string")
}

func (tc *typeChecker) enumExpr(e *expr, scope *typedScope, d *enumeration) Type {
	if d == nil {
		return Type{}
	}
	v := d.find(e.atom)
	e.enumVariant = v
	if v.tag == 0 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "unknown variant %s.%s", d.name, e.atom)
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}
	}
	if len(e.args) != len(v.fields) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "%s.%s requires %d values", d.name, e.atom, len(v.fields))
	}
	if e.handler != "" {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "enum construction does not throw")
	}
	for i, a := range e.args {
		if i >= len(v.fields) {
			tc.expr(a, scope, Type{})
			continue
		}
		actual := tc.expr(a, scope, v.fields[i].typ)
		tc.require(a, actual, v.fields[i].typ, " in variant "+d.name+"."+e.atom)
	}
	return typeNamed(d.name, nil)
}

func (tc *typeChecker) tupleExpr(e *expr, scope *typedScope, want Type) Type {
	if want.IsNamed("any") {
		want = Type{}
	}
	if !want.IsZero() && want.kind != kindTuple {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "tuple value requires a tuple result or destructuring, got %s", want)
		want = Type{}
	}
	if want.kind == kindTuple && len(want.args) != len(e.args) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "wrong number of tuple elements: got %d, want %d", len(e.args), len(want.args))
	}
	elems := make([]Type, len(e.args))
	for i, a := range e.args {
		var expected Type
		if want.kind == kindTuple && i < len(want.args) {
			expected = want.args[i]
		}
		actual := tc.expr(a, scope, expected)
		if isVoidType(actual) {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
			continue
		}
		if !expected.IsZero() {
			tc.require(a, actual, expected, " in tuple")
			elements := expected
			elems[i] = elements
		} else {
			elems[i] = actual
		}
	}
	return typeTuple(elems)
}

func (tc *typeChecker) listExpr(e *expr, scope *typedScope, want Type) Type {
	if want.IsNamed("any") {
		want = Type{}
	}
	target := want
	optional := false
	if elem, ok := want.OptionalElem(); ok {
		target = elem
		optional = true
	}
	if !target.IsZero() {
		elem, ok := target.ListElem()
		if !ok {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected List type")
			for _, a := range e.args {
				tc.expr(a, scope, Type{})
			}
			return Type{}
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, elem)
			if isVoidType(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
				continue
			}
			tc.require(a, actual, elem, " in list literal")
		}
		res := typeList(elem)
		if optional {
			return res
		}
		return res
	}
	if len(e.args) == 0 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "empty list needs a type")
		return Type{}
	}
	startErrors := len(tc.diags.items)
	var elem Type
	for i, a := range e.args {
		if i == 0 {
			actual := tc.expr(a, scope, Type{})
			if isVoidType(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
				continue
			}
			if !actual.IsZero() {
				elem = actual
			}
			continue
		}
		if elem.IsZero() {
			tc.expr(a, scope, Type{})
			continue
		}
		actual := tc.expr(a, scope, elem)
		if isVoidType(actual) {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
			continue
		}
		tc.require(a, actual, elem, " in list literal")
	}
	if elem.IsZero() {
		if len(tc.diags.items) == startErrors {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "empty list needs a type")
		}
		return Type{}
	}
	return typeList(elem)
}

func (tc *typeChecker) mapExpr(e *expr, scope *typedScope, want Type) Type {
	if want.IsNamed("any") {
		want = Type{}
	}
	target := want
	if elem, ok := want.OptionalElem(); ok {
		target = elem
	}
	if !target.IsZero() {
		key, val, ok := target.MapKeyVal()
		if !ok {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected Map type")
			for _, a := range e.args {
				tc.expr(a, scope, Type{})
			}
			return Type{}
		}
		for i := 0; i+1 < len(e.args); i += 2 {
			k := tc.expr(e.args[i], scope, key)
			if isVoidType(k) {
				tc.diags.reportCode(e.args[i].pos, "gofa.semantic-error", "expression has no value")
			} else {
				tc.require(e.args[i], k, key, " in map key")
			}
			v := tc.expr(e.args[i+1], scope, val)
			if isVoidType(v) {
				tc.diags.reportCode(e.args[i+1].pos, "gofa.semantic-error", "expression has no value")
			} else {
				tc.require(e.args[i+1], v, val, " in map value")
			}
		}
		if !key.IsZero() && !tc.isComparable(key) {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "map key type %s is not comparable", key)
		}
		return typeMap(key, val)
	}
	if len(e.args) == 0 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "empty map needs a type")
		return Type{}
	}
	var key, val Type
	startErrors := len(tc.diags.items)
	for i := 0; i+1 < len(e.args); i += 2 {
		if key.IsZero() {
			k := tc.expr(e.args[i], scope, Type{})
			v := tc.expr(e.args[i+1], scope, Type{})
			if isVoidType(k) {
				tc.diags.reportCode(e.args[i].pos, "gofa.semantic-error", "expression has no value")
			}
			if isVoidType(v) {
				tc.diags.reportCode(e.args[i+1].pos, "gofa.semantic-error", "expression has no value")
			}
			if !k.IsZero() && !isVoidType(k) && !v.IsZero() && !isVoidType(v) {
				key, val = k, v
			}
			continue
		}
		k := tc.expr(e.args[i], scope, key)
		if isVoidType(k) {
			tc.diags.reportCode(e.args[i].pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(e.args[i], k, key, " in map key")
		}
		v := tc.expr(e.args[i+1], scope, val)
		if isVoidType(v) {
			tc.diags.reportCode(e.args[i+1].pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(e.args[i+1], v, val, " in map value")
		}
	}
	if key.IsZero() || val.IsZero() {
		if len(tc.diags.items) == startErrors {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "empty map needs a type")
		}
		return Type{}
	}
	if !tc.isComparable(key) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "map key type %s is not comparable", key)
	}
	return typeMap(key, val)
}

func (tc *typeChecker) recordExpr(e *expr, scope *typedScope) Type {
	rec := tc.c.syms.lookupRecord(e.atom)
	if rec == nil || len(e.types) != len(rec.generic) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "unknown struct or wrong type arguments for %s", e.atom)
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}
	}
	if strings.Contains(rec.name, ".") {
		for _, f := range rec.fields {
			if !f.public {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot construct type with private field %s", f.name)
				for _, a := range e.args {
					tc.expr(a, scope, Type{})
				}
				return Type{}
			}
		}
	}
	tc.validateTypeSeen(typeNamed(rec.name, e.types), e.pos, map[string]bool{})
	b := bindings{}
	for i, gp := range rec.generic {
		b[gp.name] = e.types[i]
	}
	fields := map[string]field{}
	for _, f := range rec.fields {
		fields[f.name] = f
	}
	plan := &recordLiteralPlan{rec: rec, binding: b, fields: make([]field, len(e.names))}
	provided := map[string]bool{}
	for i, name := range e.names {
		f, ok := fields[name]
		if !ok || provided[name] {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "unknown or repeated field %s", name)
			if i < len(e.args) {
				tc.expr(e.args[i], scope, Type{})
			}
			continue
		}
		provided[name] = true
		plan.fields[i] = f
		if i < len(e.fieldLabeled) && e.fieldLabeled[i] && i < len(e.fieldPos) {
			tc.c.use(f.name, FieldSymbol, f.pos, e.fieldPos[i], f.public, false)
		}
		if i >= len(e.args) {
			continue
		}
		want := b.apply(f.typ)
		actual := tc.expr(e.args[i], scope, want)
		if isVoidType(actual) {
			tc.diags.reportCode(e.args[i].pos, "gofa.semantic-error", "expression has no value")
			continue
		}
		tc.require(e.args[i], actual, want, " in field "+name)
	}
	if e.update != nil {
		want := typeNamed(rec.name, e.types)
		actual := tc.expr(e.update, scope, want)
		tc.require(e.update, actual, want, " in struct update")
		e.recordPlan = plan
		return want
	}
	for _, f := range rec.fields {
		if provided[f.name] {
			continue
		}
		if f.initial != nil {
			plan.defaults = append(plan.defaults, f)
			continue
		}
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "missing field %s", f.name)
	}
	e.recordPlan = plan
	return typeNamed(rec.name, e.types)
}

func (tc *typeChecker) blockValue(body []statement, scope *typedScope, want Type, pos scanner.Position, context string) (Type, controlFlow) {
	out := flowNormal
	var result Type
	yielded := false
	for i := range body {
		s := &body[i]
		reachable := out&flowNormal != 0
		if !reachable {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "unreachable statement")
		}
		last := i == len(body)-1
		needsValue := last && !isVoidType(want)
		// Calls and nested matches retain their statement semantics. Other
		// trailing expressions are evaluated even if the result is unused.
		if last && !needsValue && s.kind == "expr" && s.value.kind != "match" && (s.value.kind != "" || s.value.args == nil) {
			tc.expr(s.value, scope, Type{})
			s.kind = "drop"
			continue
		}
		// A trailing if/else in a value block supplies its branch values.
		if needsValue && s.kind == "if" && s.name == "" && s.other != nil {
			s.kind = "expr"
			s.value = &expr{kind: "if", pos: s.pos, left: s.value, thenBody: s.body, elseBody: s.other}
			s.body, s.other = nil, nil
		}
		if needsValue && s.kind == "expr" {
			actual := tc.expr(s.value, scope, want)
			if reachable {
				if s.value.kind == "match" || s.value.kind == "if" {
					out = (out &^ flowNormal) | s.value.branchFlow
					if out&flowNormal == 0 {
						continue
					}
				}
				if isVoidType(actual) {
					tc.diags.reportCode(s.value.pos, "gofa.semantic-error", "expression has no value")
				}
				result = actual
				if want.IsOptional() && tc.assignable(actual, want) {
					result = want
				}
				yielded = true
			}
			continue
		}
		next := tc.statement(s, scope)
		if reachable {
			out = (out &^ flowNormal) | next
		}
	}
	if !isVoidType(want) && out&flowNormal != 0 && !yielded {
		tc.diags.reportCode(pos, "gofa.semantic-error", "%s must yield a value", context)
	}
	return result, out
}

func (tc *typeChecker) ifExpr(e *expr, scope *typedScope, want Type) Type {
	cond := tc.expr(e.left, scope, Type{})
	tc.require(e.left, cond, typeBasic("bool"), " in if condition")
	thenType, thenFlow := tc.blockValue(e.thenBody, newTypedScope(scope), want, e.pos, "if expression branch")
	elseWant := want
	if elseWant.IsZero() && thenFlow&flowNormal != 0 {
		elseWant = thenType
	}
	elseType, elseFlow := tc.blockValue(e.elseBody, newTypedScope(scope), elseWant, e.pos, "if expression branch")
	e.branchFlow = thenFlow | elseFlow
	thenNormal := thenFlow&flowNormal != 0
	elseNormal := elseFlow&flowNormal != 0
	switch {
	case !thenNormal && !elseNormal:
		return typeVoid()
	case !thenNormal:
		return elseType
	case !elseNormal:
		return thenType
	}
	if thenType.IsZero() || elseType.IsZero() {
		if !thenType.IsZero() {
			if want.IsNamed("any") {
				return want
			}
			return thenType
		}
		if want.IsNamed("any") {
			return want
		}
		return elseType
	}
	if want.IsNamed("any") {
		return want
	}
	if !thenType.Equal(elseType) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot use %s as %s in if expression", elseType, thenType)
	}
	return thenType
}

func (tc *typeChecker) sliceExpr(e *expr, scope *typedScope) Type {
	base := tc.expr(e.base, scope, Type{})
	valid := tc.isSliceable(base)
	if !base.IsZero() && !valid {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot slice %s", base)
	}
	if e.index != nil {
		lo := tc.expr(e.index, scope, Type{})
		tc.require(e.index, lo, typeBasic("int"), " in slice")
	}
	if e.right != nil {
		hi := tc.expr(e.right, scope, Type{})
		tc.require(e.right, hi, typeBasic("int"), " in slice")
	}
	if !valid {
		return Type{}
	}
	return base
}

func (tc *typeChecker) isSliceable(t Type) bool {
	if _, ok := t.ListElem(); ok {
		return true
	}
	if tc.isStringType(t) {
		return true
	}
	if gt := tc.c.lookupType(t); gt != nil {
		switch u := gt.Underlying().(type) {
		case *types.Slice, *types.Array:
			return true
		case *types.Basic:
			return u.Info()&types.IsString != 0
		}
	}
	return false
}

func (tc *typeChecker) indexExpr(e *expr, scope *typedScope, want Type, write bool) Type {
	base := tc.expr(e.base, scope, Type{})
	if base.IsZero() {
		tc.expr(e.index, scope, Type{})
		return Type{}
	}
	bt := base
	if gt := tc.c.lookupType(base); gt != nil {
		bt = tc.c.goType(gt.Underlying())
	}
	if elem, ok := bt.ListElem(); ok {
		idx := tc.expr(e.index, scope, Type{})
		tc.require(e.index, idx, typeBasic("int"), " in index")
		return elem
	}
	if key, val, ok := bt.MapKeyVal(); ok {
		idx := tc.expr(e.index, scope, key)
		tc.require(e.index, idx, key, " in map key")
		if write {
			return val
		}
		if _, nested := val.OptionalElem(); nested {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "use getEntry for optional map values")
			return Type{}
		}
		return typeOptional(val)
	}
	tc.expr(e.index, scope, Type{})
	tc.diags.reportCode(e.pos, "gofa.semantic-error", "index requires List or Map")
	return Type{}
}

func (tc *typeChecker) raiseExpr(e *expr, scope *typedScope) Type {
	tc.checkThrow(e.pos)
	actual := tc.expr(e.right, scope, typeBasic("error"))
	tc.require(e.right, actual, typeBasic("error"), " in throw")
	return Type{}
}
