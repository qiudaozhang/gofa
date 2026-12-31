package compiler

import (
	"go/types"
	"strings"
	"text/scanner"
)

type localScope struct {
	parent     *localScope
	names      map[string]scanner.Position
	start, end int
}

func newScope(parent *localScope, start, end int) *localScope {
	return &localScope{parent: parent, names: map[string]scanner.Position{}, start: start, end: end}
}

func (s *localScope) lookup(name string) (scanner.Position, bool) {
	for cur := s; cur != nil; cur = cur.parent {
		if pos, ok := cur.names[name]; ok {
			return pos, true
		}
	}
	return scanner.Position{}, false
}
func (s *localScope) has(name string) bool { _, ok := s.lookup(name); return ok }

// validator resolves local names and top-level references before code
// generation. It recovers after each problem to report as many errors as
// possible in one pass.
type validator struct {
	c         *compiler
	diags     collector
	generics  map[string]Type
	typeSites map[string]scanner.Position
}

var builtinFunctions = map[string]bool{
	"close": true, "println": true, "error": true, "wrap": true,
	"bytes": true, "string": true, "int": true, "bool": true,
	"len": true, "channel": true, "typeAs": true,
}

func validateProgram(prog program, c *compiler) error {
	v := &validator{c: c}
	v.declarations(prog)
	for _, f := range prog.funcs {
		v.function(f)
	}
	return v.diags.err()
}

func (v *validator) declare(scope *localScope, name string, pos scanner.Position) {
	v.declareFrom(scope, name, pos, scope.start, false)
}

func (v *validator) declareFrom(scope *localScope, name string, pos scanner.Position, from int, shorthand bool) {
	if name == "" || name == "_" {
		return
	}
	if _, exists := scope.names[name]; exists {
		v.diags.reportCode(pos, "gofa.duplicate-declaration", "duplicate declaration of %s", name)
		return
	}
	if from < scope.start {
		from = scope.start
	}
	scope.names[name] = pos
	v.c.useLocal(name, pos, from, scope.end, shorthand)
}

func (v *validator) function(f *function) {
	scope := newScope(nil, f.bodyStart, f.bodyEnd)
	v.signatureBindings(f)
	if f.owner != "" {
		scope.names["self"] = scanner.Position{} // implicit receiver has no source token
	}
	for _, p := range f.params {
		if p.defaultExpr != nil {
			v.expr(p.defaultExpr, scope)
		}
		v.declare(scope, p.name, p.pos)
	}
	prevGenerics := v.generics
	v.generics = map[string]Type{}
	for _, gp := range f.generic {
		v.generics[gp.name] = gp.typ
	}
	if f.owner != "" {
		if rec := v.c.syms.lookupRecord(f.owner); rec != nil {
			for _, gp := range rec.generic {
				v.generics[gp.name] = gp.typ
			}
		}
	}
	v.block(f.body, scope)
	v.generics = prevGenerics
}

// The RHS has already been resolved in the original scope. Only names
// declared in this block are assignments; outer names are shadowed.
func (v *validator) shortBindings(s *statement, scope *localScope) {
	seen := map[string]bool{}
	fresh := false
	s.reused = make([]bool, len(s.names))
	for i, name := range s.names {
		if name == "_" {
			continue
		}
		pos := s.bindingPos[i]
		if seen[name] {
			v.diags.reportCode(pos, CodeSemanticError, "repeated name %s on left side of :=", name)
			continue
		}
		seen[name] = true
		if decl, ok := scope.names[name]; ok {
			s.reused[i] = true
			v.c.use(name, LocalSymbol, decl, pos, false, false)
		} else {
			fresh = true
			v.declareFrom(scope, name, pos, s.valueEnd, false)
		}
	}
	if !fresh {
		v.diags.reportCode(s.pos, CodeSemanticError, "no new variables on left side of :=")
	}
}

