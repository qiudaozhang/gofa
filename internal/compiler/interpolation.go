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

func advancePosition(pos scanner.Position, raw string) scanner.Position {
	pos.Offset += len(raw)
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
		case '"', '`', '\'':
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
	width := 1
	multi := strings.HasPrefix(e.atom, tripleQuote)
	if multi {
		width = 3
	}
	raw := e.atom[width : len(e.atom)-width]
	start, end, indent := 0, len(raw), ""
	if multi {
		start, end, indent = multilineLayout(raw)
	}
	var parts []stringPart
	appendLiteral := func(from, to int) {
		from, to = max(from, start), min(to, end)
		if from >= to {
			return
		}
		if multi {
			text := multilineChunk(raw[from:to], indent, from == start)
			parts = append(parts, stringPart{literal: text})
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
	base := advancePosition(e.pos, e.atom[:width])
	lastStart := 0
	for i := 0; i < len(raw); {
		if raw[i] == '\\' {
			i += 2
			continue
		}
		if raw[i] == '$' && i+1 < len(raw) && raw[i+1] == '{' {
			appendLiteral(chunkStart, i)
			exprStart := i + 2
			exprEnd, err := scanInterpolationBrace(raw, i+1, 0)
			if err != nil {
				fail(e.pos, "%s", err)
			}
			base = advancePosition(base, raw[lastStart:exprStart])
			lastStart = exprStart
			rawExpr := raw[exprStart:exprEnd]
			decoded, offsets, err := decodeInterpolationExpr(rawExpr)
			if err != nil {
				fail(e.pos, "invalid interpolation: %s", err)
			}
			mapped, previous := base, 0
			mapPos := func(pos scanner.Position) scanner.Position {
				offset := offsets[min(max(pos.Offset, 0), len(offsets)-1)]
				if offset < previous {
					mapped, previous = base, 0
				}
				mapped = advancePosition(mapped, rawExpr[previous:offset])
				previous = offset
				return mapped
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

const tripleQuote = `"""`

// Remove the framing newlines and common indentation without changing
// the source offsets used to parse embedded expressions.
func multilineLayout(raw string) (int, int, string) {
	start, end := 0, len(raw)
	if strings.HasPrefix(raw, "\r\n") {
		start = 2
	} else if strings.HasPrefix(raw, "\n") {
		start = 1
	}
	if start == 0 {
		return start, end, ""
	}
	if i := strings.LastIndexByte(raw, '\n'); i >= 0 && strings.Trim(raw[i+1:], " \t") == "" {
		end = i
		if end > 0 && raw[end-1] == '\r' {
			end--
		}
		end = max(start, end)
	}
	prefix := ""
	first := true
	for _, line := range strings.Split(raw[start:end], "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		indent := line[:len(line)-len(strings.TrimLeft(line, " \t"))]
		if first {
			prefix = indent
			first = false
		}
		for !strings.HasPrefix(indent, prefix) {
			prefix = prefix[:len(prefix)-1]
		}
	}
	return start, end, prefix
}

func multilineChunk(s, indent string, atStart bool) string {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	if atStart {
		s = strings.TrimPrefix(s, indent)
	}
	if indent != "" {
		s = strings.ReplaceAll(s, "\n"+indent, "\n")
	}
	return strings.ReplaceAll(s, `\"""`, tripleQuote)
}

func multilineText(raw string) string {
	start, end, indent := multilineLayout(raw)
	return multilineChunk(raw[start:end], indent, true)
}
