package compiler

import (
	"strings"
	"text/scanner"
)

func (tc *typeChecker) block(body []statement, scope *typedScope) controlFlow {
	flow, _ := tc.blockWithYield(body, scope, Type{})
	return flow
}

func (tc *typeChecker) blockWithYield(body []statement, scope *typedScope, yield Type) (controlFlow, bool) {
	out := flowNormal
	yielded := false
	for i := range body {
		s := &body[i]
		reachable := out&flowNormal != 0
		if !reachable {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "unreachable statement")
		}
		if !yield.IsZero() && i == len(body)-1 && s.kind == "expr" {
			actual := tc.expr(s.value, scope, yield)
			tc.require(s.value, actual, yield, " in catch expression")
			if reachable {
				out = (out &^ flowNormal) | flowNormal
			}
			yielded = true
			continue
		}
		next := tc.statement(s, scope)
		if reachable {
			out = (out &^ flowNormal) | next
		}
	}
	return out, yielded
}

func (tc *typeChecker) statement(s *statement, scope *typedScope) controlFlow {
	switch s.kind {
	case "let":
		tc.checkLet(s, scope)
		tc.trackLocal(s, scope)
	case "receive":
		tc.checkReceive(s, scope)
	case "assign":
		tc.checkAssign(s, scope)
	case "send":
		tc.checkSend(s, scope)
	case "select":
		return tc.checkSelect(s, scope)
	case "for":
		return tc.checkFor(s, scope)
	case "if":
		return tc.checkIf(s, scope)
	case "loop":
		tc.loopDepth++
		body := tc.block(s.body, newTypedScope(scope))
		tc.loopDepth--
		after := body & flowReturn
		if body&flowBreak != 0 {
			after |= flowNormal
		}
		return after
	case "return", "arrow":
		tc.checkReturn(s, scope)
		return flowReturn
	case "throw":
		tc.checkThrow(s.pos)
		actual := tc.expr(s.value, scope, typeBasic("error"))
		tc.require(s.value, actual, typeBasic("error"), " in throw")
		return flowReturn
	case "assert":
		if tc.current == nil || !tc.current.test {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "assert outside test")
		}
		actual := tc.expr(s.value, scope, typeBasic("bool"))
		tc.require(s.value, actual, typeBasic("bool"), " in assert")
	case "defer":
		if s.value == nil || s.value.args == nil || s.value.kind != "" {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "defer requires a call")
			break
		}
		s.value.deferred = true
		if s.op == "discard" {
			prev := tc.discardCall
			tc.discardCall = s.value
			tc.expr(s.value, scope, Type{})
			tc.discardCall = prev
		} else {
			tc.expr(s.value, scope, Type{})
		}
	case "go":
		if s.value == nil || s.value.args == nil || s.value.kind != "" {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "go requires a call")
			break
		}
		s.value.async = true
		tc.expr(s.value, scope, Type{})
	case "discard", "expr", "expectThrow":
		if s.kind == "discard" && (s.value == nil || s.value.args == nil) {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "expected function call")
			break
		}
		if s.kind == "expectThrow" && (tc.current == nil || !tc.current.test || tc.cleanup > 0) {
			tc.diags.reportCode(s.pos, CodeSemanticError, "%s outside test", s.op)
		}
		if s.value != nil && s.value.kind == "match" {
			tc.matchExpr(s.value, scope, typeVoid())
			return s.value.branchFlow
		}
		if s.value == nil || s.value.args == nil && !(tc.c.probe != nil && s.value.base != nil && s.value.atom == "_gofaProbe") {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "expected function call")
			break
		}
		prev := tc.statementCall
		tc.statementCall = s.value
		tc.expr(s.value, scope, Type{})
		tc.statementCall = prev
		if s.kind == "expectThrow" && (s.value.call == nil || !s.value.call.throws) {
			tc.diags.reportCode(s.pos, CodeSemanticError, "%s requires a throwing call", s.op)
		}
	case "break":
		if tc.cleanup > 0 {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "break inside deferred cleanup")
		} else if tc.loopDepth == 0 {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "expected loop enclosing break")
		}
		return flowBreak
	case "continue":
		if tc.cleanup > 0 {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "continue inside deferred cleanup")
		} else if tc.loopDepth == 0 {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "expected loop enclosing continue")
		}
		return flowContinue
	}
	return flowNormal
}

