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
	local       bool
}
type program struct {
	enums            []*enumeration
	name             string
	interfaces       map[string][]*function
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
}
type param struct {
	name    string
	typ     Type
	mutable bool
}
type function struct {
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
type statement struct {
	names       []string
	typ         Type
	op          string
	mutable     bool
	target      *expr
	kind, name  string
	value       *expr
	body, other []statement
	pos         scanner.Position
}
type expr struct {
	arms          []matchArm
	types         []Type
	async         bool
	raw, deferred bool
	base, index   *expr
	kind          string
	names         []string
	mutable, safe bool
	atom          string
	args          []*expr
	left, right   *expr
	pos           scanner.Position
	attempt       bool
	handler       string
	recovery      []statement
}
type parser struct {
	stopArrow bool
	source    string
	s         scanner.Scanner
	tok       rune
	word      string
	pos       scanner.Position
}

// Diagnostic carries a source position, a stable error code and a message.
// Compiler-generated diagnostics use this type directly; diagnostics that
// originate in generated Go are converted at the codegen boundary.
type Diagnostic struct {
	Pos     scanner.Position
	Code    string
	Message string
}

func (d *Diagnostic) Error() string {
	body := d.Message
	if d.Code != "" {
		body = d.Code + ": " + body
	}
	if d.Pos.Filename == "" && d.Pos.Line == 0 {
		return body
	}
	return d.Pos.String() + ": " + body
}

func newDiagnostic(pos scanner.Position, message string) *Diagnostic {
	code, rest := splitCode(message)
	if code == "" {
		code = classifyCode(message)
	}
	return &Diagnostic{Pos: pos, Code: code, Message: rest}
}

func splitCode(message string) (string, string) {
	if len(message) >= 7 && message[0] == 'E' && message[5] == ':' &&
		message[1] >= '0' && message[1] <= '9' &&
		message[2] >= '0' && message[2] <= '9' &&
		message[3] >= '0' && message[3] <= '9' &&
		message[4] >= '0' && message[4] <= '9' {
		return message[:5], strings.TrimSpace(message[6:])
	}
	return "", message
}

func classifyCode(message string) string {
	switch {
	case strings.HasPrefix(message, "E0201:"):
		return "E0201"
	case strings.HasPrefix(message, "E0301:"):
		return "E0301"
	case strings.Contains(message, "non-exhaustive"):
		return "E0401"
	case strings.Contains(message, "undefined:") || strings.Contains(message, "unknown "):
		return "E0102"
	case strings.Contains(message, "cannot use"):
		return "E0103"
	default:
		return "E0100"
	}
}

func fail(pos scanner.Position, format string, args ...any) {
	panic(newDiagnostic(pos, fmt.Sprintf(format, args...)))
}

func failCode(pos scanner.Position, code, format string, args ...any) {
	panic(&Diagnostic{Pos: pos, Code: code, Message: fmt.Sprintf(format, args...)})
}

func recoverDiagnostic(err *error) {
	if v := recover(); v != nil {
		if d, ok := v.(*Diagnostic); ok {
			*err = d
		} else if d, ok := v.(Diagnostic); ok {
			*err = &d
		} else {
			panic(v)
		}
	}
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
		local := p.take("gora")
		if p.tok != scanner.String {
			fail(p.pos, "expected quoted Go import path")
		}
		spec := importSpec{path: p.word, local: local}
		p.next()
		if p.take("as") {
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
			out.funcs = append(out.funcs, &function{pos: pos, test: label, throws: true, explicit: true, body: p.block()})
			continue
		}
		public := p.take("pub")
		if p.take("enum") {
			out.enums = append(out.enums, p.enumeration(public))
			continue
		}
		if p.take("interface") {
			name := p.ident()
			p.need("{")
			if _, ok := out.interfaces[name]; ok {
				fail(p.pos, "duplicate interface %s", name)
			}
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
				field := field{name: p.ident(), public: pub}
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

func (p *parser) next() {
	p.tok = p.s.Scan()
	p.word = p.s.TokenText()
	p.pos = p.s.Position
	switch p.word {
	case "?", "+", "=", "!", "<", ">", "-", "&", "|":
		pair := p.word + string(p.s.Peek())
		switch pair {
		case "<-", "??", "?.", "+=", "-=", "==", "!=", "<=", ">=", "->", "=>", "&&", "||":
			p.word = pair
			p.s.Next()
		}
	}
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
	if p.tok != scanner.Ident || token.Lookup(w).IsKeyword() || strings.HasPrefix(w, "__gora") {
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
		return typeFunc(args, p.typeName())
	}
	name := p.ident()
	if p.take(".") {
		name += "." + p.ident()
	}
	var typ Type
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
	if p.take("?") {
		typ = typeOptional(typ)
	}
	return typ
}
func (p *parser) signature(public bool, owner string) *function {
	f := &function{pos: p.pos, public: public, owner: owner}
	p.need("fn")
	f.name = p.ident()
	f.generic = p.typeParams()
	if len(f.generic) > 0 && (owner != "" || f.name == "main") {
		fail(f.pos, "type parameters require a non-entry free function")
	}
	p.need("(")
	for !p.take(")") {
		mut := p.take("mut")
		name := p.ident()
		p.need(":")
		f.params = append(f.params, param{name, p.typeName(), mut})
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
		f.body = []statement{{kind: "arrow", pos: p.pos, value: p.expression(0)}}
	} else {
		f.body = p.block()
	}
	return f
}
func (p *parser) block() []statement {
	p.need("{")
	var body []statement
	for !p.take("}") {
		st := statement{pos: p.pos}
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
			st.body = p.block()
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
			st.names = p.bindings()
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
			st.body = p.block()
			body = append(body, st)
			continue
		case p.take("if"):
			st.kind = "if"
			if p.take("let") {
				st.name = p.ident()
				p.need("=")
			}
			st.value = p.expression(0)
			st.body = p.block()
			if p.take("else") {
				st.other = p.block()
			}
			body = append(body, st)
			continue
		case p.word == "let" || p.word == "var":
			st.mutable = p.word == "var"
			p.next()
			st.kind = "let"
			st.names = p.bindings()
			st.name = st.names[0]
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
		start := p.pos.Offset
		st.value = p.expression(0)
		if raw {
			if len(st.names) < 2 {
				fail(st.pos, "raw requires destructuring")
			}
			st.value.raw = true
		}
		if st.kind == "assert" {
			st.name = strings.TrimSpace(p.source[start:p.pos.Offset])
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
	return body
}

var precedence = map[string]int{"||": 1, "&&": 2, "==": 3, "!=": 3, "<": 3, "<=": 3, ">": 3, ">=": 3, "+": 4, "-": 4, "*": 5, "/": 5, "%": 5}

func (p *parser) bindings() []string {
	if !p.take("(") {
		return []string{p.ident()}
	}
	names := []string{p.ident()}
	for p.take(",") {
		names = append(names, p.ident())
	}
	p.need(")")
	return names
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

func (p *parser) expression(min int) *expr {
	pos := p.pos
	attempt := p.take("try")
	e := &expr{pos: pos, atom: p.word}
	switch p.tok {
	case scanner.Int, scanner.String:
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
		start := p.pos.Offset
		e.atom = p.ident()
		if p.genericCall(start + len(e.atom)) {
			e.types = p.typeArgs()
		}
		if !p.stopArrow && p.take("=>") {
			e.kind = "lambda"
			e.right = p.expression(0)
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
		for p.take(",") {
			names = append(names, p.ident())
		}
		p.need(")")
		if !p.stopArrow && p.take("=>") {
			return &expr{pos: pos, kind: "lambda", names: names, atom: names[0], right: p.expression(0)}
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
	for {
		if p.take("[") {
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
		safe := p.word == "?."
		p.next()
		start := p.pos.Offset
		name := p.word
		if name == "map" {
			p.next()
		} else {
			name = p.ident()
		}
		e = &expr{pos: pos, base: e, atom: name, safe: safe}
		if p.genericCall(start + len(name)) {
			e.types = p.typeArgs()
			if p.take("{") {
				e.atom = e.base.atom + "." + name
				e.base = nil
				p.recordLiteral(e)
				continue
			}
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
			e.handler = p.ident()
			e.recovery = p.block()
		}
	}
	for precedence[p.word] > min {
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

func (p *parser) recordLiteral(e *expr) {
	e.kind = "record"
	for !p.take("}") {
		v := &expr{pos: p.pos, atom: p.ident()}
		e.names = append(e.names, v.atom)
		if p.take(":") {
			v = p.expression(0)
		}
		e.args = append(e.args, v)
		if !p.take(",") {
			p.need("}")
			break
		}
	}
}