func (v *validator) block(body []statement, scope *localScope) {
	for i := range body {
		s := &body[i]
		if s.op == ":=" {
			v.expr(s.value, scope)
			v.shortBindings(s, scope)
			continue
		}
		switch s.kind {
		case "let":
			if !s.typ.IsZero() {
				v.typeReferences(s.typ)
				v.checkType(s.typ, s.pos, v.generics)
			}
			v.expr(s.value, scope)
			for i, name := range s.names {
				short := s.fields != nil && s.fieldPos[i] == s.bindingPos[i]
				v.declareFrom(scope, name, s.bindingPos[i], s.valueEnd, short)
			}
		case "receive":
			v.expr(s.value, scope)
			for i, name := range s.names {
				v.declare(scope, name, s.bindingPos[i])
			}
		case "assign":
			v.expr(s.value, scope)
			v.expr(s.target, scope)
		case "send":
			v.expr(s.target, scope)
			v.expr(s.value, scope)
		case "select":
			for _, arm := range s.body {
				child := newScope(scope, arm.bodyStart, arm.bodyEnd)
				switch arm.kind {
				case "receive":
					v.expr(arm.value, scope)
					if arm.op == ":=" {
						v.shortBindings(&arm, child)
					} else {
						for i, name := range arm.names {
							v.declare(child, name, arm.bindingPos[i])
						}
					}
				case "send":
					v.expr(arm.target, scope)
					v.expr(arm.value, scope)
				}
				v.block(arm.body, child)
			}
		case "for":
			v.expr(s.value, scope)
			if s.target != nil {
				v.expr(s.target, scope)
			}
			child := newScope(scope, s.bodyStart, s.bodyEnd)
			for i, name := range s.names {
				v.declare(child, name, s.bindingPos[i])
			}
			v.block(s.body, child)
		case "if":
			v.expr(s.value, scope)
			yes := newScope(scope, s.bodyStart, s.bodyEnd)
			if s.name != "" {
				v.declare(yes, s.name, s.namePos)
				for _, guard := range s.guards {
					v.expr(guard.value, yes)
					if guard.name != "" {
						v.declare(yes, guard.name, guard.namePos)
					}
				}
			}
			v.block(s.body, yes)
			if s.other != nil {
				v.block(s.other, newScope(scope, s.otherStart, s.otherEnd))
			}
		case "loop":
			v.block(s.body, newScope(scope, s.bodyStart, s.bodyEnd))
		case "return", "arrow", "throw", "assert", "expectThrow", "defer", "go", "discard", "expr":
			if s.value != nil {
				v.expr(s.value, scope)
			}
		}
	}
}

func (v *validator) expr(e *expr, scope *localScope) {
	if e == nil {
		return
	}
	v.expressionBindings(e, scope)
	// Enum constants and constructors share the shape of qualified selectors
	// and calls, including imported pkg.Enum.Variant forms.
	if d, ok := v.c.enumConstructor(e); ok {
		site := e.base.pos
		if pkg := e.base.base; pkg != nil {
			v.aliasUse(pkg.atom, pkg.atomPos)
			site = e.base.namePos
		}
		v.typeBinding(d.name, site)
		for _, a := range e.args {
			v.expr(a, scope)
		}
		return
	}
	if e.kind != "" {
		switch e.kind {
		case "match":
			v.matchExpr(e, scope)
		case "list", "map", "tuple":
			for _, a := range e.args {
				v.expr(a, scope)
			}
		case "record":
			v.expr(e.update, scope)
			if v.c.syms.lookupRecord(e.atom) == nil {
				v.diags.report(e.pos, "unknown struct or wrong type arguments for %s", e.atom)
			} else {
				site := e.pos
				if strings.Contains(e.atom, ".") && e.namePos.IsValid() {
					site = e.namePos
				}
				v.typeBinding(e.atom, site)
			}
			for _, a := range e.args {
				v.expr(a, scope)
			}
		case "lambda":
			child := newScope(scope, e.scopeStart, e.scopeEnd)
			names := e.names
			if len(names) == 0 && e.atom != "" {
				names = []string{e.atom}
			}
			for i, name := range names {
				v.declare(child, name, e.bindingPos[i])
			}
			v.expr(e.right, child)
		case "slice":
			v.expr(e.base, scope)
			v.expr(e.index, scope)
			v.expr(e.right, scope)
		case "index":
			v.expr(e.base, scope)
			v.expr(e.index, scope)
		case "raise":
			v.expr(e.right, scope)
		}
		return
	}
	if e.raw && (e.base == nil && !scope.has(e.atom) || e.args == nil || e.handler != "") {
		v.diags.report(e.pos, "raw requires a direct Go call")
		return
	}
	if e.args != nil {
		v.call(e, scope)
		return
	}
	if e.base != nil {
		v.selector(e, scope)
		return
	}
	if e.left != nil || e.right != nil {
		v.expr(e.left, scope)
		v.expr(e.right, scope)
		return
	}
	if v.isLiteral(e.atom) {
		if strings.HasPrefix(e.atom, "\"") && strings.Contains(e.atom, "${") {
			for _, part := range e.stringParts() {
				v.expr(part.value, scope)
			}
		}
		return
	}
	if scope.has(e.atom) || v.c.syms.lookupFunction(e.atom) != nil || v.c.syms.lookupConst(e.atom) != nil {
		return
	}
	v.diags.report(e.pos, "unknown value %s", e.atom)
}

