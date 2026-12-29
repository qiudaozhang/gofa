package compiler

import (
	"fmt"
	"go/token"
	"io"
	"strings"
	"text/scanner"
)

type importSpec struct {
	path, alias string
	aliasPos    scanner.Position
	pathPos     scanner.Position
	local       bool
	stdlib      bool
}
type program struct {
	enums            []*enumeration
	name             string
	interfaces       map[string][]*function
	interfacePos     map[string]scanner.Position
	publicInterfaces map[string]bool
	records          []*record
	imports          []importSpec
	funcs            []*function
}
type record struct {
	public  bool
	pos     scanner.Position
	generic []param
	name    string
	fields  []field
}
type field struct {
	name    string
	typ     Type
	initial *expr
	public  bool
	pos     scanner.Position
}
type param struct {
	name    string
	typ     Type
	mutable bool
	pos     scanner.Position
}
type function struct {
	bodyStart, bodyEnd       int
	namePos                  scanner.Position
	generic                  []param
	test                     string
	abstract                 bool
	owner                    string
	mutable                  bool
	name                     string
	result                   Type
	params                   []param
	public, explicit, throws bool
	body                     []statement
	pos                      scanner.Position
}
type recordDestructurePlan struct {
	rec     *record
	binding bindings
	fields  []field
}

type statement struct {
	bodyStart, bodyEnd, otherStart, otherEnd int
	valueEnd                                 int
	recordPlan                               *recordDestructurePlan
	fields                                   []string
	fieldPos                                 []scanner.Position
	bindingPos                               []scanner.Position
	names                                    []string
	typ                                      Type
	op                                       string
	mutable                                  bool
	target                                   *expr
	kind, name                               string
	value                                    *expr
	body, other                              []statement
	pos                                      scanner.Position
	namePos                                  scanner.Position
}
type recordLiteralPlan struct {
	rec      *record
	binding  bindings
	fields   []field
	defaults []field
}

type selectorKind uint8

const (
	selectorGoField selectorKind = iota + 1
	selectorRecordField
	selectorRecordMethodValue
)

type selectorPlan struct {
	kind       selectorKind
	name       string
	typ        Type
	declared   Type // field type before generic substitution
	foreignPkg string
}

type expr struct {
	scopeStart, scopeEnd, recoveryStart, recoveryEnd int
	// Enum constructors, record literals, selectors and match subjects are
	// resolved by the type checker before lowering.
	enumType     *enumeration
	enumVariant  variant
	recordPlan   *recordLiteralPlan
	selectorPlan *selectorPlan
	// Free calls and function references are resolved by the type checker
	// before lowering.
	target              *function
	instance            bindings
	call                *callResolution
	localDecl           scanner.Position
	bindingPos          []scanner.Position
	fieldPos            []scanner.Position
	fieldLabeled        []bool
	atomPos, handlerPos scanner.Position
	shorthand           bool
	parts               []stringPart
	arms                []matchArm
	types               []Type
	goInst              *goInstance
	async               bool
	raw, deferred       bool
	base, index         *expr
	kind                string
	names               []string
	mutable, safe       bool
	atom                string
	args                []*expr
	left, right         *expr
	pos                 scanner.Position
	namePos             scanner.Position
	typ                 Type
	goAdapter           *goAdapter
	attempt             bool
	handler             string
	recovery            []statement
	thenBody, elseBody  []statement
}

const maxParseDepth = 256

func (p *parser) enter() {
	p.depth++
	if p.depth > maxParseDepth {
		fail(p.pos, "syntax nesting exceeds %d", maxParseDepth)
	}
}
func (p *parser) leave() { p.depth-- }

type sourceRange struct{ start, end int }

type parser struct {
	mapPos    func(scanner.Position) scanner.Position
	lastEnd   int
	cursor    int
	depth     int
	stopArrow bool
	source    string
	s         scanner.Scanner
	tok       rune
	word      string
	pos       scanner.Position
}

