package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
	"text/scanner"
	"unicode"
	"unicode/utf8"
)

type typedBinding struct {
	local      *localCandidate
	present    bool
	contracted bool
	typ        Type
	mutable    bool
}

type typedScope struct {
	parent *typedScope
	names  map[string]typedBinding
}

func newTypedScope(parent *typedScope) *typedScope {
	return &typedScope{parent: parent, names: map[string]typedBinding{}}
}

func (s *typedScope) lookup(name string) (typedBinding, bool) {
	for cur := s; cur != nil; cur = cur.parent {
		if b, ok := cur.names[name]; ok {
			return b, true
		}
	}
	return typedBinding{}, false
}

func (s *typedScope) has(name string) bool {
	_, ok := s.lookup(name)
	return ok
}

func (s *typedScope) declare(name string, typ Type, mutable bool) {
	if name == "" || name == "_" {
		return
	}
	s.names[name] = typedBinding{typ: typ, mutable: mutable}
}

func (s *typedScope) markWrite(name string) bool {
	b, ok := s.lookup(name)
	if b.local != nil {
		b.local.written = true
	}
	return ok && b.mutable
}

func typeVoid() Type { return Type{kind: kindVoid} }

func isVoidType(t Type) bool { return t.kind == kindVoid }

type funcCheckCtx struct {
	f           *function
	result      Type
	resultKnown bool
	explicit    bool
	throws      bool
	propagates  bool
	test        bool
	generics    map[string]Type
}

// controlFlow records how a statement or block can finish. A block continues
// to its next statement only while flowNormal is present. Other bits describe
// paths that leave the current block through a function exit or loop control.
type controlFlow uint8

const (
	flowNormal controlFlow = 1 << iota
	flowReturn
	flowBreak
	flowContinue
)

type typeChecker struct {
	c          *compiler
	diags      collector
	state      map[*function]int
	results    map[*function]Type
	constState map[*constant]int
	constTypes map[*constant]Type
	current    *funcCheckCtx

	// Function-local semantic context. ensureFunction saves and resets these
	// when it type-checks a callee before finishing the caller.
	loopDepth     int
	cleanup       int
	iterating     map[string]bool
	discardCall   *expr
	statementCall *expr
	tupleCall     *expr
}

func checkTypes(prog program, c *compiler) error {
	tc := &typeChecker{
		c:          c,
		state:      map[*function]int{},
		results:    map[*function]Type{},
		constState: map[*constant]int{},
		constTypes: map[*constant]Type{},
	}
	for _, d := range prog.consts {
		tc.ensureConst(d)
	}
	for _, d := range prog.enums {
		tc.checkEnum(d)
	}
	for _, name := range slices.Sorted(maps.Keys(c.syms.interfaces)) {
		tc.checkInterface(name, c.syms.interfaces[name])
	}
	for _, rec := range prog.records {
		tc.checkRecord(rec)
	}
	for _, f := range prog.funcs {
		tc.ensureFunction(f)
	}
	c.results = tc.results
	return tc.diags.err()
}

func (tc *typeChecker) ensureConst(d *constant) Type {
	if tc.constState[d] == 2 {
		return tc.constTypes[d]
	}
	if d == nil {
		return Type{}
	}
	if tc.constState[d] == 1 {
		tc.diags.reportCode(d.pos, CodeSemanticError, "recursive constant %s", d.name)
		return Type{}
	}
	tc.constState[d] = 1
	prev := tc.current
	prevLoops, prevCleanup, prevIterating, prevDiscard, prevStmt := tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall
	tc.current = &funcCheckCtx{f: &function{name: d.name}, explicit: true, generics: map[string]Type{}}
	tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall = 0, 0, map[string]bool{}, nil, nil
	declared := d.typ
	if !declared.IsZero() {
		tc.validateTypeSeen(declared, d.pos, map[string]bool{})
	}
	actual := tc.expr(d.value, newTypedScope(nil), declared)
	if isVoidType(actual) {
		tc.diags.reportCode(d.value.pos, "gofa.semantic-error", "expression has no value")
		actual = Type{}
	}
	if !declared.IsZero() {
		tc.require(d.value, actual, declared, " in constant "+d.name)
		d.typ = declared
	} else {
		d.typ = actual
	}
	tc.constTypes[d] = d.typ
	tc.constState[d] = 2
	tc.current = prev
	tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall = prevLoops, prevCleanup, prevIterating, prevDiscard, prevStmt
	return d.typ
}

func (tc *typeChecker) checkEnum(d *enumeration) {
	ctx := &funcCheckCtx{f: &function{name: d.name}, generics: map[string]Type{}}
	prev, prevLoops, prevCleanup, prevIterating, prevDiscard, prevStmt := tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall
	tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall = ctx, 0, 0, map[string]bool{}, nil, nil
	validated := map[string]bool{}
	for _, v := range d.variants {
		for _, f := range v.fields {
			tc.validateTypeSeen(f.typ, f.pos, validated)
			recordTypeSpan(tc.c, f.pos, f.name, f.typ)
		}
	}
	tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall = prev, prevLoops, prevCleanup, prevIterating, prevDiscard, prevStmt
}

func (tc *typeChecker) checkInterface(name string, methods []*function) {
	ctx := &funcCheckCtx{f: &function{name: name}, generics: map[string]Type{}}
	prev, prevLoops, prevCleanup, prevIterating, prevDiscard, prevStmt := tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall
	tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall = ctx, 0, 0, map[string]bool{}, nil, nil
	validated := map[string]bool{}
	for _, m := range methods {
		for _, p := range m.params {
			tc.validateTypeSeen(p.typ, p.pos, validated)
			recordTypeSpan(tc.c, p.pos, p.name, p.typ)
		}
		if !m.result.IsZero() {
			tc.validateTypeSeen(m.result, m.result.pos, validated)
		}
	}
	tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall = prev, prevLoops, prevCleanup, prevIterating, prevDiscard, prevStmt
}

func (tc *typeChecker) generics() map[string]Type {
	if tc.current == nil {
		return nil
	}
	return tc.current.generics
}

func (tc *typeChecker) checkRecord(rec *record) {
	ctx := &funcCheckCtx{f: &function{name: rec.name}, generics: map[string]Type{}}
	for _, gp := range rec.generic {
		ctx.generics[gp.name] = gp.typ
	}
	prev, prevLoops, prevCleanup, prevIterating, prevDiscard, prevStmt := tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall
	tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall = ctx, 0, 0, map[string]bool{}, nil, nil
	validated := map[string]bool{}
	for _, f := range rec.fields {
		tc.validateTypeSeen(f.typ, f.pos, validated)
		recordTypeSpan(tc.c, f.pos, f.name, f.typ)
		if f.initial == nil {
			continue
		}
		scope := newTypedScope(nil)
		actual := tc.expr(f.initial, scope, f.typ)
		tc.require(f.initial, actual, f.typ, " in default for "+rec.name+"."+f.name)
	}
	tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall = prev, prevLoops, prevCleanup, prevIterating, prevDiscard, prevStmt
}

// validateTypeSeen checks generic type applications in declarations and
// annotations without relying on the generated Go program. The seen set avoids
// repeating the same diagnostic for a type that occurs in several parameters,
// results or nested positions of one signature.
func (tc *typeChecker) validateTypeSeen(t Type, fallback scanner.Position, seen map[string]bool) {
	if t.IsZero() {
		return
	}
	key := t.String()
	if key == "" || seen[key] {
		return
	}
	seen[key] = true
	pos := t.pos
	if pos.Line == 0 {
		pos = fallback
	}
	tc.validateTypeConstraints(t, pos, seen)
	if tc.hasNestedOptional(t, nil, map[string]bool{}, 0) {
		tc.diags.reportCode(pos, "gofa.semantic-error", "nested optional type %s", t)
	}
}

