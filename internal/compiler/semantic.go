package compiler

import (
	"go/types"
	"strings"
	"text/scanner"
)

type localScope struct {
	parent *localScope
	names  map[string]bool
}

func newScope(parent *localScope) *localScope {
	return &localScope{parent: parent, names: map[string]bool{}}
}

func (s *localScope) has(name string) bool {
	for cur := s; cur != nil; cur = cur.parent {
		if cur.names[name] {
			return true
		}
	}
	return false
}

func (s *localScope) declare(name string) bool {
	if s.names[name] {
		return false
	}
	s.names[name] = true
	return true
}

// validator resolves local names and top-level references before code
// generation. It recovers after each problem to report as many errors as
// possible in one pass.
type validator struct {
	c        *compiler
	diags    collector
	generics map[string]Type
}

var builtinFunctions = map[string]bool{
	"close": true, "println": true, "error": true, "wrap": true,
	"bytes": true, "string": true, "int": true, "bool": true,
	"len": true, "channel": true,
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
	if name == "" || name == "_" {
		return
	}
	if !scope.declare(name) {
		v.diags.reportCode(pos, "E0104", "duplicate declaration of %s", name)
	}
}

func (v *validator) function(f *function) {
	scope := newScope(nil)
	if f.owner != "" {
		v.declare(scope, "self", f.pos)
	}
	for _, p := range f.params {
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

func (v *validator) block(body []statement, scope *localScope) {
	for i := range body {
		s := &body[i]
		switch s.kind {
		case "let":
			if !s.typ.IsZero() {
				v.checkType(s.typ, s.pos, v.generics)
			}
			v.expr(s.value, scope)
			for _, name := range s.names {
				v.declare(scope, name, s.pos)
			}
		case "receive":
			v.expr(s.value, scope)
			for _, name := range s.names {
				v.declare(scope, name, s.pos)
			}
		case "assign":
			v.expr(s.value, scope)
			v.expr(s.target, scope)
		case "send":
			v.expr(s.target, scope)
			v.expr(s.value, scope)
		case "select":
			for _, arm := range s.body {
				child := newScope(scope)
				switch arm.kind {
				case "receive":
					v.expr(arm.value, scope)
					for _, name := range arm.names {
						v.declare(child, name, arm.pos)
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
			child := newScope(scope)
			for _, name := range s.names {
				v.declare(child, name, s.pos)
			}
			v.block(s.body, child)
		case "if":
			v.expr(s.value, scope)
			yes := newScope(scope)
			if s.name != "" {
				v.declare(yes, s.name, s.pos)
			}
			v.block(s.body, yes)
			if s.other != nil {
				v.block(s.other, newScope(scope))
			}
		case "loop":
			v.block(s.body, newScope(scope))
		case "return", "arrow", "throw", "assert", "defer", "go", "discard", "expr":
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
	// Enum constants and constructors share the shape of qualified selectors
	// and calls, including imported pkg.Enum.Variant forms.
	if _, ok := v.c.enumConstructor(e); ok {
		for _, a := range e.args {
			v.expr(a, scope)
		}
		return
	}
	if e.kind != "" {
		switch e.kind {
		case "match":
			v.matchExpr(e, scope)
		case "list", "map":
			for _, a := range e.args {
				v.expr(a, scope)
			}
		case "record":
			if v.c.syms.lookupRecord(e.atom) == nil {
				v.diags.report(e.pos, "unknown struct or wrong type arguments for %s", e.atom)
			}
			for _, a := range e.args {
				v.expr(a, scope)
			}
		case "lambda":
			child := newScope(scope)
			names := e.names
			if len(names) == 0 && e.atom != "" {
				names = []string{e.atom}
			}
			for _, name := range names {
				v.declare(child, name, e.pos)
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
	if e.raw && (e.base == nil || e.args == nil || e.attempt) {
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
		return
	}
	if scope.has(e.atom) || v.c.syms.lookupFunction(e.atom) != nil {
		return
	}
	v.diags.report(e.pos, "unknown value %s", e.atom)
}

func (v *validator) matchExpr(e *expr, scope *localScope) {
	v.expr(e.base, scope)
	for _, arm := range e.arms {
		child := newScope(scope)
		for _, name := range arm.names {
			v.declare(child, name, arm.pos)
		}
		if arm.binding != "" && arm.binding != "_" {
			v.declare(child, arm.binding, arm.pos)
		}
		if arm.guard != nil {
			v.expr(arm.guard, child)
		}
		v.expr(arm.result, child)
	}
}

func (v *validator) call(e *expr, scope *localScope) {
	if e.base == nil {
		if !builtinFunctions[e.atom] && !scope.has(e.atom) && v.c.syms.lookupFunction(e.atom) == nil {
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
			obj, ok := p.Scope().Lookup(e.atom).(*types.Func)
			if !ok || !obj.Exported() {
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
		child := newScope(scope)
		v.declare(child, e.handler, e.pos)
		v.block(e.recovery, child)
	}
}

func (v *validator) selector(e *expr, scope *localScope) {
	if v.isPackage(e.base, scope) {
		pkg := e.base.atom
		if v.c.local[pkg] {
			full := pkg + "." + e.atom
			if v.c.syms.lookupFunction(full) == nil &&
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
	if strings.HasPrefix(atom, "\"") || strings.HasPrefix(atom, "`") {
		return true
	}
	return len(atom) > 0 && atom[0] >= '0' && atom[0] <= '9'
}
