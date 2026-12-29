package compiler

import (
	"strconv"
	"strings"
	"text/scanner"
	"unicode/utf8"
)

type stringPart struct {
	literal string
	value   *expr
}

// stringParts keeps the same embedded AST for resolution, type checking
// and lowering. Source offsets refer to the quoted, not the decoded, text.
func (e *expr) stringParts() []stringPart {
	if e.parts != nil {
		return e.parts
	}
	text, err := strconv.Unquote(e.atom)
	if err != nil {
		fail(e.pos, "invalid string")
	}
	raw := e.atom[1 : len(e.atom)-1]
	// Escapes such as \n and \uXXXX change the byte offset of later names.
	var offsets []int
	if raw != text {
		for rest := raw; len(rest) > 0; {
			r, multi, tail, err := strconv.UnquoteChar(rest, '"')
			if err != nil {
				fail(e.pos, "invalid escape")
			}
			size := 1
			if multi {
				size = utf8.RuneLen(r)
			}
			for i := 0; i < size; i++ {
				offsets = append(offsets, len(raw)-len(rest))
			}
			rest = tail
		}
		offsets = append(offsets, len(raw))
	}
	var parts []stringPart
	lastOffset, column := 0, 0
	for rest := text; rest != ""; {
		literal, next, found := strings.Cut(rest, "${")
		if literal != "" {
			parts = append(parts, stringPart{literal: literal})
		}
		if !found {
			break
		}
		// Let the expression parser consume nested braces and quoted strings.
		// Its next token must be the interpolation's own closing brace.
		start := len(text) - len(next)
		p := parser{source: next}
		p.s.Init(strings.NewReader(next))
		p.s.Mode &^= scanner.ScanFloats
		p.s.Mode |= scanner.ScanInts
		p.s.Filename = e.pos.Filename
		p.s.Error = func(_ *scanner.Scanner, msg string) { fail(e.pos, "%s", msg) }
		p.mapPos = func(pos scanner.Position) scanner.Position {
			i := start + pos.Offset
			if offsets != nil {
				i = offsets[i]
			}
			origin := e.pos
			origin.Offset += 1 + i
			column += utf8.RuneCountInString(raw[lastOffset:i])
			lastOffset = i
			origin.Column += 1 + column
			return origin
		}
		p.next()
		x := p.expression(0)
		if p.tok == scanner.EOF {
			fail(e.pos, "unterminated interpolation")
		}
		if p.tok != '}' {
			fail(e.pos, "invalid interpolation")
		}
		parts = append(parts, stringPart{value: x})
		rest = next[p.cursor:]
	}
	e.parts = parts
	return parts
}