func (tc *typeChecker) validateTypeConstraints(t Type, fallback scanner.Position, seen map[string]bool) {
	pos := t.pos
	if pos.Line == 0 {
		pos = fallback
	}
	switch t.kind {
	case kindNamed:
		for _, arg := range t.args {
			tc.validateTypeSeen(arg, pos, seen)
		}
		rec := tc.c.syms.lookupRecord(t.name)
		if rec == nil || len(t.args) != len(rec.generic) {
			return
		}
		b := bindings{}
		for i, gp := range rec.generic {
			b[gp.name] = t.args[i]
		}
		for i, gp := range rec.generic {
			constraint := b.apply(gp.typ)
			if constraint.IsZero() {
				continue
			}
			actual := t.args[i]
			if ok, reason := tc.satisfiesConstraint(actual, constraint); ok {
				continue
			} else {
				msg := fmt.Sprintf("%s does not satisfy %s", actual, constraint)
				if reason != "" {
					msg += " (" + reason + ")"
				}
				argPos := actual.pos
				if argPos.Line == 0 {
					argPos = pos
				}
				tc.diags.reportCode(argPos, "gofa.semantic-error", msg)
			}
		}
	case kindOptional, kindList, kindPointer, kindChan:
		if t.elem != nil {
			tc.validateTypeSeen(*t.elem, pos, seen)
		}
	case kindMap:
		if t.key != nil {
			tc.validateTypeSeen(*t.key, pos, seen)
		}
		if t.val != nil {
			tc.validateTypeSeen(*t.val, pos, seen)
		}
	case kindFunc:
		for _, p := range t.params {
			tc.validateTypeSeen(p, pos, seen)
		}
		if t.result != nil {
			tc.validateTypeSeen(*t.result, pos, seen)
		}
	case kindTuple:
		for _, elem := range t.args {
			tc.validateTypeSeen(elem, pos, seen)
		}
	}
}

// hasNestedOptional reports whether instantiating a type produces an optional
// directly wrapping another optional. Diagnostics are emitted separately by
// validateTypeSeen so this helper only answers the semantic question.
func (tc *typeChecker) hasNestedOptional(t Type, subst bindings, seen map[string]bool, depth int) bool {
	if t.IsZero() || depth > 32 {
		return false
	}
	t = subst.apply(t)
	switch t.kind {
	case kindOptional:
		if t.elem == nil {
			return false
		}
		if t.elem.kind == kindOptional {
			return true
		}
		return tc.hasNestedOptional(*t.elem, nil, seen, depth+1)
	case kindList, kindPointer, kindChan:
		return t.elem != nil && tc.hasNestedOptional(*t.elem, nil, seen, depth+1)
	case kindMap:
		return t.key != nil && tc.hasNestedOptional(*t.key, nil, seen, depth+1) ||
			t.val != nil && tc.hasNestedOptional(*t.val, nil, seen, depth+1)
	case kindFunc:
		for _, p := range t.params {
			if tc.hasNestedOptional(p, nil, seen, depth+1) {
				return true
			}
		}
		return t.result != nil && tc.hasNestedOptional(*t.result, nil, seen, depth+1)
	case kindTuple:
		for _, elem := range t.args {
			if tc.hasNestedOptional(elem, nil, seen, depth+1) {
				return true
			}
		}
	case kindNamed:
		for _, arg := range t.args {
			if tc.hasNestedOptional(arg, nil, seen, depth+1) {
				return true
			}
		}
		rec := tc.c.syms.lookupRecord(t.name)
		if rec == nil || len(t.args) != len(rec.generic) {
			return false
		}
		key := t.String()
		if seen[key] {
			return false
		}
		seen[key] = true
		b := bindings{}
		for i, gp := range rec.generic {
			b[gp.name] = t.args[i]
		}
		for _, f := range rec.fields {
			if tc.hasNestedOptional(f.typ, b, seen, depth+1) {
				return true
			}
		}
		for key, mf := range tc.c.syms.funcs {
			if !strings.HasPrefix(key, rec.name+".") {
				continue
			}
			for _, p := range mf.params {
				if tc.hasNestedOptional(p.typ, b, seen, depth+1) {
					return true
				}
			}
			if !mf.result.IsZero() && tc.hasNestedOptional(mf.result, b, seen, depth+1) {
				return true
			}
		}
	}
	return false
}

func (tc *typeChecker) ensureFunction(f *function) {
	switch tc.state[f] {
	case 1, 2:
		return
	}
	tc.state[f] = 1
	ctx := &funcCheckCtx{
		f:        f,
		explicit: f.explicit,
		throws:   f.throws,
		test:     f.test != "",
		generics: map[string]Type{},
	}
	if f.explicit {
		ctx.result = f.result
		ctx.resultKnown = true
	}
	for _, gp := range f.generic {
		ctx.generics[gp.name] = gp.typ
	}
	if f.owner != "" {
		if rec := tc.c.syms.lookupRecord(f.owner); rec != nil {
			for _, gp := range rec.generic {
				ctx.generics[gp.name] = gp.typ
			}
		}
	}
	scope := newTypedScope(nil)
	if f.owner != "" {
		self := typeNamed(f.owner, nil)
		if rec := tc.c.syms.lookupRecord(f.owner); rec != nil {
			var args []Type
			for _, gp := range rec.generic {
				args = append(args, typeNamed(gp.name, nil))
			}
			self = typeNamed(rec.name, args)
		}
		scope.declare("self", self, f.mutable)
	}
	prev, prevLoops, prevCleanup, prevIterating, prevDiscard, prevStmt := tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall
	tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall = ctx, 0, 0, map[string]bool{}, nil, nil
	validated := map[string]bool{}
	for _, p := range f.params {
		tc.validateTypeSeen(p.typ, p.pos, validated)
		recordTypeSpan(tc.c, p.pos, p.name, p.typ)
	}
	if !f.result.IsZero() {
		tc.validateTypeSeen(f.result, f.result.pos, validated)
	}
	for _, p := range f.params {
		if p.defaultExpr != nil {
			throws := tc.current.throws
			tc.current.throws = false
			actual := tc.expr(p.defaultExpr, scope, p.typ)
			tc.current.throws = throws
			if isVoidType(actual) {
				tc.diags.reportCode(p.defaultExpr.pos, "gofa.semantic-error", "expression has no value")
			} else {
				tc.require(p.defaultExpr, actual, p.typ, " in default value for "+p.name)
			}
		}
		scope.declare(p.name, p.typ, p.mutable)
	}
	flow := tc.block(f.body, scope)
	tc.current, tc.loopDepth, tc.cleanup, tc.iterating, tc.discardCall, tc.statementCall = prev, prevLoops, prevCleanup, prevIterating, prevDiscard, prevStmt
	if !f.explicit {
		if !ctx.resultKnown {
			ctx.result = Type{}
		}
		tc.results[f] = ctx.result
	}
	if !ctx.result.IsZero() && flow&flowNormal != 0 {
		tc.diags.reportCode(f.pos, "gofa.semantic-error", "missing return in %s", f.name)
	}
	tc.state[f] = 2
}

func (tc *typeChecker) resultOfCall(f *function, callPos scanner.Position, b bindings) Type {
	if f.explicit {
		return b.apply(f.result)
	}
	switch tc.state[f] {
	case 0:
		tc.ensureFunction(f)
	case 1:
		if callPos.Line > 0 {
			tc.diags.reportCode(f.pos, "gofa.semantic-error", "recursive inference requires an explicit return type for %s", f.name)
		}
		return Type{}
	}
	return b.apply(tc.results[f])
}

func (tc *typeChecker) resultOfValue(f *function, b bindings) Type {
	if f.explicit {
		return b.apply(f.result)
	}
	if tc.state[f] == 0 {
		tc.ensureFunction(f)
	}
	if tc.state[f] == 1 {
		return Type{}
	}
	return b.apply(tc.results[f])
}

func (tc *typeChecker) boundFunctionType(f *function, b bindings) Type {
	var result Type
	if f.explicit {
		result = b.apply(f.result)
	} else {
		result = tc.resultOfValue(f, b)
	}
	params := make([]Type, len(f.params))
	for i, p := range f.params {
		pt := b.apply(p.typ)
		if p.mutable {
			pt = typePointer(pt)
		}
		params[i] = pt
	}
	return typeFunc(params, result)
}

func (tc *typeChecker) functionValueType(f *function) Type {
	var result Type
	if f.explicit {
		result = f.result
	} else {
		switch tc.state[f] {
		case 0:
			tc.ensureFunction(f)
		case 1:
			return Type{}
		}
		result = tc.results[f]
	}
	var params []Type
	for _, p := range f.params {
		pt := p.typ
		if p.mutable {
			pt = typePointer(pt)
		}
		params = append(params, pt)
	}
	return typeFunc(params, result)
}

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
	// Keep older two-step unwraps valid when a newly reviewed API now
	// infers a non-optional result. Do not relax ?? for arbitrary values.
	if b, ok := scope.names[name]; ok && s.value.call != nil && s.value.call.goSig != nil && !actual.IsOptional() && tc.nonNilGoCall(s.value) {
		b.contracted = true
		scope.names[name] = b
	}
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
		if want.IsOptional() {
			return want
		}
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "nil requires an optional type")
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
		if b.contracted && e.keepOptional && want.IsZero() {
			e.goResult = goLiftNil
			return typeOptional(b.typ)
		}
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