func parse(file string, r io.Reader) (out program, err error) {
	out, err = parseUnit(file, r)
	if err == nil && (out.name == "" || out.name == "main") && !out.hasMain() {
		err = fmt.Errorf("%s: missing fn main()", file)
	}
	return
}
func (p program) hasMain() bool {
	for _, f := range p.funcs {
		if f.key() == "main" {
			return true
		}
	}
	return false
}
func parseUnit(file string, r io.Reader) (out program, err error) {
	defer recoverDiagnostic(&err)
	if strings.ContainsAny(file, "\n\r") {
		return out, fmt.Errorf("invalid source filename")
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return out, err
	}
	p := new(parser)
	p.source = string(data)
	out.interfaces = map[string][]*function{}
	out.interfacePos = map[string]scanner.Position{}
	out.publicInterfaces = map[string]bool{}
	p.s.Init(strings.NewReader(p.source))
	p.s.Mode &^= scanner.ScanFloats
	p.s.Mode |= scanner.ScanInts
	p.s.Filename = file
	p.s.Error = func(s *scanner.Scanner, msg string) { fail(s.Position, "%s", msg) }
	p.next()
	if p.take("package") {
		out.name = p.ident()
	}
	for p.take("import") {
		local := p.take("gofa")
		stdlib := false
		if !local {
			stdlib = p.take("std")
		}
		if p.tok != scanner.String {
			fail(p.pos, "expected quoted import path")
		}
		spec := importSpec{path: p.word, pathPos: p.pos, local: local, stdlib: stdlib}
		p.next()
		if p.take("as") {
			spec.aliasPos = p.pos
			if p.take("_") {
				spec.alias = "_"
			} else {
				spec.alias = p.ident()
			}
		}
		out.imports = append(out.imports, spec)
	}
	seen := map[string]bool{}
	for p.tok != scanner.EOF {
		if p.take("test") {
			pos := p.pos
			if p.tok != scanner.String {
				fail(pos, "expected test name")
			}
			label := p.word
			p.next()
			body, span := p.blockRange()
			out.funcs = append(out.funcs, &function{pos: pos, test: label, throws: true, explicit: true, body: body, bodyStart: span.start, bodyEnd: span.end})
			continue
		}
		public := p.take("pub")
		if p.take("enum") {
			out.enums = append(out.enums, p.enumeration(public))
			continue
		}
		if p.take("interface") {
			ifacePos := p.pos
			name := p.ident()
			p.need("{")
			if _, ok := out.interfaces[name]; ok {
				fail(p.pos, "duplicate interface %s", name)
			}
			out.interfacePos[name] = ifacePos
			out.interfaces[name] = nil
			if public {
				out.publicInterfaces[name] = true
			}
			for !p.take("}") {
				m := p.signature(public, name)

				m.explicit = true
				out.interfaces[name] = append(out.interfaces[name], m)
			}
			continue
		}
		if p.take("struct") {
			recPos := p.pos
			rec := &record{public: public, pos: recPos, name: p.ident(), generic: p.typeParams()}
			p.need("{")
			for !p.take("}") {
				pub := p.take("pub")
				mut := p.take("mut")
				if p.word == "fn" {
					m := p.function(pub, rec.name)
					m.mutable = mut
					out.funcs = append(out.funcs, m)
					continue
				}
				if mut {
					fail(p.pos, "mut requires a method")
				}
				fieldPos := p.pos
				field := field{name: p.ident(), public: pub, pos: fieldPos}
				p.need(":")
				field.typ = p.typeName()
				if p.take("=") {
					field.initial = p.expression(0)
				}
				rec.fields = append(rec.fields, field)
				p.take(",")
			}
			out.records = append(out.records, rec)
			continue
		}
		f := p.function(public, "")
		if seen[f.name] {
			fail(f.pos, "duplicate function %s", f.name)
		}
		seen[f.name] = true
		out.funcs = append(out.funcs, f)
	}

	return
}

func isDigitByte(c byte) bool { return c >= '0' && c <= '9' }

// floatAhead looks past whitespace and comments to decide whether the next
// token is a decimal float. Range operators such as 0..<10 must keep integer
// tokenization, so ScanFloats is enabled only for clearly float-shaped tokens.
func (p *parser) floatAhead() bool {
	i := p.cursor
	for {
		for i < len(p.source) {
			switch p.source[i] {
			case ' ', '\t', '\r', '\n':
				i++
				continue
			}
			break
		}
		if i+1 < len(p.source) && p.source[i] == '/' && p.source[i+1] == '/' {
			i += 2
			for i < len(p.source) && p.source[i] != '\n' {
				i++
			}
			continue
		}
		if i+1 < len(p.source) && p.source[i] == '/' && p.source[i+1] == '*' {
			end := strings.Index(p.source[i+2:], "*/")
			if end < 0 {
				return false
			}
			i += 2 + end + 2
			continue
		}
		break
	}
	if i >= len(p.source) || !isDigitByte(p.source[i]) {
		return false
	}
	for i < len(p.source) && isDigitByte(p.source[i]) {
		i++
	}
	if i < len(p.source) && p.source[i] == '.' && i+1 < len(p.source) && isDigitByte(p.source[i+1]) {
		return true
	}
	if i < len(p.source) && (p.source[i] == 'e' || p.source[i] == 'E') {
		i++
		if i < len(p.source) && (p.source[i] == '+' || p.source[i] == '-') {
			i++
		}
		return i < len(p.source) && isDigitByte(p.source[i])
	}
	return false
}

