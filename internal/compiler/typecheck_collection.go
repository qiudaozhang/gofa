package compiler

func (tc *typeChecker) planCollectionArgs(e *expr, receiver Type) {
	if len(e.args) == 0 {
		return
	}
	elem, _ := receiver.ListElem()
	key, _, _ := receiver.MapKeyVal()
	switch e.atom {
	case "remove":
		tc.planCallArg(e, 0, key, argValue)
	case "push":
		tc.planCallArg(e, 0, elem, argValue)
	case "get", "take":
		tc.planCallArg(e, 0, typeBasic("int"), argValue)
	}
}

func (tc *typeChecker) collectionCall(e *expr, scope *typedScope, receiver Type) (Type, bool) {
	elem, list := receiver.ListElem()
	_, _, isMap := receiver.MapKeyVal()
	if !list && !isMap && !tc.isStringType(receiver) {
		return Type{}, false
	}
	if e.async {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "go requires a void function")
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}, true
	}
	if e.deferred {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot defer a collection operation")
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}, true
	}
	if e.safe {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "invalid collection call")
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}, true
	}
	arity := 1
	if e.atom == "sum" && len(e.args) == 0 || e.atom == "len" || e.atom == "clone" || e.atom == "bytes" || e.atom == "runes" || e.atom == "byteLen" {
		arity = 0
	}
	if len(e.args) != arity {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "invalid arguments for %s", e.atom)
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}, true
	}
	if isMap && e.atom == "getEntry" {
		key, _, _ := receiver.MapKeyVal()
		actual := tc.expr(e.args[0], scope, key)
		tc.require(e.args[0], actual, key, " in getEntry")
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "getEntry requires destructuring: let (value, ok) = map.getEntry(key)")
		return Type{}, true
	}
	if tc.isStringType(receiver) {
		switch e.atom {
		case "len", "byteLen":
			return typeBasic("int"), true
		case "bytes":
			return typeList(typeBasic("byte")), true
		case "runes":
			return typeList(typeBasic("rune")), true
		default:
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "unknown method %s on %s", e.atom, receiver)
			return Type{}, true
		}
	}
	switch {
	case e.atom == "len":
		return typeBasic("int"), true
	case isMap && e.atom == "remove":
		tc.requireMutable(e.base, scope)
		key, _, _ := receiver.MapKeyVal()
		actual := tc.expr(e.args[0], scope, key)
		tc.require(e.args[0], actual, key, " in remove")
		return typeVoid(), true
	case isMap && e.atom == "clone":
		return receiver, true
	case !list:
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "unknown method %s on %s", e.atom, receiver)
		return Type{}, true
	}
	switch e.atom {
	case "push":
		tc.requireMutable(e.base, scope)
		if key := collectionPath(e.base); key != "" && tc.iterating[key] {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot push during mutable iteration")
		}
		actual := tc.expr(e.args[0], scope, elem)
		tc.require(e.args[0], actual, elem, " in push")
		return typeVoid(), true
	case "clone":
		return receiver, true
	case "get":
		if _, nested := elem.OptionalElem(); nested {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "nested optional value")
		}
		actual := tc.expr(e.args[0], scope, typeBasic("int"))
		tc.require(e.args[0], actual, typeBasic("int"), " in get")
		return typeOptional(elem), true
	case "take":
		actual := tc.expr(e.args[0], scope, typeBasic("int"))
		tc.require(e.args[0], actual, typeBasic("int"), " in take")
		return receiver, true
	case "sum":
		result := elem
		if len(e.args) > 0 {
			result = tc.callbackLambda(e.args[0], elem, scope, Type{})
			e.throws = e.args[0].throws
		}
		if !tc.isNumericType(result) {
			tc.diags.reportCode(e.pos, CodeSemanticError, "sum requires a numeric value")
		}
		return result, true
	case "find", "any", "all":
		tc.callbackLambda(e.args[0], elem, scope, typeBasic("bool"))
		e.throws = e.args[0].throws
		if e.atom == "find" {
			if elem.IsOptional() {
				tc.diags.reportCode(e.pos, CodeSemanticError, "nested optional value")
			}
			return typeOptional(elem), true
		}
		return typeBasic("bool"), true
	case "flatMap":
		result := tc.callbackLambda(e.args[0], elem, scope, Type{})
		e.throws = e.args[0].throws
		if _, ok := result.ListElem(); !ok {
			tc.diags.reportCode(e.pos, CodeSemanticError, "flatMap requires a List result")
		}
		return result, true
	case "sortedBy":
		tc.callbackLambda(e.args[0], elem, scope, Type{})
		e.throws = e.args[0].throws
		return receiver, true
	case "filter":
		tc.callbackLambda(e.args[0], elem, scope, typeBasic("bool"))
		e.throws = e.args[0].throws
		return receiver, true
	case "map":
		result := tc.callbackLambda(e.args[0], elem, scope, Type{})
		e.throws = e.args[0].throws
		if !tc.usable(result) {
			return Type{}, true
		}
		return typeList(result), true
	default:
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "unknown list method %s", e.atom)
		return Type{}, true
	}
}