func lambdaParamNames(e *expr) []string {
	if len(e.names) > 0 {
		return e.names
	}
	if e.atom != "" {
		return []string{e.atom}
	}
	return nil
}

func (tc *typeChecker) lambdaExpr(e *expr, scope *typedScope, want Type) Type {
	if want.IsOptional() {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "lambda requires a matching fn type")
		return Type{}
	}
	params, result, ok := want.Func()
	if !ok {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "lambda requires a matching fn type")
		return Type{}
	}
	names := lambdaParamNames(e)
	if len(names) != len(params) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "lambda requires a matching fn type")
		return Type{}
	}
	child := newTypedScope(scope)
	for i, name := range names {
		child.declare(name, callbackInput(want, params[i]), false)
	}
	rawResult := result
	result = callbackInput(want, result)
	var actual Type
	tc.withLambdaContext(result, true, false, func() {
		actual = tc.expr(e.right, child, result)
	})
	if result.IsZero() {
		if !actual.IsZero() && !isVoidType(actual) {
			tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "cannot use %s as () in lambda", actual)
		}
	} else if isVoidType(actual) {
		tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
	} else {
		tc.require(e.right, actual, result, " in lambda")
	}
	return typeFunc(params, rawResult)
}

func (tc *typeChecker) matchExpr(e *expr, scope *typedScope, want Type) Type {
	subject := tc.expr(e.base, scope, Type{})
	if len(e.arms) == 0 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "empty match")
		return want
	}
	var enum *enumeration
	optional := false
	var optionalElem Type
	if !subject.IsZero() {
		if elem, ok := subject.OptionalElem(); ok {
			optional = true
			optionalElem = elem
		} else {
			enum = tc.c.syms.lookupEnum(subject.String())
		}
	}
	e.enumType = enum
	seen := map[string]bool{}
	seenNil, seenSome := false, false
	exhaustive := false
	patternError := false
	result := want
	var flow controlFlow
	for i := range e.arms {
		arm := &e.arms[i]
		child := newTypedScope(scope)
		for _, name := range arm.names {
			child.declare(name, Type{}, false)
		}
		if arm.binding != "" && arm.binding != "_" {
			child.declare(arm.binding, Type{}, false)
		}
		if exhaustive {
			tc.diags.reportCode(arm.pos, "gofa.semantic-error", "unreachable match arm")
		}
		if arm.pattern != nil {
			if !tc.checkPattern(arm.pattern, subject, child) {
				patternError = true
			}
			if arm.guard == nil {
				switch arm.pattern.kind {
				case patternWildcard, patternBinding:
					exhaustive = true
				case patternRecord:
					if tc.patternIrrefutable(arm.pattern) {
						exhaustive = true
					}
				case patternNil:
					if optional {
						if !exhaustive && seenNil {
							tc.diags.reportCode(arm.pos, "gofa.semantic-error", "unreachable pattern nil")
						}
						seenNil = true
					}
				case patternSome:
					if optional && tc.patternIrrefutable(arm.pattern.elem) {
						if !exhaustive && seenSome {
							tc.diags.reportCode(arm.pos, "gofa.semantic-error", "unreachable pattern Some")
						}
						seenSome = true
					}
				case patternEnum:
					if enum != nil && arm.pattern.owner == subject.String() && arm.pattern.resolvedVariant.tag != 0 && tc.patternsIrrefutable(arm.pattern.args) {
						if !exhaustive && seen[arm.pattern.variant] {
							tc.diags.reportCode(arm.pos, "gofa.semantic-error", "unreachable variant %s", arm.pattern.variant)
						}
						seen[arm.pattern.variant] = true
					}
				}
			}
		} else {
			switch {
			case arm.owner != "":
				if !subject.IsZero() {
					if enum == nil || arm.owner != subject.String() {
						tc.diags.reportCode(arm.pos, "gofa.semantic-error", "expected pattern for %s", subject)
						patternError = true
					} else {
						v := enum.find(arm.variant)
						arm.resolvedVariant = v
						if v.tag == 0 || len(v.fields) != len(arm.names) {
							tc.diags.reportCode(arm.pos, "gofa.semantic-error", "invalid pattern %s.%s", enum.name, arm.variant)
							patternError = true
						} else {
							if !exhaustive && seen[arm.variant] {
								tc.diags.reportCode(arm.pos, "gofa.semantic-error", "unreachable variant %s", arm.variant)
							}
							if !exhaustive && arm.guard == nil {
								seen[arm.variant] = true
							}
							for i, name := range arm.names {
								if name != "_" {
									child.declare(name, v.fields[i].typ, false)
								}
							}
						}
					}
				}
			case arm.nilPattern:
				if !subject.IsZero() && !optional {
					tc.diags.reportCode(arm.pos, "gofa.semantic-error", "nil pattern requires optional value, got %s", subject)
					patternError = true
				} else if optional {
					if !exhaustive && seenNil {
						tc.diags.reportCode(arm.pos, "gofa.semantic-error", "unreachable pattern nil")
					}
					if !exhaustive && arm.guard == nil {
						seenNil = true
					}
				}
			case arm.somePattern:
				if !subject.IsZero() && !optional {
					tc.diags.reportCode(arm.pos, "gofa.semantic-error", "Some pattern requires optional value, got %s", subject)
					patternError = true
				} else if optional {
					if !exhaustive && seenSome {
						tc.diags.reportCode(arm.pos, "gofa.semantic-error", "unreachable pattern Some")
					}
					if !exhaustive && arm.guard == nil {
						seenSome = true
					}
					for _, name := range arm.names {
						if name != "_" {
							child.declare(name, optionalElem, false)
						}
					}
				}
			case len(arm.literals) > 0:
				if !subject.IsZero() {
					for _, lit := range arm.literals {
						lt := literalPatternType(lit)
						if !tc.patternCompatible(lt, subject) {
							tc.diags.reportCode(arm.pos, "gofa.semantic-error", "cannot use %s as %s in match pattern", lt, subject)
						}
					}
				}
			default:
				if arm.binding != "" && arm.binding != "_" {
					child.declare(arm.binding, subject, false)
				}
				if arm.guard == nil {
					exhaustive = true
				}
			}
		}
		if arm.guard != nil {
			guard := tc.expr(arm.guard, child, typeBasic("bool"))
			tc.require(arm.guard, guard, typeBasic("bool"), " in match guard")
		}
		if len(arm.body) == 0 && result.kind == kindMap {
			arm.body = []statement{{kind: "expr", pos: arm.pos, value: &expr{kind: "map", pos: arm.pos}}}
		}
		actual, exits := tc.blockValue(arm.body, child, result, arm.pos, "match arm")
		arm.flow = exits
		flow |= exits
		if isVoidType(want) || exits&flowNormal == 0 || actual.IsZero() || isVoidType(actual) {
			continue
		}
		if result.IsZero() {
			result = actual
		} else {
			tc.checkValue(arm.body[len(arm.body)-1].pos, actual, result, " in match arm")
		}
	}
	if !exhaustive && !patternError && !subject.IsZero() {
		var missing []string
		switch {
		case optional:
			if !seenNil {
				missing = append(missing, "nil")
			}
			if !seenSome {
				missing = append(missing, "Some")
			}
		case enum != nil:
			for _, v := range enum.variants {
				if !seen[v.name] && !tc.enumVariantCovered(subject, v, e.arms) {
					missing = append(missing, enum.name+"."+v.name)
				}
			}
		default:
			tc.diags.reportCode(e.pos, "gofa.non-exhaustive-match", "non-exhaustive match: missing _")
		}
		if len(missing) > 0 {
			tc.diags.reportCode(e.pos, "gofa.non-exhaustive-match", "non-exhaustive match: missing %s", strings.Join(missing, ", "))
		}
	}
	e.branchFlow = flow
	if flow&flowNormal == 0 && want.IsZero() {
		return typeVoid()
	}
	return result
}