func (tc *typeChecker) checkThrow(pos scanner.Position) {
	name := "function"
	if tc.current != nil && tc.current.f != nil && tc.current.f.name != "" {
		name = tc.current.f.name
	}
	if tc.current == nil || !tc.current.throws || tc.cleanup > 0 {
		tc.diags.reportCode(pos, "gofa.semantic-error", "throw requires throws on %s", name)
		return
	}
	tc.current.propagates = true
}

func (tc *typeChecker) checkLet(s *statement, scope *typedScope) {
	if s.fields != nil {
		tc.checkLetRecord(s, scope)
		return
	}
	if len(s.names) > 1 {
		tc.destructure(s, scope)
		return
	}
	name := s.names[0]
	if !s.typ.IsZero() {
		tc.validateTypeSeen(s.typ, s.pos, map[string]bool{})
		actual := tc.expr(s.value, scope, s.typ)
		if isVoidType(actual) {
			tc.diags.reportCode(s.value.pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(s.value, actual, s.typ, " in declaration of "+name)
		}
		scope.declare(name, s.typ, s.mutable)
		recordTypeSpan(tc.c, s.namePos, name, s.typ)
		return
	}
	actual := tc.expr(s.value, scope, Type{})
	if isVoidType(actual) {
		tc.diags.reportCode(s.value.pos, "gofa.semantic-error", "expression has no value")
		scope.declare(name, Type{}, s.mutable)
		return
	}
	if actual.kind == kindTuple {
		tc.diags.reportCode(s.value.pos, "gofa.semantic-error", "tuple values require destructuring")
		scope.declare(name, Type{}, s.mutable)
		return
	}
	scope.declare(name, actual, s.mutable)
	recordTypeSpan(tc.c, s.namePos, name, actual)
}

func (tc *typeChecker) checkLetRecord(s *statement, scope *typedScope) {
	if !s.typ.IsZero() {
		tc.validateTypeSeen(s.typ, s.pos, map[string]bool{})
	}
	actual := tc.expr(s.value, scope, s.typ)
	if isVoidType(actual) {
		tc.diags.reportCode(s.value.pos, "gofa.semantic-error", "expression has no value")
		tc.declareInvalid(scope, s.names, s.mutable)
		return
	}
	if !s.typ.IsZero() {
		tc.require(s.value, actual, s.typ, " in record destructuring")
	}
	if actual.IsZero() {
		tc.declareInvalid(scope, s.names, s.mutable)
		return
	}
	rec, binding := tc.c.recordType(actual)
	if rec == nil {
		tc.diags.reportCode(s.pos, "gofa.semantic-error", "record destructuring requires struct, got %s", actual)
		tc.declareInvalid(scope, s.names, s.mutable)
		return
	}
	plan := &recordDestructurePlan{rec: rec, binding: binding, fields: make([]field, len(s.names))}
	seen := map[string]bool{}
	for i, name := range s.fields {
		var found field
		ok := false
		for _, candidate := range rec.fields {
			if candidate.name == name {
				found = candidate
				ok = true
				break
			}
		}
		pos := s.fieldPos[i]
		if !ok || seen[name] {
			tc.diags.reportCode(pos, "gofa.semantic-error", "unknown or repeated field %s on %s", name, rec.name)
			if s.names[i] != "_" {
				scope.declare(s.names[i], Type{}, s.mutable)
			}
			continue
		}
		seen[name] = true
		plan.fields[i] = found
		if strings.Contains(rec.name, ".") && !found.public {
			tc.diags.reportCode(pos, "gofa.semantic-error", "private field %s", found.name)
			if s.names[i] != "_" {
				scope.declare(s.names[i], Type{}, s.mutable)
			}
			continue
		}
		typ := binding.apply(found.typ)
		if s.names[i] != "_" {
			scope.declare(s.names[i], typ, s.mutable)
			recordTypeSpan(tc.c, s.bindingPos[i], s.names[i], typ)
		}
		if s.fieldPos[i].Offset != s.bindingPos[i].Offset {
			tc.c.use(found.name, FieldSymbol, found.pos, s.fieldPos[i], found.public, false)
		}
	}
	s.recordPlan = plan
}

func (tc *typeChecker) declareInvalid(scope *typedScope, names []string, mutable bool) {
	for _, name := range names {
		scope.declare(name, Type{}, mutable)
	}
}

func (tc *typeChecker) bindResults(s *statement, scope *typedScope, types []Type) {
	for i, name := range s.names {
		if name == "_" {
			continue
		}
		var typ Type
		if i < len(types) {
			typ = types[i]
		}
		if s.reused != nil && s.reused[i] {
			old := scope.names[name]
			if old.local != nil {
				old.local.written = true
			}
			if !old.mutable {
				tc.diags.reportCode(s.bindingPos[i], CodeSemanticError, "cannot assign to immutable %s in :=", name)
			} else if tc.iterating[name] {
				tc.diags.reportCode(s.bindingPos[i], CodeSemanticError, "cannot replace list during mutable iteration")
			} else {
				tc.checkValue(s.bindingPos[i], typ, old.typ, " in assignment to "+name)
			}
			typ = old.typ
		} else {
			scope.declare(name, typ, s.mutable)
		}
		recordTypeSpan(tc.c, s.bindingPos[i], name, typ)
	}
}

func (tc *typeChecker) destructure(s *statement, scope *typedScope) {
	e := s.value
	if e == nil {
		tc.declareInvalid(scope, s.names, s.mutable)
		return
	}
	if !e.raw && e.base != nil && e.atom == "getEntry" && e.handler == "" && len(e.args) == 1 && len(s.names) == 2 {
		base := tc.expr(e.base, scope, Type{})
		k, v, ok := base.MapKeyVal()
		if !ok {
			if !base.IsZero() {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "getEntry requires Map")
			}
			tc.expr(e.args[0], scope, Type{})
			tc.declareInvalid(scope, s.names, s.mutable)
			return
		}
		actual := tc.expr(e.args[0], scope, k)
		tc.require(e.args[0], actual, k, " in getEntry")
		tc.bindResults(s, scope, []Type{v, typeBasic("bool")})
		return
	}
	if e.args == nil {
		tc.diags.reportCode(s.pos, "gofa.semantic-error", "expected multi-result call")
		tc.declareInvalid(scope, s.names, s.mutable)
		return
	}
	e.bindingCount = len(s.names)
	prev := tc.tupleCall
	tc.tupleCall = e
	var want Type
	if s.op == ":=" && e.kind == "tuple" {
		// Existing slots provide context for untyped literals and nil.
		elems := make([]Type, len(s.names))
		for i, name := range s.names {
			if s.reused[i] {
				elems[i] = scope.names[name].typ
			}
		}
		want = typeTuple(elems)
	}
	actual := tc.expr(e, scope, want)
	tc.tupleCall = prev
	tc.lintGoError(s, e)
	if e.raw && (e.call == nil || e.call.goSig == nil) {
		tc.diags.reportCode(e.pos, CodeSemanticError, "raw requires a direct Go call")
		tc.declareInvalid(scope, s.names, s.mutable)
		return
	}
	if actual.kind != kindTuple {
		if !actual.IsZero() {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "expected multi-result call")
		}
		tc.declareInvalid(scope, s.names, s.mutable)
		return
	}
	if len(actual.args) != len(s.names) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "wrong number of bindings")
	}
	tc.bindResults(s, scope, actual.args)
}

