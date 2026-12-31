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
type patternKind uint8

const (
	patternWildcard patternKind = iota
	patternBinding
	patternLiteral
	patternNil
	patternSome
	patternEnum
	patternRecord
)

type pattern struct {
	kind            patternKind
	pos, ownerPos   scanner.Position
	name            string
	literals        []string
	owner, variant  string
	elem            *pattern
	args            []*pattern
	fields          []patternField
	resolvedVariant variant
	resolvedRecord  *record
}

type patternField struct {
	name    string
	pos     scanner.Position
	pattern *pattern
	field   *field
	typ     Type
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
	pattern                 *pattern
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
		pat := p.pattern()
		if !setLegacyPattern(&a, pat) {
			a.pattern = pat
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

func setLegacyPattern(a *matchArm, p *pattern) bool {
	switch p.kind {
	case patternWildcard:
		a.binding = "_"
		return true
	case patternBinding:
		a.binding = p.name
		return true
	case patternLiteral:
		a.literals = p.literals
		return true
	case patternNil:
		a.nilPattern = true
		return true
	case patternSome:
		if p.elem == nil || p.elem.kind != patternBinding && p.elem.kind != patternWildcard {
			return false
		}
		a.somePattern = true
		if p.elem.kind == patternWildcard {
			a.names = []string{"_"}
		} else {
			a.names = []string{p.elem.name}
		}
		a.bindingPos = []scanner.Position{p.elem.pos}
		return true
	case patternEnum:
		for _, arg := range p.args {
			if arg.kind != patternBinding && arg.kind != patternWildcard {
				return false
			}
			if arg.kind == patternWildcard {
				a.names = append(a.names, "_")
			} else {
				a.names = append(a.names, arg.name)
			}
			a.bindingPos = append(a.bindingPos, arg.pos)
		}
		a.owner, a.variant, a.ownerPos = p.owner, p.variant, p.ownerPos
		return true
	default:
		return false
	}
}

func (p *parser) pattern() *pattern {
	pos := p.pos
	if p.take("_") {
		return &pattern{kind: patternWildcard, pos: pos}
	}
	if p.word == "nil" {
		p.next()
		return &pattern{kind: patternNil, pos: pos}
	}
	if p.tok == scanner.Int || p.tok == scanner.Float || p.tok == scanner.String || p.tok == scanner.RawString || p.tok == scanner.Char || p.word == "true" || p.word == "false" {
		pat := &pattern{kind: patternLiteral, pos: pos}
		for {
			if p.tok != scanner.Int && p.tok != scanner.Float && p.tok != scanner.String && p.tok != scanner.RawString && p.tok != scanner.Char && p.word != "true" && p.word != "false" {
				fail(p.pos, "expected literal pattern")
			}
			pat.literals = append(pat.literals, p.word)
			p.next()
			if !p.take("|") {
				break
			}
		}
		return pat
	}
	namePos := p.pos
	name := p.ident()
	if name == "Some" && p.take("(") {
		elem := p.pattern()
		p.need(")")
		return &pattern{kind: patternSome, pos: pos, ownerPos: namePos, elem: elem}
	}
	if p.take(".") {
		secondPos := p.pos
		second := p.ident()
		if p.take(".") {
			variantPos := p.pos
			variant := p.ident()
			pat := &pattern{kind: patternEnum, pos: pos, ownerPos: secondPos, owner: name + "." + second, variant: variant}
			pat.args = p.patternArgs()
			_ = variantPos
			return pat
		}
		if p.word == "{" {
			return p.recordPattern(name+"."+second, pos, secondPos)
		}
		pat := &pattern{kind: patternEnum, pos: pos, owner: name, ownerPos: namePos, variant: second}
		pat.args = p.patternArgs()
		return pat
	}
	if p.word == "{" {
		return p.recordPattern(name, pos, namePos)
	}
	if p.word == "(" {
		fail(p.pos, "expected pattern")
	}
	return &pattern{kind: patternBinding, pos: pos, name: name}
}

func (p *parser) patternArgs() []*pattern {
	if !p.take("(") {
		return nil
	}
	var args []*pattern
	for !p.take(")") {
		args = append(args, p.pattern())
		if !p.take(",") {
			p.need(")")
			break
		}
	}
	return args
}

func (p *parser) recordPattern(owner string, pos, ownerPos scanner.Position) *pattern {
	pat := &pattern{kind: patternRecord, pos: pos, owner: owner, ownerPos: ownerPos}
	p.need("{")
	for !p.take("}") {
		fieldPos := p.pos
		name := p.ident()
		var sub *pattern
		if p.take(":") {
			sub = p.pattern()
		} else {
			sub = &pattern{kind: patternBinding, pos: fieldPos, name: name}
		}
		pat.fields = append(pat.fields, patternField{name: name, pos: fieldPos, pattern: sub})
		if !p.take(",") {
			p.need("}")
			break
		}
	}
	return pat
}

// A comma can also separate match arms. Only commit after seeing :=.
func (p *parser) shortDeclarationAhead() bool {
	if p.tok != scanner.Ident {
		return false
	}
	offset := p.nextTokenStart()
	if offset < 0 {
		return false
	}
	if p.source[offset] != ',' {
		return strings.HasPrefix(p.source[offset:], ":=")
	}
	var look scanner.Scanner
	look.Init(strings.NewReader(p.source[offset:]))
	look.Error = func(*scanner.Scanner, string) {}
	tok := look.Scan()
	for tok == ',' {
		if look.Scan() != scanner.Ident {
			return false
		}
		tok = look.Scan()
	}
	return tok == ':' && look.Peek() == '='
}

func (p *parser) shortBindings(s *statement) {
	s.kind, s.op, s.mutable = "let", ":=", true
	for {
		s.bindingPos = append(s.bindingPos, p.pos)
		name := "_"
		if !p.take("_") {
			name = p.ident()
		}
		s.names = append(s.names, name)
		if !p.take(",") {
			break
		}
	}
	s.name, s.namePos = s.names[0], s.bindingPos[0]
	p.need(":=")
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
			if p.shortDeclarationAhead() {
				p.shortBindings(&s)
				s.kind = "receive"
				p.need("<-")
				s.value = p.beforeArrow()
			} else if p.word == "(" || p.word == "_" {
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