func (tc *typeChecker) enumVariantCovered(subject Type, v variant, arms []matchArm) bool {
	found := false
	var argPatterns []*pattern
	for i := range arms {
		arm := &arms[i]
		if arm.guard != nil || arm.pattern == nil || arm.pattern.kind != patternEnum {
			continue
		}
		if arm.pattern.owner != subject.String() || arm.pattern.variant != v.name || len(arm.pattern.args) != len(v.fields) {
			continue
		}
		found = true
		if len(v.fields) == 1 {
			argPatterns = append(argPatterns, arm.pattern.args[0])
		} else if tc.patternsIrrefutable(arm.pattern.args) {
			return true
		}
	}
	if !found {
		return false
	}
	if len(v.fields) == 0 {
		return true
	}
	if len(v.fields) == 1 {
		return tc.patternsCoverType(v.fields[0].typ, argPatterns)
	}
	return false
}

func (tc *typeChecker) patternsCoverType(t Type, pats []*pattern) bool {
	for _, p := range pats {
		if tc.patternIrrefutable(p) {
			return true
		}
	}
	if t.IsZero() {
		return false
	}
	if elem, ok := t.OptionalElem(); ok {
		hasNil := false
		var some []*pattern
		for _, p := range pats {
			switch p.kind {
			case patternNil:
				hasNil = true
			case patternSome:
				some = append(some, p.elem)
			}
		}
		return hasNil && tc.patternsCoverType(elem, some)
	}
	if enum := tc.c.syms.lookupEnum(t.String()); enum != nil {
		for _, v := range enum.variants {
			found := false
			covered := false
			var args []*pattern
			for _, p := range pats {
				if p.kind != patternEnum || p.owner != t.String() || p.variant != v.name || len(p.args) != len(v.fields) {
					continue
				}
				found = true
				if len(v.fields) == 1 {
					args = append(args, p.args[0])
				} else if tc.patternsIrrefutable(p.args) {
					covered = true
				}
			}
			if !found {
				return false
			}
			if len(v.fields) == 0 {
				continue
			}
			if len(v.fields) == 1 {
				if !tc.patternsCoverType(v.fields[0].typ, args) {
					return false
				}
				continue
			}
			if !covered {
				return false
			}
		}
		return true
	}
	return false
}

func (tc *typeChecker) patternsIrrefutable(ps []*pattern) bool {
	for _, p := range ps {
		if !tc.patternIrrefutable(p) {
			return false
		}
	}
	return true
}

func (tc *typeChecker) patternIrrefutable(p *pattern) bool {
	if p == nil {
		return false
	}
	switch p.kind {
	case patternWildcard, patternBinding:
		return true
	case patternRecord:
		for _, f := range p.fields {
			if !tc.patternIrrefutable(f.pattern) {
				return false
			}
		}
		return true
	default:
		return false
	}
}

func (tc *typeChecker) checkPattern(p *pattern, subject Type, child *typedScope) bool {
	if p == nil {
		return true
	}
	switch p.kind {
	case patternWildcard:
		return true
	case patternBinding:
		if p.name != "" && p.name != "_" {
			child.declare(p.name, subject, false)
		}
		return true
	case patternLiteral:
		ok := true
		for _, lit := range p.literals {
			lt := literalPatternType(lit)
			if !tc.patternCompatible(lt, subject) {
				tc.diags.reportCode(p.pos, "gofa.semantic-error", "cannot use %s as %s in match pattern", lt, subject)
				ok = false
			}
		}
		return ok
	case patternNil:
		if !subject.IsZero() && !subject.IsOptional() {
			tc.diags.reportCode(p.pos, "gofa.semantic-error", "nil pattern requires optional value, got %s", subject)
			return false
		}
		return true
	case patternSome:
		if subject.IsZero() {
			return true
		}
		elem, optional := subject.OptionalElem()
		if !optional {
			tc.diags.reportCode(p.pos, "gofa.semantic-error", "Some pattern requires optional value, got %s", subject)
			return false
		}
		return tc.checkPattern(p.elem, elem, child)
	case patternEnum:
		if subject.IsZero() {
			return true
		}
		enum := tc.c.syms.lookupEnum(subject.String())
		if enum == nil || p.owner != subject.String() {
			tc.diags.reportCode(p.pos, "gofa.semantic-error", "expected pattern for %s", subject)
			return false
		}
		v := enum.find(p.variant)
		if v.tag == 0 || len(v.fields) != len(p.args) {
			tc.diags.reportCode(p.pos, "gofa.semantic-error", "invalid pattern %s.%s", enum.name, p.variant)
			return false
		}
		p.resolvedVariant = v
		ok := true
		for i, arg := range p.args {
			if !tc.checkPattern(arg, v.fields[i].typ, child) {
				ok = false
			}
		}
		return ok
	case patternRecord:
		if subject.IsZero() {
			return true
		}
		rec, b := tc.c.recordType(subject)
		if rec == nil {
			tc.diags.reportCode(p.pos, "gofa.semantic-error", "record pattern %s requires a struct, got %s", p.owner, subject)
			return false
		}
		if p.owner != rec.name && p.owner != simpleTypeName(rec.name) {
			tc.diags.reportCode(p.pos, "gofa.semantic-error", "record pattern %s does not match %s", p.owner, subject)
			return false
		}
		p.resolvedRecord = rec
		ok := true
		seenFields := map[string]bool{}
		for i := range p.fields {
			pf := &p.fields[i]
			if seenFields[pf.name] {
				tc.diags.reportCode(pf.pos, "gofa.semantic-error", "duplicate field %s in pattern", pf.name)
				ok = false
				continue
			}
			seenFields[pf.name] = true
			found := -1
			for j := range rec.fields {
				if rec.fields[j].name == pf.name {
					found = j
					break
				}
			}
			if found < 0 {
				tc.diags.reportCode(pf.pos, "gofa.semantic-error", "unknown field %s in pattern %s", pf.name, rec.name)
				ok = false
				continue
			}
			f := &rec.fields[found]
			if strings.Contains(rec.name, ".") && !f.public {
				tc.diags.reportCode(pf.pos, "gofa.semantic-error", "private field %s", pf.name)
				ok = false
				continue
			}
			pf.field = f
			pf.typ = b.apply(f.typ)
			if !tc.checkPattern(pf.pattern, pf.typ, child) {
				ok = false
			}
		}
		return ok
	}
	return true
}

func literalPatternType(lit string) Type {
	if strings.HasPrefix(lit, "\"") || strings.HasPrefix(lit, "`") {
		return typeBasic("string")
	}
	if isRuneLiteralAtom(lit) {
		return typeBasic("rune")
	}
	if lit == "true" || lit == "false" {
		return typeBasic("bool")
	}
	if isFloatLiteralAtom(lit) {
		return typeBasic("float64")
	}
	return typeBasic("int")
}

func (tc *typeChecker) patternCompatible(lit, subject Type) bool {
	if subject.IsZero() {
		return true
	}
	if subject.Equal(lit) {
		return true
	}
	if (lit.IsNamed("int") || lit.IsNamed("rune")) && tc.isNumericType(subject) {
		return true
	}
	if lit.IsNamed("float64") && tc.basicInfo(subject)&types.IsFloat != 0 {
		return true
	}
	if lit.IsNamed("string") && tc.isStringType(subject) {
		return true
	}
	if lit.IsNamed("bool") && tc.isBoolType(subject) {
		return true
	}
	return false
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

func (tc *typeChecker) binaryExpr(e *expr, scope *typedScope, want Type) Type {
	if e.left == nil {
		switch e.atom {
		case "!":
			rt := tc.expr(e.right, scope, Type{})
			if rt.IsZero() || isVoidType(rt) {
				if isVoidType(rt) {
					tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
				}
				return Type{}
			}
			if tc.isBoolType(rt) {
				return typeBasic("bool")
			}
			if tc.overloadedUnary(e, scope, rt) {
				return e.typ
			}
			tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "cannot use %s as bool after !", rt)
			return Type{}
		case "-":
			target := want
			if elem, ok := target.OptionalElem(); ok {
				target = elem
			}
			var rt Type
			if tc.isNumericType(target) {
				rt = tc.expr(e.right, scope, target)
			} else {
				rt = tc.expr(e.right, scope, Type{})
			}
			if rt.IsZero() || isVoidType(rt) {
				if isVoidType(rt) {
					tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
				}
				return Type{}
			}
			if tc.isNumericType(rt) {
				if tc.isNumericType(target) && isNumericLiteralExpr(e.right) && rt.Equal(target) {
					return target
				}
				return rt
			}
			if tc.overloadedUnary(e, scope, rt) {
				return e.typ
			}
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "operator - not defined on %s", rt)
			return Type{}
		}
	}
	op := e.atom
	switch op {
	case "&&", "||":
		lt := tc.expr(e.left, scope, typeBasic("bool"))
		tc.require(e.left, lt, typeBasic("bool"), " in "+op)
		rt := tc.expr(e.right, scope, typeBasic("bool"))
		tc.require(e.right, rt, typeBasic("bool"), " in "+op)
		return typeBasic("bool")
	case "??":
		e.left.keepOptional = true
		lt := tc.expr(e.left, scope, Type{})
		if lt.IsZero() {
			tc.expr(e.right, scope, Type{})
			return Type{}
		}
		if isVoidType(lt) {
			tc.diags.reportCode(e.left.pos, "gofa.semantic-error", "expression has no value")
			tc.expr(e.right, scope, Type{})
			return Type{}
		}
		elem, ok := lt.OptionalElem()
		if !ok {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "?? requires optional value")
			tc.expr(e.right, scope, Type{})
			return Type{}
		}
		if e.right != nil && e.right.kind == "raise" {
			tc.raiseExpr(e.right, scope)
			return elem
		}
		rt := tc.expr(e.right, scope, elem)
		if isVoidType(rt) {
			tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(e.right, rt, elem, " in ??")
		}
		return elem
	case "==", "!=":
		if isNilExpr(e.right) {
			e.left.keepOptional = true
			lt := tc.expr(e.left, scope, Type{})
			if !lt.IsOptional() && !lt.IsZero() {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "nil requires an optional type")
			}
			return typeBasic("bool")
		}
		if isNilExpr(e.left) {
			e.right.keepOptional = true
			rt := tc.expr(e.right, scope, Type{})
			if !rt.IsOptional() && !rt.IsZero() {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "nil requires an optional type")
			}
			return typeBasic("bool")
		}
	}
	if op == "==" || op == "!=" || op == "<" || op == "<=" || op == ">" || op == ">=" || op == "+" || op == "-" || op == "*" || op == "/" || op == "%" {
		return tc.binaryWithOperators(e, scope, op)
	}
	return Type{}
}

