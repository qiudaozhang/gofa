package compiler

import (
	"go/token"
	"path/filepath"
	"strings"
	"text/scanner"
)

type typedSpan struct {
	start, end int
	typ        Type
}

func recordTypeSpan(c *compiler, pos scanner.Position, name string, typ Type) {
	if c == nil || c.typedSpans == nil || pos.Line == 0 || name == "" || name == "_" || typ.IsZero() || isVoidType(typ) {
		return
	}
	start := pos.Offset
	c.typedSpans[pos.Filename] = append(c.typedSpans[pos.Filename], typedSpan{start: start, end: start + len(name), typ: typ})
}

func recordExprType(c *compiler, e *expr, typ Type) {
	if c.typedSpans == nil {
		return
	}
	if e.base != nil && e.namePos.Line != 0 && e.atom != "" {
		start := e.namePos.Offset
		c.typedSpans[e.namePos.Filename] = append(c.typedSpans[e.namePos.Filename], typedSpan{start: start, end: start + len(e.atom), typ: typ})
	}
	if e.base == nil && e.kind == "" && e.args == nil && e.left == nil && e.right == nil && e.pos.Line != 0 && e.atom != "" {
		if token.IsIdentifier(e.atom) || strings.HasPrefix(e.atom, "\"") || isIntAtom(e.atom) {
			start := e.pos.Offset
			c.typedSpans[e.pos.Filename] = append(c.typedSpans[e.pos.Filename], typedSpan{start: start, end: start + len(e.atom), typ: typ})
		}
	}
}

// DisplayType formats a type using Gofa surface syntax for editor hovers.
func DisplayType(t Type) string {
	switch t.kind {
	case kindInvalid:
		return ""
	case kindNamed:
		if len(t.args) == 0 {
			return t.name
		}
		parts := make([]string, len(t.args))
		for i, arg := range t.args {
			parts[i] = DisplayType(arg)
		}
		return t.name + "<" + strings.Join(parts, ", ") + ">"
	case kindOptional:
		if t.elem == nil {
			return ""
		}
		return DisplayType(*t.elem) + "?"
	case kindList:
		if t.elem == nil {
			return ""
		}
		return "List<" + DisplayType(*t.elem) + ">"
	case kindMap:
		if t.key == nil || t.val == nil {
			return ""
		}
		return "Map<" + DisplayType(*t.key) + ", " + DisplayType(*t.val) + ">"
	case kindChan:
		if t.elem == nil {
			return ""
		}
		name := "Channel"
		switch t.dir {
		case chanSend:
			name = "Send"
		case chanRecv:
			name = "Recv"
		}
		return name + "<" + DisplayType(*t.elem) + ">"
	case kindFunc:
		parts := make([]string, len(t.params))
		for i, p := range t.params {
			parts[i] = DisplayType(p)
		}
		result := "()"
		if t.result != nil {
			result = DisplayType(*t.result)
		}
		return "fn(" + strings.Join(parts, ", ") + ") -> " + result
	case kindPointer:
		if t.elem == nil {
			return ""
		}
		return "*" + DisplayType(*t.elem)
	case kindTuple:
		parts := make([]string, len(t.args))
		for i, a := range t.args {
			parts[i] = DisplayType(a)
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case kindVoid:
		return "()"
	}
	return t.String()
}

func hoverTypeAt(info map[string][]typedSpan, file string, offset int) string {
	if offset < 0 {
		return ""
	}
	file = filepath.Clean(file)
	var spans []typedSpan
	if s, ok := info[file]; ok {
		spans = s
	} else {
		for name, s := range info {
			if filepath.Clean(name) == file {
				spans = s
				break
			}
		}
	}
	if len(spans) == 0 {
		return ""
	}
	var best *typedSpan
	for i := range spans {
		s := &spans[i]
		if offset < s.start || offset > s.end {
			continue
		}
		if best == nil || s.end-s.start < best.end-best.start ||
			(s.end-s.start == best.end-best.start && s.start > best.start) {
			best = s
		}
	}
	if best == nil {
		return ""
	}
	display := DisplayType(best.typ)
	if display == "" {
		return ""
	}
	return "type: " + display
}
