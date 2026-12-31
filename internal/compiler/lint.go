package compiler

import (
	"cmp"
	"slices"
	"strings"
	"text/scanner"
)

// Lint is advisory. An empty Title means no safe automatic edit is available.
type Lint struct {
	Pos                scanner.Position
	Code, Message      string
	Width              int
	Title, Replacement string
}

func (p *parser) migrate(pos scanner.Position, old, replacement, title string) {
	p.migrations = append(p.migrations, Lint{pos, "gofa.migrate-" + old, title, len(old), title, replacement})
}

func (p *parser) aliasLint(spec importSpec) {
	start, end := spec.pathPos.Offset, spec.aliasPos.Offset+len(spec.alias)
	l := Lint{Pos: spec.pathPos, Width: end - start, Code: "gofa.migrate-as", Message: "Move import alias before the path"}
	// Avoid losing comments and colliding with import namespace markers.
	pathEnd := start + len(spec.path)
	safeAlias := spec.local || spec.stdlib || spec.alias != "std" && spec.alias != "gofa"
	if safeAlias && start >= 0 && pathEnd <= end && end <= len(p.source) && !strings.ContainsAny(p.source[pathEnd:end], "/\r\n") {
		l.Title = l.Message
		l.Replacement = spec.alias + " " + spec.path
	}
	p.migrations = append(p.migrations, l)
}

type localCandidate struct {
	pos     scanner.Position
	width   int
	written bool
}

func (tc *typeChecker) trackLocal(s *statement, scope *typedScope) {
	if !s.mutable || len(s.names) != 1 || s.fields != nil || s.name == "_" {
		return
	}
	b, ok := scope.names[s.name]
	if !ok {
		return
	}
	// Limit recommendations to scalar bindings without aliasing concerns.
	if b.typ.kind != kindNamed || len(b.typ.args) != 0 {
		return
	}
	switch canonicalTypeName(b.typ.name) {
	case "int", "int8", "int16", "int32", "int64", "uint", "uint8", "uint16", "uint32", "uint64", "float32", "float64", "bool", "string":
	default:
		return
	}
	width := 3
	if s.op == ":=" {
		width = len(s.name)
	}
	b.local = &localCandidate{pos: s.pos, width: width}
	scope.names[s.name] = b
	tc.c.locals = append(tc.c.locals, b.local)
}

func (tc *typeChecker) lintGoError(s *statement, e *expr) {
	if e.raw || e.handler != "" || e.call == nil || e.call.goSig == nil {
		return
	}
	results := e.call.goSig.Results()
	i := len(s.names) - 1
	if i < 1 || i >= len(s.bindingPos) || results.Len() != i+1 || !goIsErrorType(results.At(i).Type()) {
		return
	}
	l := Lint{Pos: s.bindingPos[i], Width: len(s.names[i]), Code: "gofa.implicit-raw", Message: "Full binding keeps the Go error without propagation. Use raw to make this explicit"}
	if s.names[i] == "_" {
		l.Code = "gofa.ignored-go-error"
		l.Message = "Blank binding drops the Go error without propagation. Handle it or use raw to acknowledge the discard"
	}
	tc.c.lints = append(tc.c.lints, l)
}

func (c *compiler) findings(prog program) []Lint {
	out := append(c.lints, prog.migrations...)
	for _, v := range c.locals {
		if !v.written {
			out = append(out, Lint{Pos: v.pos, Width: v.width, Code: "gofa.prefer-let", Message: "Local is never reassigned. Consider let"})
		}
	}
	slices.SortFunc(out, func(a, b Lint) int {
		return cmp.Or(cmp.Compare(a.Pos.Filename, b.Pos.Filename), cmp.Compare(a.Pos.Offset, b.Pos.Offset), cmp.Compare(a.Code, b.Code))
	})
	return slices.Compact(out)
}

// Lints returns findings for a checked package, excluding its dependencies.
func (p *Project) Lints(rel string) []Lint {
	if pkg := p.imp.exported(p.path(rel)); pkg != nil {
		return pkg.lints
	}
	return nil
}