func (tc *typeChecker) hasOperator(t Type, op string, unary bool) (*function, bool) {
	if t.IsZero() || isVoidType(t) {
		return nil, false
	}
	owner := tc.constraintOf(t)
	rec, _ := tc.c.recordType(owner)
	if rec == nil {
		return nil, false
	}
	f := tc.c.syms.lookupFunction(rec.name + "." + operatorKey(op, unary))
	if f == nil || f.operator == "" || f.unary != unary || f.operator != op {
		return nil, false
	}
	return f, true
}

func (tc *typeChecker) overloadedUnary(e *expr, scope *typedScope, rt Type) bool {
	f, ok := tc.hasOperator(rt, e.atom, true)
	if !ok {
		return false
	}
	e.opTarget = f
	e.opUnary = true
	e.call = &callResolution{kind: callGofaOperator}
	result := tc.resultOfCall(f, e.pos, bindings{})
	e.typ = tc.finishCall(e, scope, result, f.throws, f.name)
	return true
}

func (tc *typeChecker) binaryWithOperators(e *expr, scope *typedScope, op string) Type {
	rightReceiver := func(rt, lt Type, leftDone bool) (Type, bool) {
		f, ok := tc.hasOperator(rt, op, false)
		if !ok {
			return Type{}, false
		}
		param := f.params[0].typ
		if !leftDone {
			lt = tc.expr(e.left, scope, param)
		}
		if lt.IsNamed("int") && param.IsNamed("int64") {
			e.left.widenInt = true
			lt = param
		}
		if lt.IsZero() || isVoidType(lt) {
			if isVoidType(lt) {
				tc.diags.reportCode(e.left.pos, "gofa.semantic-error", "expression has no value")
			}
			return Type{}, true
		}
		tc.require(e.left, lt, param, " in "+op)
		e.opTarget = f
		e.opUnary = false
		e.opSwapped = true
		e.call = &callResolution{kind: callGofaOperator, args: []callArg{{typ: param, mode: argValue}}}
		result := tc.resultOfCall(f, e.pos, bindings{})
		return tc.finishCall(e, scope, result, f.throws, f.name), true
	}

	leftLit := isNumericLiteralExpr(e.left)
	if leftLit {
		rt := tc.expr(e.right, scope, Type{})
		if rt.IsZero() || isVoidType(rt) {
			if isVoidType(rt) {
				tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
			}
			return Type{}
		}
		if out, ok := rightReceiver(rt, Type{}, false); ok {
			return out
		}
		if isNumericLiteralExpr(e.right) {
			if isFloatLiteralExpr(e.left) || isFloatLiteralExpr(e.right) {
				want := typeBasic("float64")
				lt := tc.expr(e.left, scope, want)
				rt = tc.expr(e.right, scope, want)
				return tc.builtinBinary(e, op, lt, rt)
			}
			lt := tc.expr(e.left, scope, Type{})
			return tc.builtinBinary(e, op, lt, rt)
		}
		lt := tc.expr(e.left, scope, Type{})
		if tc.isNumericType(rt) {
			lt = tc.expr(e.left, scope, rt)
		}
		return tc.builtinBinary(e, op, lt, rt)
	}

	lt := tc.expr(e.left, scope, Type{})
	if lt.IsZero() || isVoidType(lt) {
		if isVoidType(lt) {
			tc.diags.reportCode(e.left.pos, "gofa.semantic-error", "expression has no value")
		}
		tc.expr(e.right, scope, Type{})
		return Type{}
	}
	if f, ok := tc.hasOperator(lt, op, false); ok {
		param := f.params[0].typ
		rt := tc.expr(e.right, scope, param)
		if rt.IsNamed("int") && param.IsNamed("int64") {
			e.right.widenInt = true
			rt = param
		}
		if rt.IsZero() || isVoidType(rt) {
			if isVoidType(rt) {
				tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
			}
			return Type{}
		}
		tc.require(e.right, rt, param, " in "+op)
		e.opTarget = f
		e.opUnary = false
		e.call = &callResolution{kind: callGofaOperator, args: []callArg{{typ: param, mode: argValue}}}
		result := tc.resultOfCall(f, e.pos, bindings{})
		return tc.finishCall(e, scope, result, f.throws, f.name)
	}
	var rt Type
	if isNumericLiteralExpr(e.right) && tc.isNumericType(lt) {
		rt = tc.expr(e.right, scope, lt)
	} else {
		rt = tc.expr(e.right, scope, Type{})
	}
	if rt.IsZero() || isVoidType(rt) {
		if isVoidType(rt) {
			tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
		}
		return Type{}
	}
	if lt.IsNamed("int") && rt.IsNamed("int64") {
		e.left.widenInt = true
		lt = rt
	} else if rt.IsNamed("int") && lt.IsNamed("int64") {
		e.right.widenInt = true
		rt = lt
	}
	if out, ok := rightReceiver(rt, lt, true); ok {
		return out
	}
	return tc.builtinBinary(e, op, lt, rt)
}

func (tc *typeChecker) builtinBinary(e *expr, op string, lt, rt Type) Type {
	if e.handler != "" {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "operator %s does not throw", op)
	}
	switch op {
	case "==", "!=":
		if lt.IsZero() || rt.IsZero() || isVoidType(lt) || isVoidType(rt) {
			if isVoidType(lt) || isVoidType(rt) {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "expression has no value")
			}
			return typeBasic("bool")
		}
		if !tc.comparableOperands(lt, rt) {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot compare %s and %s with %s", lt, rt, op)
		}
		return typeBasic("bool")
	case "<", "<=", ">", ">=":
		if lt.IsZero() || rt.IsZero() || isVoidType(lt) || isVoidType(rt) {
			if isVoidType(lt) || isVoidType(rt) {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "expression has no value")
			}
			return typeBasic("bool")
		}
		if !lt.Equal(rt) || !tc.isOrderedType(lt) {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot compare %s and %s with %s", lt, rt, op)
		}
		return typeBasic("bool")
	case "+", "-", "*", "/", "%":
		if lt.IsZero() || rt.IsZero() || isVoidType(lt) || isVoidType(rt) {
			if isVoidType(lt) || isVoidType(rt) {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "expression has no value")
			}
			return Type{}
		}
		if op == "+" && tc.isStringType(lt) && tc.isStringType(rt) {
			if !lt.Equal(rt) {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot use %s as %s in +", rt, lt)
				return Type{}
			}
			return lt
		}
		if tc.isNumericType(lt) && tc.isNumericType(rt) {
			if !lt.Equal(rt) {
				tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot use %s as %s in %s", rt, lt, op)
				return Type{}
			}
			return lt
		}
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot use %s as %s in %s", rt, lt, op)
		return Type{}
	}
	return Type{}
}