func (p *parser) next() {
	if p.word != "" {
		p.lastEnd = p.pos.Offset + len(p.word)
	}
	p.s.Mode &^= scanner.ScanFloats
	if p.floatAhead() {
		p.s.Mode |= scanner.ScanFloats
	}
	p.tok = p.s.Scan()
	rawStart := p.s.Position.Offset
	p.word = p.s.TokenText()
	p.pos = p.s.Position
	if p.mapPos != nil {
		p.pos = p.mapPos(p.pos)
	}
	switch p.word {
	case "?", "+", "=", "!", "<", ">", "-", "&", "|":
		pair := p.word + string(p.s.Peek())
		switch pair {
		case "<-", "??", "?.", "+=", "-=", "==", "!=", "<=", ">=", "->", "=>", "&&", "||":
			p.word = pair
			p.s.Next()
		}
	}
	p.cursor = rawStart + len(p.word)
}
func (p *parser) take(w string) bool {
	if p.word != w {
		return false
	}
	p.next()
	return true
}
func (p *parser) need(w string) {
	if !p.take(w) {
		fail(p.pos, "expected %q, got %q", w, p.word)
	}
}
func (p *parser) ident() string {
	w := p.word
	switch w {
	case "mut", "fn", "let", "pub", "try", "throws", "throw", "catch", "discard", "_":
		fail(p.pos, "reserved name %q", w)
	}
	if p.tok != scanner.Ident || token.Lookup(w).IsKeyword() || strings.HasPrefix(w, "__gofa") {
		fail(p.pos, "expected identifier, got %q", w)
	}
	p.next()
	return w
}

// A type annotation may end immediately before the assignment operator.
func (p *parser) typeEnd() {
	if p.word == ">=" {
		p.word = "="
		p.tok = '='
		p.pos.Column++
		return
	}
	p.need(">")
}
func (p *parser) typeName() Type {
	p.enter()
	defer p.leave()
	start := p.pos
	stars := 0
	for p.take("*") {
		stars++
		if stars > maxParseDepth {
			fail(start, "pointer type exceeds %d", maxParseDepth)
		}
	}
	var typ Type
	if p.take("fn") {
		p.need("(")
		var args []Type
		for !p.take(")") {
			args = append(args, p.typeName())
			if !p.take(",") {
				p.need(")")
				break
			}
		}
		p.need("->")
		typ = typeFunc(args, p.typeName())
	} else {
		name := canonicalTypeName(p.ident())
		memberPos := scanner.Position{}
		if p.take(".") {
			memberPos = p.pos
			name += "." + p.ident()
		}
		switch name {
		case "List":
			p.need("<")
			typ = typeList(p.typeName())
			p.typeEnd()
		case "Map":
			p.need("<")
			key := p.typeName()
			p.need(",")
			typ = typeMap(key, p.typeName())
			p.typeEnd()
		default:
			if dir, ok := channelType[name]; ok {
				p.need("<")
				typ = typeChan(dir, p.typeName())
				p.typeEnd()
			} else {
				var args []Type
				if p.word == "<" {
					args = p.typeArgs()
				}
				typ = typeNamed(name, args)
			}
		}
		if memberPos.IsValid() {
			typ.memberPos = memberPos
		}
	}
	for ; stars > 0; stars-- {
		typ = typePointer(typ)
	}
	typ.pos = start
	if p.take("?") {
		typ = typeOptional(typ)
		typ.pos = start
	}
	return typ
}
func (p *parser) signature(public bool, owner string) *function {
	f := &function{pos: p.pos, public: public, owner: owner}
	p.need("fn")
	f.namePos = p.pos
	f.name = p.ident()
	f.generic = p.typeParams()
	if len(f.generic) > 0 && (owner != "" || f.name == "main") {
		fail(f.pos, "type parameters require a non-entry free function")
	}
	p.need("(")
	for !p.take(")") {
		mut := p.take("mut")
		pos := p.pos
		name := p.ident()
		p.need(":")
		f.params = append(f.params, param{name: name, typ: p.typeName(), mutable: mut, pos: pos})
		if !p.take(",") {
			p.need(")")
			break
		}
	}
	f.explicit = p.take("->")
	if f.explicit {
		if p.take("(") {
			p.need(")")
		} else {
			f.result = p.typeName()
		}
	} else if f.public {
		fail(f.pos, "public function %s requires an explicit return type (use -> () for no value)", f.name)
	}
	if p.word == "!" {
		fail(p.pos, "replace ! with throws")
	}
	f.throws = p.take("throws")
	if f.name == "main" && (f.public || len(f.params) > 0 || !f.result.IsZero()) {
		fail(f.pos, "main must be private with no parameters or value result")
	}
	return f
}
func (p *parser) function(public bool, owner string) *function {
	f := p.signature(public, owner)
	if p.take("=>") {
		start := p.pos.Offset
		f.body = []statement{{kind: "arrow", pos: p.pos, value: p.expression(0)}}
		f.bodyStart, f.bodyEnd = start, p.pos.Offset
	} else {
		body, span := p.blockRange()
		f.body = body
		f.bodyStart, f.bodyEnd = span.start, span.end
	}
	return f
}
func (p *parser) block() []statement {
	body, _ := p.blockRange()
	return body
}