func (tc *typeChecker) checkReceive(s *statement, scope *typedScope) {
	ch := tc.expr(s.value, scope, Type{})
	dir, elem, ok := ch.ChanInfo()
	if !ch.IsZero() && (!ok || dir == chanSend) {
		tc.diags.reportCode(s.pos, "gofa.semantic-error", "receive requires a readable channel")
		tc.declareInvalid(scope, s.names, s.mutable)
		return
	}
	if len(s.names) != 2 && !(s.op == ":=" && len(s.names) == 1) {
		tc.diags.reportCode(s.pos, "gofa.semantic-error", "receive requires (value, ok)")
		tc.declareInvalid(scope, s.names, s.mutable)
		return
	}
	tc.bindResults(s, scope, []Type{elem, typeBasic("bool")})
}

func (tc *typeChecker) checkSend(s *statement, scope *typedScope) {
	ch := tc.expr(s.target, scope, Type{})
	dir, elem, ok := ch.ChanInfo()
	if !ch.IsZero() && (!ok || dir == chanRecv) {
		tc.diags.reportCode(s.pos, "gofa.semantic-error", "send requires a writable channel")
		tc.expr(s.value, scope, Type{})
		return
	}
	if ok && dir != chanRecv {
		actual := tc.expr(s.value, scope, elem)
		tc.require(s.value, actual, elem, " in send")
	} else {
		tc.expr(s.value, scope, Type{})
	}
}