func (tc *typeChecker) binaryOperands(e *expr, scope *typedScope) (Type, Type) {
	if isNumericLiteralExpr(e.left) && isNumericLiteralExpr(e.right) {
		if isFloatLiteralExpr(e.left) || isFloatLiteralExpr(e.right) {
			want := typeBasic("float64")
			return tc.expr(e.left, scope, want), tc.expr(e.right, scope, want)
		}
		return tc.expr(e.left, scope, Type{}), tc.expr(e.right, scope, Type{})
	}
	if isNumericLiteralExpr(e.left) {
		rt := tc.expr(e.right, scope, Type{})
		if tc.isNumericType(rt) {
			lt := tc.expr(e.left, scope, rt)
			return lt, rt
		}
		lt := tc.expr(e.left, scope, Type{})
		return lt, rt
	}
	if isNumericLiteralExpr(e.right) {
		lt := tc.expr(e.left, scope, Type{})
		if tc.isNumericType(lt) {
			rt := tc.expr(e.right, scope, lt)
			return lt, rt
		}
		rt := tc.expr(e.right, scope, Type{})
		return lt, rt
	}
	lt, rt := tc.expr(e.left, scope, Type{}), tc.expr(e.right, scope, Type{})
	if lt.IsNamed("int") && rt.IsNamed("int64") {
		e.left.widenInt = true
		lt = rt
	} else if rt.IsNamed("int") && lt.IsNamed("int64") {
		e.right.widenInt = true
		rt = lt
	}
	return lt, rt
}

func isIntAtom(s string) bool {
	return len(s) > 0 && s[0] >= '0' && s[0] <= '9'
}

func isRuneLiteralAtom(s string) bool {
	return len(s) >= 2 && s[0] == '\''
}

func isFloatLiteralAtom(s string) bool {
	if !isIntAtom(s) {
		return false
	}
	if strings.HasPrefix(s, "0x") || strings.HasPrefix(s, "0X") || strings.HasPrefix(s, "0b") || strings.HasPrefix(s, "0B") || strings.HasPrefix(s, "0o") || strings.HasPrefix(s, "0O") {
		return false
	}
	return strings.ContainsAny(s, ".eE")
}

func isFloatLiteralExpr(e *expr) bool {
	if e == nil {
		return false
	}
	if e.kind == "" && e.base == nil && e.args == nil && e.left == nil && e.right == nil && isFloatLiteralAtom(e.atom) {
		return true
	}
	if e.kind == "" && e.left == nil && e.atom == "-" && isFloatLiteralExpr(e.right) {
		return true
	}
	return false
}

func isNumericLiteralExpr(e *expr) bool {
	if e == nil {
		return false
	}
	if e.kind == "" && e.base == nil && e.args == nil && e.left == nil && e.right == nil && isIntAtom(e.atom) {
		return true
	}
	if e.kind == "" && e.left == nil && e.atom == "-" && isNumericLiteralExpr(e.right) {
		return true
	}
	return false
}

func (tc *typeChecker) comparableOperands(lt, rt Type) bool {
	if lt.Equal(rt) {
		return tc.isComparable(lt)
	}
	if lt.IsOptional() || rt.IsOptional() {
		return false
	}
	if tc.isGoInterfaceType(lt) || tc.isGoInterfaceType(rt) || tc.isGofaInterfaceType(lt) || tc.isGofaInterfaceType(rt) {
		return tc.assignable(lt, rt) || tc.assignable(rt, lt)
	}
	return false
}

func (tc *typeChecker) callExpr(e *expr, scope *typedScope) Type {
	if e.safe && tc.isPackageExpr(e.base, scope) {
		tc.diags.reportCode(e.pos, CodeSemanticError, "?. requires optional receiver")
		return Type{}
	}
	if e.base == nil && e.atom == "channel" {
		return tc.channelCall(e, scope)
	}
	if e.base == nil {
		if b, ok := scope.lookup(e.atom); ok {
			if elem, optional := b.typ.OptionalElem(); optional {
				if _, ok := tc.goCallable(elem); ok {
					tc.diags.reportCode(e.pos, CodeSemanticError, "optional function %s requires if let or ?? before calling", e.atom)
					return Type{}
				}
			}
			if sig, ok := tc.goCallable(b.typ); ok {
				tc.c.use(e.atom, LocalSymbol, e.localDecl, e.atomPos, false, false)
				return tc.callGoValue(e, scope, sig, e.atom)
			}
			if params, result, ok := b.typ.Func(); ok {
				tc.c.use(e.atom, LocalSymbol, e.localDecl, e.atomPos, false, false)
				return tc.callFunctionValue(e, scope, params, result)
			}
		}
	}
	if e.base != nil && tc.isPackageExpr(e.base, scope) {
		pkg := e.base.atom
		if tc.c.local[pkg] {
			full := pkg + "." + e.atom
			if f := tc.c.syms.lookupFunction(full); f != nil {
				return tc.callGofaFree(e, scope, f)
			}
			tc.diags.reportCode(e.pos, "gofa.unknown-name", "unknown function %s", full)
			for _, a := range e.args {
				tc.expr(a, scope, Type{})
			}
			return Type{}
		}
		if p := tc.c.packages[pkg]; p != nil {
			switch obj := p.Scope().Lookup(e.atom).(type) {
			case *types.Func:
				if obj.Exported() {
					tc.resolveCall(e, callGoFunc)
					return tc.callGoSignature(e, scope, obj.Type().(*types.Signature), pkg+"."+e.atom)
				}
			case *types.Var:
				if _, ok := obj.Type().Underlying().(*types.Signature); ok && obj.Exported() {
					tc.diags.reportCode(e.pos, CodeSemanticError, "optional Go function %s.%s requires if let or ?? before calling", pkg, e.atom)
					return Type{}
				}
			case *types.TypeName:
				if obj.Exported() && goConversionTarget(obj.Type()) {
					return tc.callGoConversion(e, scope, obj.Type(), pkg+"."+e.atom)
				}
			}
		}
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}
	}
	if e.base != nil {
		return tc.methodCall(e, scope)
	}
	if f := tc.c.syms.lookupFunction(e.atom); f != nil {
		return tc.callGofaFree(e, scope, f)
	}
	if builtinFunctions[e.atom] || isNumericConversion(e.atom) {
		return tc.builtinCall(e, scope)
	}
	if b, ok := scope.lookup(e.atom); ok {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot call non-function %s of type %s", e.atom, b.typ)
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		return Type{}
	}
	tc.diags.reportCode(e.pos, "gofa.unknown-name", "unknown function %s", e.atom)
	for _, a := range e.args {
		tc.expr(a, scope, Type{})
	}
	return Type{}
}

func (tc *typeChecker) callFunctionValue(e *expr, scope *typedScope, params []Type, result Type) Type {
	tc.resolveCall(e, callFunctionValue)
	if len(e.types) > 0 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "not a generic function")
	}
	if len(e.args) != len(params) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected %d arguments for %s", len(params), e.atom)
	}
	for i, a := range e.args {
		if i >= len(params) {
			tc.expr(a, scope, Type{})
			continue
		}
		tc.planCallArg(e, i, params[i], argValue)
		actual := tc.expr(a, scope, params[i])
		if isVoidType(actual) {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
			continue
		}
		tc.require(a, actual, params[i], " in argument to "+e.atom)
	}
	return tc.finishCall(e, scope, result, false, e.atom)
}

func (tc *typeChecker) goCallable(t Type) (*types.Signature, bool) {
	// A Gofa function can have the same structural type as a Go function.
	// Only imported signatures use the Go error convention.
	if t.kind == kindFunc {
		sig, ok := t.origin.(*types.Signature)
		return sig, ok
	}
	if t.kind != kindNamed {
		return nil, false
	}
	gt := tc.goTypeOf(t)
	if gt == nil {
		return nil, false
	}
	sig, ok := types.Unalias(gt).Underlying().(*types.Signature)
	if !ok {
		return nil, false
	}
	return sig, true
}