func (p *parser) blockRange() ([]statement, sourceRange) {
	start := p.pos.Offset
	p.enter()
	defer p.leave()
	p.need("{")
	var body []statement
	for {
		if p.word == "}" {
			end := p.pos.Offset + 1
			p.next()
			return body, sourceRange{start, end}
		}
		st := statement{pos: p.pos}
		var span sourceRange
		switch {
		case p.word == "break" || p.word == "continue":
			st.kind = p.word
			p.next()
			p.take(";")
			body = append(body, st)
			continue
		case p.take("go"):
			st.kind = "go"
		case p.take("loop"):
			st.kind = "loop"
			st.body, span = p.blockRange()
			st.bodyStart, st.bodyEnd = span.start, span.end
			body = append(body, st)
			continue
		case p.take("select"):
			st.kind = "select"
			st.body = p.selectCases()
			body = append(body, st)
			continue
		case p.take("for"):
			st.kind = "for"
			st.mutable = p.take("mut")
			st.names, st.bindingPos = p.bindings()
			p.need("in")
			st.value = p.expression(0)
			if p.take(".") {
				p.need(".")
				st.op = p.word
				if !p.take("=") {
					p.need("<")
				}
				st.target = p.expression(0)
			}
			st.body, span = p.blockRange()
			st.bodyStart, st.bodyEnd = span.start, span.end
			body = append(body, st)
			continue
		case p.take("if"):
			st.kind = "if"
			if p.take("let") {
				st.namePos = p.pos
				st.name = p.ident()
				p.need("=")
			}
			st.value = p.expression(0)
			st.body, span = p.blockRange()
			st.bodyStart, st.bodyEnd = span.start, span.end
			if p.take("else") {
				st.other, span = p.blockRange()
				st.otherStart, st.otherEnd = span.start, span.end
			}
			body = append(body, st)
			continue
		case p.word == "let" || p.word == "var":
			st.mutable = p.word == "var"
			p.next()
			st.kind = "let"
			if p.word == "{" {
				p.next()
				st.fields = []string{}
				for !p.take("}") {
					fieldPos := p.pos
					field := p.ident()
					bindingPos := fieldPos
					binding := field
					if p.take(":") {
						bindingPos = p.pos
						if p.take("_") {
							binding = "_"
						} else {
							binding = p.ident()
						}
					}
					st.fields = append(st.fields, field)
					st.names = append(st.names, binding)
					st.fieldPos = append(st.fieldPos, fieldPos)
					st.bindingPos = append(st.bindingPos, bindingPos)
					if !p.take(",") {
						p.need("}")
						break
					}
				}
				if len(st.names) > 0 {
					st.name = st.names[0]
				}
			} else {
				if p.word != "(" {
					st.namePos = p.pos
				}
				st.names, st.bindingPos = p.bindings()
				st.name = st.names[0]
			}
			if p.take(":") {
				st.typ = p.typeName()
			}
			p.need("=")
		case p.take("assert"):
			st.kind = "assert"
		case p.take("defer"):
			st.kind = "defer"
		case p.take("throw"):
			st.kind = "throw"
		case p.take("discard"):
			st.kind = "discard"
		case p.take("return"):
			st.kind = "return"
			if p.word == "}" || p.word == ";" || p.pos.Line > st.pos.Line {
				p.take(";")
				body = append(body, st)
				continue
			}
		default:
			st.kind = "expr"
		}
		if st.kind == "let" && p.take("<-") {
			st.kind = "receive"
		}
		raw := st.kind == "let" && p.take("raw")
		start := p.s.Position.Offset
		st.value = p.expression(0)
		st.valueEnd = p.lastEnd
		if raw {
			if len(st.names) < 2 {
				fail(st.pos, "raw requires destructuring")
			}
			st.value.raw = true
		}
		if st.kind == "assert" {
			st.name = strings.TrimSpace(p.source[start:p.s.Position.Offset])
		}
		if st.kind == "expr" && p.take("<-") {
			st.kind = "send"
			st.target = st.value
			st.value = p.expression(0)
		}
		if st.kind == "expr" && (p.word == "=" || p.word == "+=" || p.word == "-=") {
			st.kind = "assign"
			st.target = st.value
			st.op = p.word
			p.next()
			st.value = p.expression(0)
		}
		if p.word == "?" {
			fail(st.pos, "replace postfix ? with try before the call")
		}
		p.take(";")
		body = append(body, st)
	}
}