func (tc *typeChecker) checkSelect(s *statement, scope *typedScope) controlFlow {
	out := controlFlow(0)
	for _, arm := range s.body {
		child := newTypedScope(scope)
		for _, name := range arm.names {
			child.declare(name, Type{}, false)
		}
		switch arm.kind {
		case "receive":
			ch := tc.expr(arm.value, scope, Type{})
			dir, elem, ok := ch.ChanInfo()
			if !ch.IsZero() && (!ok || dir == chanSend) {
				tc.diags.reportCode(arm.pos, "gofa.semantic-error", "receive requires a readable channel")
			} else if len(arm.names) > 2 {
				tc.diags.reportCode(arm.pos, CodeSemanticError, "receive expects at most two bindings")
			} else if ok && dir != chanSend {
				tc.bindResults(&arm, child, []Type{elem, typeBasic("bool")})
			}
		case "send":
			ch := tc.expr(arm.target, scope, Type{})
			dir, elem, ok := ch.ChanInfo()
			if !ch.IsZero() && (!ok || dir == chanRecv) {
				tc.diags.reportCode(arm.pos, "gofa.semantic-error", "send requires a writable channel")
				tc.expr(arm.value, scope, Type{})
			} else if ok && dir != chanRecv {
				actual := tc.expr(arm.value, scope, elem)
				tc.require(arm.value, actual, elem, " in send")
			} else {
				tc.expr(arm.value, scope, Type{})
			}
		}
		body := tc.block(arm.body, child)
		// An unlabelled break inside a select arm leaves the select, not an
		// enclosing loop. Continue still belongs to the enclosing loop.
		if body&flowBreak != 0 {
			body = (body &^ flowBreak) | flowNormal
		}
		out |= body
	}
	return out
}