func (v *validator) matchExpr(e *expr, scope *localScope) {
	v.expr(e.base, scope)
	for _, arm := range e.arms {
		child := newScope(scope, arm.scopeStart, arm.scopeEnd)
		if arm.pattern != nil {
			v.pattern(arm.pattern, child, scope)
			if arm.guard != nil {
				v.expr(arm.guard, child)
			}
			v.block(arm.body, child)
			continue
		}
		if alias, _, ok := strings.Cut(arm.owner, "."); ok {
			v.aliasUse(alias, arm.pos)
		}
		if arm.owner != "" {
			v.typeBinding(arm.owner, arm.ownerPos)
		}
		// Leave malformed patterns to the type checker. Their missing
		// bindings would otherwise obscure the primary pattern diagnostic.
		if d := v.c.syms.lookupEnum(arm.owner); d != nil {
			variant := d.find(arm.variant)
			if variant.tag == 0 || len(variant.fields) != len(arm.names) {
				continue
			}
		}
		for i, name := range arm.names {
			v.declare(child, name, arm.bindingPos[i])
		}
		if arm.binding != "" && arm.binding != "_" {
			v.declare(child, arm.binding, arm.pos)
		}
		if arm.guard != nil {
			v.expr(arm.guard, child)
		}
		v.block(arm.body, child)
	}
}

func (v *validator) pattern(p *pattern, child, outer *localScope) {
	if p == nil {
		return
	}
	switch p.kind {
	case patternBinding:
		if p.name != "" && p.name != "_" {
			v.declare(child, p.name, p.pos)
		}
	case patternSome:
		v.pattern(p.elem, child, outer)
	case patternEnum:
		if alias, _, ok := strings.Cut(p.owner, "."); ok {
			v.aliasUse(alias, p.pos)
		}
		if p.owner != "" {
			v.typeBinding(p.owner, p.ownerPos)
		}
		for _, arg := range p.args {
			v.pattern(arg, child, outer)
		}
	case patternRecord:
		if alias, _, ok := strings.Cut(p.owner, "."); ok {
			v.aliasUse(alias, p.pos)
		}
		if p.owner != "" {
			v.typeBinding(p.owner, p.ownerPos)
		}
		for _, f := range p.fields {
			v.pattern(f.pattern, child, outer)
		}
	}
}

func (v *validator) call(e *expr, scope *localScope) {
	if e.base == nil {
		if !builtinFunctions[e.atom] && !isNumericConversion(e.atom) && !scope.has(e.atom) && v.c.syms.lookupFunction(e.atom) == nil {
			v.diags.report(e.pos, "unknown function %s", e.atom)
		}
	} else if v.isPackage(e.base, scope) {
		pkg := e.base.atom
		full := pkg + "." + e.atom
		if v.c.local[pkg] {
			if v.c.syms.lookupFunction(full) == nil {
				v.diags.report(e.pos, "unknown function %s", full)
			}
		} else if p := v.c.packages[pkg]; p != nil {
			obj := p.Scope().Lookup(e.atom)
			switch obj := obj.(type) {
			case *types.Func:
				if !obj.Exported() {
					v.diags.report(e.pos, "unknown Go function %s", full)
				}
			case *types.Var:
				if _, ok := obj.Type().Underlying().(*types.Signature); !ok || !obj.Exported() {
					v.diags.report(e.pos, "unknown Go function %s", full)
				}
			case *types.TypeName:
				if !obj.Exported() || !goConversionTarget(obj.Type()) {
					v.diags.report(e.pos, "unknown Go function %s", full)
				}
			default:
				v.diags.report(e.pos, "unknown Go function %s", full)
			}
		}
	} else {
		v.expr(e.base, scope)
	}
	for _, a := range e.args {
		v.expr(a, scope)
	}
	if e.handler != "" {
		child := newScope(scope, e.recoveryStart, e.recoveryEnd)
		v.declare(child, e.handler, e.handlerPos)
		v.block(e.recovery, child)
	}
}

func (v *validator) selector(e *expr, scope *localScope) {
	if v.isPackage(e.base, scope) {
		pkg := e.base.atom
		if v.c.local[pkg] {
			full := pkg + "." + e.atom
			if v.c.syms.lookupFunction(full) == nil &&
				v.c.syms.lookupConst(full) == nil &&
				v.c.syms.lookupRecord(full) == nil &&
				v.c.syms.lookupEnum(full) == nil {
				v.diags.report(e.pos, "unknown symbol %s", full)
			}
		} else if p := v.c.packages[pkg]; p != nil {
			obj := p.Scope().Lookup(e.atom)
			if obj == nil || !obj.Exported() {
				v.diags.report(e.pos, "unknown Go symbol %s.%s", pkg, e.atom)
			}
		}
		return
	}
	v.expr(e.base, scope)
}

func (v *validator) isPackage(e *expr, scope *localScope) bool {
	return e != nil && e.base == nil && e.args == nil && e.kind == "" &&
		e.left == nil && e.right == nil && !scope.has(e.atom) && v.c.packages[e.atom] != nil
}

func (v *validator) isLiteral(atom string) bool {
	if atom == "true" || atom == "false" || atom == "nil" {
		return true
	}
	if strings.HasPrefix(atom, "\"") || strings.HasPrefix(atom, "`") || isRuneLiteralAtom(atom) {
		return true
	}
	return len(atom) > 0 && atom[0] >= '0' && atom[0] <= '9'
}