var precedence = map[string]int{"||": 1, "&&": 2, "==": 3, "!=": 3, "<": 3, "<=": 3, ">": 3, ">=": 3, "+": 4, "-": 4, "*": 5, "/": 5, "%": 5}

func (p *parser) bindings() ([]string, []scanner.Position) {
	group := p.take("(")
	var names []string
	var positions []scanner.Position
	for {
		positions = append(positions, p.pos)
		names = append(names, p.ident())
		if !group || !p.take(",") {
			break
		}
	}
	if group {
		p.need(")")
	}
	return names, positions
}

func (p *parser) items(end string) []*expr {
	items := []*expr{}
	for !p.take(end) {
		mut := p.take("mut")
		a := p.expression(0)
		a.mutable = mut
		items = append(items, a)
		if !p.take(",") {
			p.need(end)
			break
		}
	}
	return items
}

func (p *parser) ifExpr(pos scanner.Position) *expr {
	p.need("if")
	cond := p.expression(0)
	thenBody, _ := p.blockRange()
	p.need("else")
	var elseBody []statement
	if p.word == "if" {
		nestedPos := p.pos
		nested := p.expression(0)
		elseBody = []statement{{kind: "expr", pos: nestedPos, value: nested}}
	} else {
		elseBody, _ = p.blockRange()
	}
	return &expr{pos: pos, kind: "if", left: cond, thenBody: thenBody, elseBody: elseBody}
}

