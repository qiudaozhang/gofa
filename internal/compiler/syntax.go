package compiler

import (
	"strings"
	"text/scanner"
)

type enumeration struct {
	name     string
	public   bool
	variants []variant
	pos      scanner.Position
}
type variant struct {
	name   string
	fields []param
	tag    int
}
type matchArm struct {
	flow                    controlFlow
	scopeStart, scopeEnd    int
	nilPattern, somePattern bool
	resolvedVariant         variant
	bindingPos              []scanner.Position
	pos, ownerPos           scanner.Position
	owner, variant, binding string
	names, literals         []string
	guard                   *expr
	body                    []statement
}

func (p *parser) enumeration(public bool) *enumeration {
	pos := p.pos
	name := p.ident()
	d := &enumeration{pos: pos, name: name, public: public}
	p.need("{")
	seen := map[string]bool{}
	for !p.take("}") {
		v := variant{name: p.ident(), tag: len(d.variants) + 1}
		if seen[v.name] {
			fail(p.pos, "duplicate variant %s", v.name)
		}
		seen[v.name] = true
		if p.take("(") {
			fields := map[string]bool{}
			for !p.take(")") {
				pos := p.pos
				name := p.ident()
				p.need(":")
				if fields[name] {
					fail(p.pos, "duplicate payload field %s", name)
				}
				fields[name] = true
				v.fields = append(v.fields, param{name: name, typ: p.typeName(), pos: pos})
				if !p.take(",") {
					p.need(")")
					break
				}
			}
		}
		d.variants = append(d.variants, v)
		p.take(",")
	}
	if len(d.variants) == 0 {
		fail(d.pos, "empty enum")
	}
	return d
}

// Look ahead only for an adjacent, balanced type list followed by '('.
// Keep less-than comparisons on the ordinary expression path.
func (p *parser) genericCall(end int) bool {
	if p.word != "<" || p.tokenStart != end || end >= len(p.source) {
		return false
	}
	depth := 0
	for i := end; i < len(p.source); i++ {
		switch p.source[i] {
		case '<':
			depth++
		case '>':
			depth--
			if depth == 0 {
				tail := strings.TrimSpace(p.source[i+1:])
				return strings.HasPrefix(tail, "(") || strings.HasPrefix(tail, "{")
			}
		case '{', '}', ';', '\n', '=':
			return false
		}
	}
	return false
}
func (p *parser) typeArgs() []Type {
	p.need("<")
	ts := []Type{p.typeName()}
	for p.take(",") {
		ts = append(ts, p.typeName())
	}
	p.typeEnd()
	return ts
}
func (p *parser) beforeArrow() *expr {
	old := p.stopArrow
	p.stopArrow = true
	v := p.expression(0)
	p.stopArrow = old
	return v
}
func (p *parser) match(pos scanner.Position) *expr {
	e := &expr{kind: "match", pos: pos, base: p.expression(0)}
	p.need("{")
	for !p.take("}") {
		a := matchArm{pos: p.pos, scopeStart: p.pos.Offset}
		switch {
		case p.take("_"):
			a.binding = "_"
		case p.word == "nil":
			p.next()
			a.nilPattern = true
		case p.tok == scanner.Int || p.tok == scanner.Float || p.tok == scanner.String || p.tok == scanner.RawString || p.tok == scanner.Char || p.word == "true" || p.word == "false":
			for {
				if p.tok != scanner.Int && p.tok != scanner.Float && p.tok != scanner.String && p.tok != scanner.RawString && p.tok != scanner.Char && p.word != "true" && p.word != "false" {
					fail(p.pos, "expected literal pattern")
				}
				a.literals = append(a.literals, p.word)
				p.next()
				if !p.take("|") {
					break
				}
			}
		default:
			a.ownerPos = a.pos
			name := p.ident()
			if name == "Some" && p.take("(") {
				a.somePattern = true
				a.bindingPos = append(a.bindingPos, p.pos)
				if p.take("_") {
					a.names = append(a.names, "_")
				} else {
					a.names = append(a.names, p.ident())
				}
				p.need(")")
			} else if p.take(".") {
				secondPos := p.pos
				second := p.ident()
				if p.take(".") {
					a.owner = name + "." + second
					a.ownerPos = secondPos
					a.variant = p.ident()
				} else {
					a.owner = name
					a.variant = second
				}
				if p.take("(") {
					for !p.take(")") {
						a.bindingPos = append(a.bindingPos, p.pos)
						if p.take("_") {
							a.names = append(a.names, "_")
						} else {
							a.names = append(a.names, p.ident())
						}
						if !p.take(",") {
							p.need(")")
							break
						}
					}
				}
			} else {
				a.binding = name
			}
		}
		if p.take("if") {
			a.guard = p.beforeArrow()
		}
		p.need("=>")
		blockArm := p.word == "{"
		if blockArm {
			a.body = p.matchBlock()
		} else {
			a.body = []statement{p.parseStatement()}
		}
		a.scopeEnd = p.pos.Offset
		e.arms = append(e.arms, a)
		if !p.take(",") && !blockArm {
			p.need("}")
			break
		}
	}
	return e
}
func (p *parser) selectCases() []statement {
	p.need("{")
	var cases []statement
	hasDefault := false
	for !p.take("}") {
		s := statement{pos: p.pos}
		if p.take("default") {
			if hasDefault {
				fail(s.pos, "duplicate default")
			}
			hasDefault = true
			s.kind = "default"
		} else {
			p.need("case")
			if p.word == "(" || p.word == "_" {
				s.kind = "receive"
				if !p.take("_") {
					s.names, s.bindingPos = p.bindings()
					if len(s.names) != 2 {
						fail(s.pos, "receive requires (value, ok)")
					}
				}
				p.need("=")
				p.need("<-")
				s.value = p.beforeArrow()
			} else {
				s.kind = "send"
				s.target = p.expression(0)
				p.need("<-")
				s.value = p.beforeArrow()
			}
		}
		p.need("=>")
		body, span := p.blockRange()
		s.body = body
		s.bodyStart, s.bodyEnd = span.start, span.end
		cases = append(cases, s)
	}
	return cases
}

// A colon after the first expression distinguishes a map from an arm block.
func (p *parser) matchBlock() []statement {
	p.enter()
	defer p.leave()
	pos := p.pos
	p.need("{")
	var body []statement
	for !p.take("}") {
		st := p.parseStatement()
		if len(body) == 0 && st.kind == "expr" && p.word == ":" {
			m := &expr{kind: "map", pos: pos}
			p.mapEntries(m, st.value)
			return []statement{{kind: "expr", value: m, pos: pos}}
		}
		body = append(body, st)
	}
	return body
}