func (tc *typeChecker) callGofaFree(e *expr, scope *typedScope, f *function) Type {
	if e.target == nil {
		pos := e.atomPos
		if e.base != nil {
			pos = e.namePos
		}
		tc.c.use(e.atom, FunctionSymbol, f.namePos, pos, f.public, false)
	}
	e.target = f
	tc.resolveCall(e, callGofaFree)
	tc.orderNamed(e, f.params)
	if f.owner == "" && len(f.generic) > 0 {
		return tc.callGeneric(e, scope, f, bindings{})
	}
	if len(e.types) > 0 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "not a generic function")
	}
	tc.checkFixedArgs(e, scope, f.params, f.name)
	result := tc.resultOfCall(f, e.pos, bindings{})
	return tc.finishCall(e, scope, result, f.throws, f.name)
}

func (tc *typeChecker) checkFixedArgs(e *expr, scope *typedScope, params []param, name string) {
	if len(e.args) != len(params) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected %d arguments for %s", len(params), name)
	}
	for i, a := range e.args {
		if i >= len(params) {
			tc.expr(a, scope, Type{})
			continue
		}
		p := params[i]
		if a == nil {
			tc.planCallArg(e, i, p.typ, argValue)
			continue
		}
		mode := argValue
		if a.mutable {
			mode = argPointer
		}
		tc.planCallArg(e, i, p.typ, mode)
		if p.mutable != a.mutable {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "mut argument must match mut parameter")
		}
		actual := tc.expr(a, scope, p.typ)
		if isVoidType(actual) {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(a, actual, p.typ, " in argument to "+name)
		}
		if a.mutable && p.mutable {
			tc.requireMutable(a, scope)
		}
	}
}

func (tc *typeChecker) hasUnresolved(want Type, b bindings) bool {
	for name, actual := range b {
		if actual.IsZero() && want.ContainsName(name) {
			return true
		}
	}
	return false
}

func (tc *typeChecker) callGeneric(e *expr, scope *typedScope, f *function, b bindings) Type {
	if len(e.types) > 0 && len(e.types) != len(f.generic) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "wrong type argument count for %s", f.name)
	}
	validated := map[string]bool{}
	for _, arg := range e.types {
		tc.validateTypeSeen(arg, e.pos, validated)
	}
	for i, tp := range f.generic {
		if i < len(e.types) {
			b[tp.name] = e.types[i]
		} else {
			b[tp.name] = Type{}
		}
	}
	if len(e.args) != len(f.params) {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected %d arguments for %s", len(f.params), f.name)
	}
	startErrors := len(tc.diags.items)
	inferPos := map[string]scanner.Position{}
	for i, a := range e.args {
		if i >= len(f.params) {
			if a != nil {
				tc.expr(a, scope, Type{})
			}
			continue
		}
		if a == nil {
			continue
		}
		p := f.params[i]
		if p.mutable != a.mutable {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "mut argument must match mut parameter")
		}
		want := b.apply(p.typ)
		if tc.hasUnresolved(want, b) {
			want = Type{}
		}
		actual := tc.expr(a, scope, want)
		if isVoidType(actual) {
			tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(a, actual, want, " in argument to "+f.name)
		}
		if a.mutable && p.mutable {
			tc.requireMutable(a, scope)
		}
		if !actual.IsZero() && !isVoidType(actual) {
			wasUnbound := map[string]bool{}
			for _, tp := range f.generic {
				if b[tp.name].IsZero() {
					wasUnbound[tp.name] = true
				}
			}
			b.infer(p.typ, actual)
			for _, tp := range f.generic {
				if wasUnbound[tp.name] && !b[tp.name].IsZero() {
					if _, ok := inferPos[tp.name]; !ok {
						inferPos[tp.name] = a.pos
					}
				}
			}
		}
	}
	if len(e.args) == len(f.params) {
		for i, tp := range f.generic {
			concrete := b[tp.name]
			if concrete.IsZero() {
				if len(tc.diags.items) == startErrors {
					tc.diags.reportCode(e.pos, "gofa.semantic-error", "cannot infer %s; provide explicit type arguments", tp.name)
				}
				continue
			}
			constraint := b.apply(tp.typ)
			if ok, reason := tc.satisfiesConstraint(concrete, constraint); !ok {
				msg := fmt.Sprintf("%s does not satisfy %s", concrete, constraint)
				if reason != "" {
					msg += " (" + reason + ")"
				}
				pos := e.pos
				if i < len(e.types) && e.types[i].pos.IsValid() {
					pos = e.types[i].pos
				} else if p, ok := inferPos[tp.name]; ok && p.IsValid() {
					pos = p
				}
				tc.diags.reportCode(pos, "gofa.semantic-error", msg)
			}
		}
	}
	for i, a := range e.args {
		if i >= len(f.params) || a == nil {
			if i < len(f.params) {
				tc.planCallArg(e, i, b.apply(f.params[i].typ), argValue)
			}
			continue
		}
		mode := argValue
		if a.mutable {
			mode = argPointer
		}
		tc.planCallArg(e, i, b.apply(f.params[i].typ), mode)
	}
	for _, p := range f.params {
		tc.validateTypeSeen(b.apply(p.typ), e.pos, validated)
	}
	e.instance = b
	result := tc.resultOfCall(f, e.pos, b)
	tc.validateTypeSeen(result, e.pos, validated)
	return tc.finishCall(e, scope, result, f.throws, f.name)
}

func (tc *typeChecker) finishCall(e *expr, scope *typedScope, result Type, throws bool, name string) Type {
	noResult := result.IsZero() || isVoidType(result)
	if e.call == nil {
		e.call = &callResolution{}
	}
	if e.call.kind != callGofaOperator && len(e.call.args) != len(e.args) {
		e.call.args = make([]callArg, len(e.args))
	}
	e.call.throws = throws
	if noResult {
		e.call.result = Type{}
	} else {
		e.call.result = result
	}
	if e.async {
		if throws || !noResult {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "go requires a non-throwing function without results")
			return typeVoid()
		}
	}
	if e.handler != "" && !throws {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "%s does not throw", name)
	}
	if throws && e.handler == "" && e != tc.discardCall {
		canPropagate := tc.current != nil && tc.current.throws && tc.cleanup == 0 && !e.deferred
		if canPropagate {
			tc.current.propagates = true
		}
		if !canPropagate {
			message := "unhandled error from %s; declare throws or use a catch block"
			if e.deferred || tc.cleanup > 0 {
				message = "unhandled error from %s; deferred cleanup requires a catch block or discard"
			}
			d := tc.diags.reportCode(e.pos, CodeUnhandledError, message, name)
			if e == tc.statementCall || e.deferred {
				d.CatchOffset = e.callEnd
			}
		}
	}
	if e.handler != "" {
		yield := result
		if noResult || (e == tc.statementCall || e.deferred) && e.discardRecovery() {
			yield = Type{}
		}
		tc.recovery(e, scope, yield)
	}
	if noResult {
		return typeVoid()
	}
	return result
}

func (tc *typeChecker) recovery(e *expr, scope *typedScope, yield Type) {
	child := newTypedScope(scope)
	if e.handler != "" {
		child.declare(e.handler, typeBasic("error"), false)
	}
	prevCleanup := tc.cleanup
	if e.deferred {
		tc.cleanup++
	}
	flow, yielded := tc.blockWithYield(e.recovery, child, yield)
	tc.cleanup = prevCleanup
	if !yield.IsZero() && !yielded && flow != flowReturn {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "catch must yield a value or exit the function")
	}
}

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

func (tc *typeChecker) channelCall(e *expr, scope *typedScope) Type {
	call := tc.resolveCall(e, callChannel)
	if len(e.types) != 1 || len(e.args) > 1 || e.handler != "" || e.async || e.deferred {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected channel<T>(capacity)")
		for _, a := range e.args {
			tc.expr(a, scope, Type{})
		}
		if len(e.types) != 1 {
			return Type{}
		}
	}
	if len(e.types) == 1 {
		tc.validateTypeSeen(e.types[0], e.pos, map[string]bool{})
	}
	if len(e.args) == 1 {
		tc.planCallArg(e, 0, typeBasic("int"), argValue)
		actual := tc.expr(e.args[0], scope, typeBasic("int"))
		tc.require(e.args[0], actual, typeBasic("int"), " in channel capacity")
	}
	call.result = typeChan(chanBoth, e.types[0])
	call.throws = false
	return call.result
}