func (p *parser) expression(min int) *expr {
	p.enter()
	defer p.leave()
	pos := p.pos
	if p.word == "if" {
		return p.ifExpr(pos)
	}
	attempt := p.take("try")
	e := &expr{pos: pos, atom: p.word, atomPos: p.pos}
	switch p.tok {
	case scanner.Int, scanner.Float, scanner.String:
		p.next()
	case scanner.Ident:
		if p.take("match") {
			return p.match(pos)
		}
		if p.take("throw") {
			e.kind = "raise"
			e.right = p.expression(0)
			return e
		}
		start := p.s.Position.Offset
		e.atom = p.ident()
		if p.genericCall(start + len(e.atom)) {
			e.types = p.typeArgs()
		}
		if !p.stopArrow && p.take("=>") {
			e.kind = "lambda"
			e.bindingPos = []scanner.Position{e.atomPos}
			e.right = p.expression(0)
			e.scopeStart, e.scopeEnd = e.pos.Offset, p.pos.Offset
			return e
		}
		if p.take("(") {
			e.args = p.items(")")
		} else if e.atom[0] >= 'A' && e.atom[0] <= 'Z' && p.take("{") {
			p.recordLiteral(e)
		}
	case '[':
		p.next()
		e.kind = "list"
		e.args = p.items("]")
	case '{':
		p.next()
		e.kind = "map"
		for !p.take("}") {
			k := p.expression(0)
			p.need(":")
			e.args = append(e.args, k, p.expression(0))
			if !p.take(",") {
				p.need("}")
				break
			}
		}
	case '(':
		p.next()
		if p.take(")") {
			p.need("=>")
			return &expr{pos: pos, kind: "lambda", right: p.expression(0)}
		}
		e = p.expression(0)
		names := []string{e.atom}
		positions := []scanner.Position{e.atomPos}
		for p.take(",") {
			positions = append(positions, p.pos)
			names = append(names, p.ident())
		}
		p.need(")")
		if !p.stopArrow && p.take("=>") {
			lambda := &expr{pos: pos, kind: "lambda", names: names, bindingPos: positions, atom: names[0], right: p.expression(0)}
			lambda.scopeStart, lambda.scopeEnd = pos.Offset, p.pos.Offset
			return lambda
		}
		if len(names) > 1 {
			fail(pos, "expected lambda")
		}
	case '!', '-':
		if p.word != "!" && p.word != "-" {
			fail(p.pos, "expected expression")
		}
		p.next()
		e.right = p.expression(5)
	default:
		fail(p.pos, "expected expression, got %q", p.word)
	}
	// Iterative parsing can still produce deeply recursive selector and
	// left-associative trees in later compiler passes.
	chain := 0
	checkChain := func() {
		chain++
		if chain > maxParseDepth {
			fail(p.pos, "expression chain exceeds %d", maxParseDepth)
		}
	}
	for {
		if p.take("[") {
			checkChain()
			e = &expr{pos: pos, kind: "index", base: e, index: p.expression(0)}
			if p.take(".") {
				p.need(".")
				p.need("<")
				e.kind = "slice"
				e.right = p.expression(0)
			}
			p.need("]")
			continue
		}
		if p.word == "." && p.s.Peek() == '.' {
			break
		}
		if p.word != "." && p.word != "?." {
			break
		}
		checkChain()
		safe := p.word == "?."
		p.next()
		namePos := p.pos
		start := p.s.Position.Offset
		name := p.word
		if name == "map" {
			p.next()
		} else {
			name = p.ident()
		}
		e = &expr{pos: pos, base: e, atom: name, safe: safe, namePos: namePos}
		if p.genericCall(start + len(name)) {
			e.types = p.typeArgs()
			if p.take("{") {
				e.atom = e.base.atom + "." + name
				e.base = nil
				p.recordLiteral(e)
				continue
			}
		}
		if p.word == "{" && len(name) > 0 && name[0] >= 'A' && name[0] <= 'Z' &&
			e.base != nil && e.base.base == nil && e.base.args == nil && e.base.kind == "" && !e.safe && p.recordFieldsAhead() {
			e.atom = e.base.atom + "." + name
			e.base = nil
			p.take("{")
			p.recordLiteral(e)
			continue
		}
		if p.take("(") {
			e.args = p.items(")")
		}
	}
	if attempt {
		if e.args == nil || e.kind != "" {
			fail(pos, "try requires a call")
		}
		e.attempt = true
		if p.take("catch") {
			e.handlerPos = p.pos
			e.handler = p.ident()
			recovery, span := p.blockRange()
			e.recovery = recovery
			e.recoveryStart, e.recoveryEnd = span.start, span.end
		}
	}
	for precedence[p.word] > min {
		checkChain()
		op := p.word
		pos := p.pos
		p.next()
		e = &expr{atom: op, pos: pos, left: e, right: p.expression(precedence[op])}
	}
	if min == 0 && p.take("??") {
		e = &expr{atom: "??", pos: pos, left: e, right: p.expression(0)}
	}
	return e
}

// A qualified name before a block can also be the subject of a match
// (e.g. match Status.Ready { Status.Ready => ... }). Only consume a record
// literal when the opening brace is followed by a field or an empty body.
func (p *parser) recordFieldsAhead() bool {
	var look scanner.Scanner
	look.Init(strings.NewReader(p.source[p.cursor:]))
	look.Error = func(*scanner.Scanner, string) {} // the main scanner reports errors
	switch look.Scan() {
	case '}':
		return true
	case scanner.Ident:
		switch look.Scan() {
		case ':', ',', '}':
			return true
		}
	}
	return false
}

func (p *parser) recordLiteral(e *expr) {
	e.kind = "record"
	for !p.take("}") {
		pos := p.pos
		v := &expr{pos: pos, atomPos: pos, atom: p.ident(), shorthand: true}
		e.names = append(e.names, v.atom)
		e.fieldPos = append(e.fieldPos, pos)
		labeled := p.take(":")
		e.fieldLabeled = append(e.fieldLabeled, labeled)
		if labeled {
			v = p.expression(0)
		}
		e.args = append(e.args, v)
		if !p.take(",") {
			p.need("}")
			break
		}
	}
}