func (tc *typeChecker) checkIf(s *statement, scope *typedScope) controlFlow {
	if s.name != "" {
		s.value.keepOptional = true
	}
	cond := tc.expr(s.value, scope, Type{})
	yesScope := newTypedScope(scope)
	if s.name != "" {
		yesScope.declare(s.name, Type{}, false)
		if elem, ok := cond.OptionalElem(); ok {
			yesScope.declare(s.name, elem, false)
			recordTypeSpan(tc.c, s.namePos, s.name, elem)
		} else if !cond.IsZero() && !isVoidType(cond) {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "if let requires optional value")
		}
	} else {
		tc.require(s.value, cond, typeBasic("bool"), " in if condition")
	}
	for _, guard := range s.guards {
		guard.value.keepOptional = guard.name != ""
		t := tc.expr(guard.value, yesScope, Type{})
		if guard.name == "" {
			tc.require(guard.value, t, typeBasic("bool"), " in if let guard")
			continue
		}
		elem, ok := t.OptionalElem()
		if !ok && !t.IsZero() {
			tc.diags.reportCode(guard.pos, CodeSemanticError, "if let requires optional value")
		}
		yesScope.declare(guard.name, elem, false)
		recordTypeSpan(tc.c, guard.namePos, guard.name, elem)
	}
	// Only an immutable local remains proven present throughout the branch.
	noScope := newTypedScope(scope)
	if c := s.value; s.name == "" && (c.atom == "!=" || c.atom == "==") {
		x, y := c.left, c.right
		if isNilExpr(x) {
			x, y = y, x
		}
		if isSimpleIdentifier(x) && isNilExpr(y) {
			if b, ok := scope.lookup(x.atom); ok && !b.mutable && b.typ.IsOptional() {
				branch := yesScope
				if c.atom == "==" {
					branch = noScope
				}
				b.present = true
				branch.names[x.atom] = b
			}
		}
	}
	yes := tc.block(s.body, yesScope)
	if s.other == nil {
		return yes | flowNormal
	}
	no := tc.block(s.other, noScope)
	return yes | no
}

func (tc *typeChecker) checkFor(s *statement, scope *typedScope) controlFlow {
	if s.target == nil && len(s.names) == 0 {
		cond := tc.expr(s.value, scope, Type{})
		tc.require(s.value, cond, typeBasic("bool"), " in for condition")
		tc.loopDepth++
		body := tc.block(s.body, newTypedScope(scope))
		tc.loopDepth--
		return flowNormal | body&flowReturn
	}
	if s.target != nil {
		if len(s.names) != 1 || s.mutable {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "range requires one immutable binding")
		}
		start := tc.expr(s.value, scope, Type{})
		tc.require(s.value, start, typeBasic("int"), " in range start")
		end := tc.expr(s.target, scope, Type{})
		tc.require(s.target, end, typeBasic("int"), " in range end")
		child := newTypedScope(scope)
		for _, name := range s.names {
			child.declare(name, Type{}, false)
		}
		if len(s.names) == 1 {
			child.declare(s.names[0], typeBasic("int"), false)
		}
		tc.loopDepth++
		body := tc.block(s.body, child)
		tc.loopDepth--
		return flowNormal | body&flowReturn
	}
	e := s.value
	indexed := e != nil && e.base != nil && e.atom == "enumerated" && e.args != nil
	var v Type
	if indexed {
		if len(e.args) != 0 || e.handler != "" {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "invalid enumerated call")
		}
		v = tc.expr(e.base, scope, Type{})
	} else {
		v = tc.expr(e, scope, Type{})
	}
	child := newTypedScope(scope)
	for _, name := range s.names {
		child.declare(name, Type{}, false)
	}
	iterKey := ""
	if dir, elem, ok := v.ChanInfo(); ok && dir != chanSend {
		if len(s.names) != 1 || indexed || s.mutable {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "channel iteration needs one immutable binding")
		}
		if len(s.names) == 1 {
			child.declare(s.names[0], elem, false)
		}
	} else if elem, ok := v.ListElem(); ok {
		if len(s.names) != 1 && !indexed || indexed && len(s.names) != 2 {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "use two bindings with enumerated() or one without")
		}
		if indexed {
			if len(s.names) == 2 {
				if s.mutable {
					tc.requireMutable(e.base, scope)
					iterKey = collectionPath(e.base)
				}
				child.declare(s.names[0], typeBasic("int"), false)
				child.declare(s.names[1], elem, s.mutable)
			}
		} else {
			if len(s.names) == 1 {
				if s.mutable {
					tc.requireMutable(e, scope)
					iterKey = collectionPath(e)
				}
				child.declare(s.names[0], elem, s.mutable)
			}
		}
	} else if k, t, ok := v.MapKeyVal(); ok && len(s.names) == 2 && !s.mutable && !indexed {
		child.declare(s.names[0], k, false)
		child.declare(s.names[1], t, false)
	} else if !v.IsZero() && !isVoidType(v) {
		tc.diags.reportCode(s.pos, "gofa.semantic-error", "expected List or key/value Map iteration")
	}
	if iterKey != "" {
		if tc.iterating == nil {
			tc.iterating = map[string]bool{}
		}
		prev := tc.iterating[iterKey]
		tc.iterating[iterKey] = true
		tc.loopDepth++
		body := tc.block(s.body, child)
		tc.loopDepth--
		if prev {
			tc.iterating[iterKey] = true
		} else {
			delete(tc.iterating, iterKey)
		}
		return flowNormal | body&flowReturn
	}
	tc.loopDepth++
	body := tc.block(s.body, child)
	tc.loopDepth--
	return flowNormal | body&flowReturn
}

