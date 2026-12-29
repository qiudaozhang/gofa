package compiler

import (
	"errors"
	"strconv"
	"strings"
	"text/scanner"
)

type stringPart struct {
	literal string
	value   *expr
}

func advanceStringPosition(start scanner.Position, raw string) scanner.Position {
	pos := start
	pos.Column++ // opening quote
	for _, r := range raw {
		if r == '\n' {
			pos.Line++
			pos.Column = 1
		} else {
			pos.Column++
		}
	}
	return pos
}

// decodeInterpolationExpr converts outer-string escapes in an expression
// fragment (for example \" -> ") while preserving escapes inside nested
// literals. offsets maps each decoded byte boundary back to the raw fragment.
func decodeInterpolationExpr(raw string) (string, []int, error) {
	var out strings.Builder
	var offsets []int
	appendByte := func(b byte, at int) {
		out.WriteByte(b)
		offsets = append(offsets, at)
	}
	for i := 0; i < len(raw); {
		switch raw[i] {
		case '"':
			quote := raw[i]
			appendByte(raw[i], i)
			i++
			for i < len(raw) {
				if raw[i] == '\\' && quote != '`' && i+1 < len(raw) {
					appendByte(raw[i], i)
					appendByte(raw[i+1], i+1)
					i += 2
					continue
				}
				appendByte(raw[i], i)
				if raw[i] == quote {
					i++
					break
				}
				i++
			}
		case '`', '\'':
			quote := raw[i]
			appendByte(raw[i], i)
			i++
			for i < len(raw) {
				if raw[i] == '\\' && quote != '`' && i+1 < len(raw) {
					appendByte(raw[i], i)
					appendByte(raw[i+1], i+1)
					i += 2
					continue
				}
				appendByte(raw[i], i)
				if raw[i] == quote {
					i++
					break
				}
				i++
			}
		case '\\':
			if i+1 >= len(raw) {
				return "", nil, errors.New("invalid escape")
			}
			r, _, tail, err := strconv.UnquoteChar(raw[i:], '"')
			if err != nil {
				return "", nil, err
			}
			for _, b := range []byte(string(r)) {
				appendByte(b, i)
			}
			i = len(raw) - len(tail)
		default:
			appendByte(raw[i], i)
			i++
		}
	}
	offsets = append(offsets, len(raw))
	return out.String(), offsets, nil
}

// stringParts keeps the same embedded AST for resolution, type checking
// and lowering. Source offsets refer to the quoted, not the decoded, text.
func (e *expr) stringParts() []stringPart {
	if e.parts != nil {
		return e.parts
	}
	if len(e.atom) < 2 || e.atom[0] != '"' || e.atom[len(e.atom)-1] != '"' {
		fail(e.pos, "invalid string")
	}
	raw := e.atom[1 : len(e.atom)-1]
	var parts []stringPart
	appendLiteral := func(from, to int) {
		if from >= to {
			return
		}
		text, err := strconv.Unquote(`"` + raw[from:to] + `"`)
		if err != nil {
			fail(e.pos, "invalid string")
		}
		if text != "" {
			parts = append(parts, stringPart{literal: text})
		}
	}
	chunkStart := 0
	for i := 0; i < len(raw); {
		if raw[i] == '\\' {
			i += 2
			continue
		}
		if raw[i] == '$' && i+1 < len(raw) && raw[i+1] == '{' {
			appendLiteral(chunkStart, i)
			exprStart := i + 2
			exprEnd, err := scanInterpolationBrace(raw, i+1)
			if err != nil {
				fail(e.pos, "%s", err)
			}
			base := advanceStringPosition(e.pos, raw[:exprStart])
			base.Offset = e.pos.Offset + 1 + exprStart
			rawExpr := raw[exprStart:exprEnd]
			decoded, offsets, err := decodeInterpolationExpr(rawExpr)
			if err != nil {
				fail(e.pos, "invalid interpolation: %s", err)
			}
			positionInExpr := func(rawOffset int) scanner.Position {
				out := base
				out.Offset = base.Offset + rawOffset
				for _, r := range rawExpr[:rawOffset] {
					if r == '\n' {
						out.Line++
						out.Column = 1
					} else {
						out.Column++
					}
				}
				return out
			}
			mapPos := func(pos scanner.Position) scanner.Position {
				rawOffset := pos.Offset
				if rawOffset >= 0 && rawOffset < len(offsets) {
					rawOffset = offsets[rawOffset]
				}
				return positionInExpr(rawOffset)
			}
			p := parser{source: decoded, filename: e.pos.Filename, mapPos: mapPos}
			p.initScanner()
			p.next()
			x := p.expression(0)
			if p.tok != scanner.EOF {
				fail(e.pos, "invalid interpolation")
			}
			parts = append(parts, stringPart{value: x})
			i = exprEnd + 1
			chunkStart = i
			continue
		}
		i++
	}
	appendLiteral(chunkStart, len(raw))
	e.parts = parts
	return parts
}