func (tc *typeChecker) builtinCall(e *expr, scope *typedScope) Type {
	tc.resolveCall(e, callBuiltin)
	if target, ok := numericConversionName(e.atom); ok {
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for %s", e.atom)
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			if !tc.isNumericType(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot convert %s to %s", actual, e.atom)
			}
		}
		return tc.finishCall(e, scope, typeBasic(target), false, e.atom)
	}
	switch e.atom {
	case "typeAs":
		if len(e.types) != 1 || len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected typeAs<T>(value)")
			return Type{}
		}
		target := e.types[0]
		tc.validateTypeSeen(target, e.pos, map[string]bool{})
		if target.IsOptional() || isVoidType(target) {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "typeAs requires a non-optional value type")
			return Type{}
		}
		input := tc.expr(e.args[0], scope, Type{})
		if !input.IsZero() && !input.IsNamed("any") {
			tc.diags.reportCode(e.args[0].pos, "gofa.semantic-error", "typeAs requires an any value, got %s", input)
		}
		tc.planCallArg(e, 0, typeBasic("any"), argValue)
		if goNilableType(tc.goTypeOf(target)) {
			e.call.resultMode = goCheckPayload
		}
		return tc.finishCall(e, scope, typeOptional(target), false, e.atom)
	case "channel":
		return tc.channelCall(e, scope)
	case "println":
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if isVoidType(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "expression has no value")
			}
		}
		return tc.finishCall(e, scope, Type{}, false, "println")
	case "close":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for close")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if len(e.args) == 1 {
				dir, _, ok := actual.ChanInfo()
				if !actual.IsZero() && (!ok || dir == chanRecv) {
					tc.diags.reportCode(a.pos, "gofa.semantic-error", "close requires a writable channel")
				}
			}
		}
		return tc.finishCall(e, scope, Type{}, false, "close")
	case "error":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for error")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, typeBasic("string"))
			tc.require(a, actual, typeBasic("string"), " in argument to error")
		}
		return tc.finishCall(e, scope, typeBasic("error"), false, "error")
	case "wrap":
		if len(e.args) != 2 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 2 arguments for wrap")
		}
		for i, a := range e.args {
			if i == 0 {
				actual := tc.expr(a, scope, typeBasic("error"))
				tc.require(a, actual, typeBasic("error"), " in argument to wrap")
			} else if i == 1 {
				actual := tc.expr(a, scope, typeBasic("string"))
				tc.require(a, actual, typeBasic("string"), " in argument to wrap")
			} else {
				tc.expr(a, scope, Type{})
			}
		}
		return tc.finishCall(e, scope, typeBasic("error"), false, "wrap")
	case "bytes":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for bytes")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			ok := false
			if tc.isStringType(actual) {
				ok = true
			} else if elem, ok2 := actual.ListElem(); ok2 && elem.IsNamed("byte") {
				ok = true
			}
			if !ok {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot convert %s to bytes", actual)
			}
		}
		return tc.finishCall(e, scope, typeList(typeBasic("byte")), false, "bytes")
	case "string":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for string")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			ok := tc.isStringType(actual)
			if elem, ok2 := actual.ListElem(); ok2 && (elem.IsNamed("byte") || elem.IsNamed("uint8") || elem.IsNamed("int") || elem.IsNamed("int32") || elem.IsNamed("rune")) {
				ok = true
			}
			if tc.isNumericType(actual) {
				ok = true
			}
			if !ok {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot convert %s to string", actual)
			}
		}
		return tc.finishCall(e, scope, typeBasic("string"), false, "string")
	case "bool":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for bool")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			if !tc.isBoolType(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "cannot convert %s to bool", actual)
			}
		}
		return tc.finishCall(e, scope, typeBasic("bool"), false, "bool")
	case "len":
		if len(e.args) != 1 {
			tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected 1 argument for len")
		}
		for _, a := range e.args {
			actual := tc.expr(a, scope, Type{})
			if actual.IsZero() || isVoidType(actual) {
				continue
			}
			if !tc.lenSupported(actual) {
				tc.diags.reportCode(a.pos, "gofa.semantic-error", "invalid argument to len: %s", actual)
			}
		}
		return tc.finishCall(e, scope, typeBasic("int"), false, "len")
	}
	tc.diags.reportCode(e.pos, "gofa.unknown-name", "unknown function %s", e.atom)
	return Type{}
}

func (tc *typeChecker) lenSupported(t Type) bool {
	if _, ok := t.ListElem(); ok {
		return true
	}
	if _, _, ok := t.MapKeyVal(); ok {
		return true
	}
	if tc.isStringType(t) {
		return true
	}
	if _, _, ok := t.ChanInfo(); ok {
		return true
	}
	if gt := tc.c.lookupType(t); gt != nil {
		switch u := gt.Underlying().(type) {
		case *types.Slice, *types.Map, *types.Chan, *types.Array:
			return true
		case *types.Basic:
			return u.Info()&types.IsString != 0
		case *types.Pointer:
			_, ok := u.Elem().Underlying().(*types.Array)
			return ok
		}
	}
	return false
}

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

func (tc *typeChecker) withLambdaContext(result Type, resultKnown bool, allowThrows bool, check func()) bool {
	prev := tc.current
	prevCleanup, prevLoops, prevDiscard, prevStmt := tc.cleanup, tc.loopDepth, tc.discardCall, tc.statementCall
	ctx := &funcCheckCtx{
		f:           &function{name: "lambda", explicit: resultKnown, result: result},
		result:      result,
		resultKnown: resultKnown,
		explicit:    resultKnown,
	}
	if prev != nil {
		ctx.generics = prev.generics
	}
	ctx.throws = allowThrows
	tc.current, tc.cleanup, tc.loopDepth, tc.discardCall, tc.statementCall = ctx, 0, 0, nil, nil
	check()
	tc.current, tc.cleanup, tc.loopDepth, tc.discardCall, tc.statementCall = prev, prevCleanup, prevLoops, prevDiscard, prevStmt
	return ctx.propagates
}

func (tc *typeChecker) callbackLambda(e *expr, elem Type, scope *typedScope, want Type) Type {
	if e == nil || e.kind != "lambda" {
		pos := scanner.Position{}
		if e != nil {
			pos = e.pos
		}
		tc.diags.reportCode(pos, "gofa.semantic-error", "expected arrow lambda")
		if e != nil {
			tc.expr(e, scope, Type{})
		}
		return Type{}
	}
	names := lambdaParamNames(e)
	if len(names) != 1 {
		tc.diags.reportCode(e.pos, "gofa.semantic-error", "expected arrow lambda")
		return Type{}
	}
	child := newTypedScope(scope)
	child.declare(names[0], elem, false)
	var actual Type
	propagates := tc.withLambdaContext(want, !want.IsZero(), true, func() {
		actual = tc.expr(e.right, child, want)
	})
	e.throws = propagates
	if !want.IsZero() {
		if isVoidType(actual) {
			tc.diags.reportCode(e.right.pos, "gofa.semantic-error", "expression has no value")
		} else {
			tc.require(e.right, actual, want, " in lambda")
		}
	}
	return actual
}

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

// collectionPath names a mutable collection expression in the same simple
// form code generation uses for its iteration guard.
func collectionPath(e *expr) string {
	if e == nil {
		return ""
	}
	if e.base != nil {
		if e.args != nil || e.safe || e.kind != "" {
			return ""
		}
		base := collectionPath(e.base)
		if base == "" {
			return ""
		}
		return base + "." + e.atom
	}
	if e.kind == "" && e.args == nil && e.left == nil && e.right == nil && e.atom != "" {
		return e.atom
	}
	return ""
}

func (tc *typeChecker) require(e *expr, actual, want Type, context string) bool {
	if e == nil {
		return tc.checkValue(scanner.Position{}, actual, want, context)
	}
	return tc.checkValue(e.pos, actual, want, context)
}

func (tc *typeChecker) checkValue(pos scanner.Position, actual, want Type, context string) bool {
	if want.IsZero() || actual.IsZero() {
		return true
	}
	if isVoidType(actual) {
		tc.diags.reportCode(pos, "gofa.semantic-error", "cannot use () as %s%s", want, context)
		return false
	}
	if isVoidType(want) {
		return true
	}
	if tc.assignable(actual, want) {
		return true
	}
	if tc.isGofaInterfaceType(want) {
		if ok, missing := tc.implementsGofaInterface(actual, want); !ok {
			suffix := ""
			if missing != "" {
				suffix = " (missing method " + missing + ")"
			}
			tc.diags.reportCode(pos, "gofa.semantic-error", "cannot use %s as %s%s: %s does not implement %s%s", actual, want, context, actual, want, suffix)
			return false
		}
	}
	tc.diags.reportCode(pos, "gofa.semantic-error", "cannot use %s as %s%s", actual, want, context)
	return false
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