func (tc *typeChecker) checkAssign(s *statement, scope *typedScope) {
	tc.requireMutable(s.target, scope)
	var targetType Type
	if s.target.kind == "index" {
		targetType = tc.indexExpr(s.target, scope, Type{}, true)
	} else {
		targetType = tc.expr(s.target, scope, Type{})
	}
	if key := collectionPath(s.target); key != "" && tc.iterating[key] {
		tc.diags.reportCode(s.pos, "gofa.semantic-error", "cannot replace list during mutable iteration")
	}
	var rhs Type
	if s.op == "+=" || s.op == "-=" {
		if !targetType.IsZero() && !isVoidType(targetType) && !tc.isNumericType(targetType) && !(s.op == "+=" && tc.isStringType(targetType)) {
			tc.diags.reportCode(s.pos, "gofa.semantic-error", "operator %s not defined on %s", s.op, targetType)
		}
		if !targetType.IsZero() {
			rhs = tc.expr(s.value, scope, targetType)
		} else {
			rhs = tc.expr(s.value, scope, Type{})
		}
		tc.require(s.value, rhs, targetType, " in assignment")
		return
	}
	rhs = tc.expr(s.value, scope, targetType)
	tc.require(s.value, rhs, targetType, " in assignment")
}

func (tc *typeChecker) checkReturn(s *statement, scope *typedScope) {
	ctx := tc.current
	if ctx == nil {
		return
	}
	if tc.cleanup > 0 {
		tc.diags.reportCode(s.pos, "gofa.semantic-error", "return inside deferred cleanup")
		if s.value != nil {
			tc.expr(s.value, scope, Type{})
		}
		return
	}
	if s.value == nil {
		if ctx.resultKnown {
			if !ctx.result.IsZero() {
				tc.diags.reportCode(s.pos, "gofa.semantic-error", "inconsistent return in %s", ctx.f.name)
			}
		} else {
			ctx.result = Type{}
			ctx.resultKnown = true
		}
		return
	}
	if ctx.resultKnown {
		if ctx.result.IsZero() {
			actual := tc.expr(s.value, scope, Type{})
			if isVoidType(actual) {
				if s.kind == "arrow" {
					return
				}
				tc.diags.reportCode(s.pos, "gofa.semantic-error", "expression has no value")
				return
			}
			if !actual.IsZero() {
				tc.diags.reportCode(s.pos, "gofa.semantic-error", "inconsistent return in %s", ctx.f.name)
			}
			return
		}
		actual := tc.expr(s.value, scope, ctx.result)
		tc.require(s.value, actual, ctx.result, " in return statement")
		return
	}
	actual := tc.expr(s.value, scope, Type{})
	if isVoidType(actual) {
		if s.kind == "arrow" {
			ctx.result = Type{}
			ctx.resultKnown = true
			return
		}
		tc.diags.reportCode(s.pos, "gofa.semantic-error", "expression has no value")
		ctx.result = Type{}
		ctx.resultKnown = true
		return
	}
	if actual.IsZero() {
		return
	}
	ctx.result = actual
	ctx.resultKnown = true
}

// expr infers the type of an expression and validates nested expressions. The
// want argument is a contextual expected type used for literals, lambdas and
