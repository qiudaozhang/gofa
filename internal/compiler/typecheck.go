package compiler

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"text/scanner"
)

type typedBinding struct {
	local   *localCandidate
	present bool
	typ     Type
	mutable bool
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
