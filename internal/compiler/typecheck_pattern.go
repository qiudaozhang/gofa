package compiler

import (
	"go/types"
	"strings"
)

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
