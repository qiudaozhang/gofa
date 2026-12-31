package compiler

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"go/token"
	"io"
	"sort"
	"strconv"
	"strings"
	"text/scanner"
	"unicode"
)

type importSpec struct {
	path, alias string
	aliasPos    scanner.Position
	pathPos     scanner.Position
	local       bool
	stdlib      bool
}
type program struct {
	migrations       []Lint
	embeddedStdlib   string
	declDigests      []string
	enums            []*enumeration
	name             string
	interfaces       map[string][]*function
	interfacePos     map[string]scanner.Position
	publicInterfaces map[string]bool
	records          []*record
	imports          []importSpec
	funcs            []*function
	consts           []*constant
}
type constant struct {
	pos, namePos scanner.Position
	name         string
	public       bool
	typ          Type
	value        *expr
}

func (c *constant) goName() string {
	if c.public {
		return exported(c.name)
	}
	if token.IsExported(c.name) {
		return "__gofaPrivate" + c.name
	}
	return c.name
}

type record struct {
	public  bool
	pos     scanner.Position
	generic []param
	name    string
	fields  []field
}
type field struct {
	jsonName, dbName string
	name             string
	typ              Type
	initial          *expr
	public           bool
	pos              scanner.Position
}
type param struct {
	name        string
	typ         Type
	defaultExpr *expr
	defaultRef  string
	mutable     bool
	pos         scanner.Position
}
type function struct {
	bodyStart, bodyEnd       int
	digest                   string
	namePos                  scanner.Position
	operator                 string
	unary                    bool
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
	guards                                   []statement
	bodyStart, bodyEnd, otherStart, otherEnd int
	valueEnd                                 int
	reused                                   []bool // same-block assignments in a short declaration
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
	callEnd      int
	bindingCount int // only the outer call of a destructuring declaration
	labels       []string
	sourceOrder  []int
	update       *expr
	opTarget     *function
	opUnary      bool
	opSwapped    bool

	scopeStart, scopeEnd, recoveryStart, recoveryEnd int
	// Enum constructors, record literals, selectors and match subjects are
	// resolved by the type checker before lowering.
	enumType     *enumeration
	enumVariant  variant
	recordPlan   *recordLiteralPlan
	selectorPlan *selectorPlan
	// Free calls and function references are resolved by the type checker
	// before lowering.
	target                              *function
	constDecl                           *constant
	instance                            bindings
	call                                *callResolution
	localDecl                           scanner.Position
	bindingPos                          []scanner.Position
	fieldPos                            []scanner.Position
	fieldLabeled                        []bool
	atomPos, handlerPos                 scanner.Position
	text                                string
	shorthand                           bool
	parts                               []stringPart
	arms                                []matchArm
	types                               []Type
	goInst                              *goInstance
	spread                              bool
	async                               bool
	raw, deferred                       bool
	expectThrow, keepOptional, narrowed bool
	throws                              bool
	widenInt                            bool
	base, index                         *expr
	kind                                string
	names                               []string
	mutable, safe                       bool
	atom                                string
	args                                []*expr
	left, right                         *expr
	pos                                 scanner.Position
	namePos                             scanner.Position
	typ                                 Type
	goAdapter                           *goAdapter
	goResult                            goResultMode
	handler                             string
	recovery                            []statement
	thenBody, elseBody                  []statement
	branchFlow                          controlFlow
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
	migrations []Lint
	mapPos     func(scanner.Position) scanner.Position
	lastEnd    int
	cursor     int
	tokenStart int
	scanBase   int
	scanLine   int
	scanColumn int
	depth      int
	stopArrow  bool
	source     string
	filename   string
	s          scanner.Scanner
	tok        rune
	word       string
	pos        scanner.Position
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
	data, err := io.ReadAll(r)
	if err != nil {
		return out, err
	}
	return parseSource(file, string(data))
}

func (p *parser) importAlias(spec *importSpec) {
	if spec.alias != "" {
		fail(p.pos, "import alias specified twice")
	}
	spec.aliasPos = p.pos
	if p.take("_") {
		spec.alias = "_"
	} else {
		spec.alias = p.ident()
	}
}

func parseSource(file, source string) (out program, err error) {
	defer recoverDiagnostic(&err)
	if strings.ContainsAny(file, "\n\r") {
		return out, fmt.Errorf("invalid source filename")
	}
	p := new(parser)
	p.source = source

	p.filename = file
	out.interfaces = map[string][]*function{}
	out.interfacePos = map[string]scanner.Position{}
	out.publicInterfaces = map[string]bool{}
	p.initScanner()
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
		spec := importSpec{path: "", pathPos: p.pos, local: local, stdlib: stdlib}
		if p.tok == scanner.Ident {
			p.importAlias(&spec)
		}
		if p.tok != scanner.String {
			fail(p.pos, "expected quoted import path")
		}
		spec.path = p.word
		spec.pathPos = p.pos
		p.next()
		if p.take("as") {
			p.importAlias(&spec)
			p.aliasLint(spec)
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
		if p.take("const") {
			c := &constant{pos: p.pos, namePos: p.pos, public: public}
			c.name = p.ident()
			if p.take(":") {
				c.typ = p.typeName()
			}
			p.need("=")
			c.value = p.expression(0)
			p.take(";")
			if seen[c.name] {
				fail(c.pos, "duplicate constant %s", c.name)
			}
			seen[c.name] = true
			out.consts = append(out.consts, c)
			continue
		}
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
				if len(m.generic) > 0 {
					fail(m.pos, "interface methods cannot declare type parameters")
				}
				for _, par := range m.params {
					if par.defaultExpr != nil {
						fail(par.pos, "interface method %s cannot have default parameters", m.name)
					}
				}
				m.explicit = true
				out.interfaces[name] = append(out.interfaces[name], m)
			}
			continue
		}
		if p.take("impl") {
			target := p.ident()
			if p.word == "<" {
				_ = p.typeParams()
			}
			p.need("{")
			for !p.take("}") {
				pub := p.take("pub")
				mut := p.take("mut")
				if p.word != "fn" {
					fail(p.pos, "expected fn in impl %s, got %q", target, p.word)
				}
				m := p.function(pub, target)
				m.mutable = mut
				out.funcs = append(out.funcs, m)
			}
			continue
		}
		if p.take("struct") {
			recPos := p.pos
			jsonKeys := map[string]bool{}
			dbKeys := map[string]bool{}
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
				for p.take("@") {
					switch p.word {
					case "json":
						if field.jsonName != "" {
							fail(p.pos, "duplicate @json")
						}
						field.jsonName = p.fieldTag(field, "json", "JSON")
					case "db":
						if field.dbName != "" {
							fail(p.pos, "duplicate @db")
						}
						field.dbName = p.fieldTag(field, "db", "SQL")
					default:
						fail(p.pos, "expected json or db field tag")
					}
				}
				if pub && field.dbName != "-" {
					key := field.dbName
					if key == "" {
						key = field.goName()
					}
					key = strings.ToLower(key)
					if prior, ok := dbKeys[key]; ok && (prior || field.dbName != "") {
						fail(fieldPos, "duplicate SQL field name %q", key)
					}
					dbKeys[key] = field.dbName != ""
				}
				if pub && field.jsonName != "-" {
					key := field.jsonName
					if key == "" {
						key = field.goName()
					}
					if jsonKeys[key] {
						fail(fieldPos, "duplicate JSON field name %q", key)
					}
					jsonKeys[key] = true
				}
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
	type bodyRange struct{ start, end int }
	var ranges []bodyRange
	for _, f := range out.funcs {
		if f.pos.Offset < 0 || f.pos.Offset > len(p.source) || f.bodyEnd < f.pos.Offset || f.bodyEnd > len(p.source) {
			continue
		}
		sum := sha256.Sum256([]byte(p.source[f.pos.Offset:f.bodyEnd]))
		f.digest = hex.EncodeToString(sum[:])
		if f.bodyStart >= 0 && f.bodyStart <= f.bodyEnd && f.bodyEnd <= len(p.source) {
			ranges = append(ranges, bodyRange{f.bodyStart, f.bodyEnd})
		}
	}
	sort.Slice(ranges, func(i, j int) bool { return ranges[i].start < ranges[j].start })
	var blanked strings.Builder
	last := 0
	for _, r := range ranges {
		if r.start < last {
			if r.end > last {
				last = r.end
			}
			continue
		}
		blanked.WriteString(p.source[last:r.start])
		blanked.WriteString("{}")
		last = r.end
	}
	blanked.WriteString(p.source[last:])
	declSource := p.filename + "\x00" + blanked.String()
	declSum := sha256.Sum256([]byte(declSource))
	out.migrations = p.migrations
	out.declDigests = append(out.declDigests, hex.EncodeToString(declSum[:]))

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

// Continue from the previous scanner reset instead of scanning the entire
// file prefix twice for each quoted string.
func (p *parser) localPosition(offset int) scanner.Position {
	start := scanner.Position{Filename: p.filename, Offset: p.scanBase, Line: p.scanLine, Column: p.scanColumn}
	return advancePosition(start, p.source[p.scanBase:offset])
}

func (p *parser) initScanner() {
	p.scanBase, p.scanLine, p.scanColumn = 0, 1, 1
	p.s.Init(strings.NewReader(p.source))
	p.initScannerState()
}

func (p *parser) resetScanner(offset int) {
	pos := p.localPosition(offset)
	p.scanBase, p.scanLine, p.scanColumn = offset, pos.Line, pos.Column
	p.s.Init(strings.NewReader(p.source[offset:]))
	p.initScannerState()
}

func (p *parser) initScannerState() {
	p.s.Mode &^= scanner.ScanFloats
	p.s.Mode |= scanner.ScanInts
	p.s.Filename = p.filename
	p.s.Error = func(s *scanner.Scanner, msg string) { fail(p.adjustPosition(s.Position), "%s", msg) }
}

func (p *parser) adjustPosition(pos scanner.Position) scanner.Position {
	pos.Offset += p.scanBase
	if pos.Line == 1 {
		pos.Column += p.scanColumn - 1
	}
	pos.Line += p.scanLine - 1
	if p.mapPos != nil {
		pos = p.mapPos(pos)
	}
	return pos
}

func (p *parser) sourcePosition(offset int) scanner.Position {
	pos := p.localPosition(offset)
	if p.mapPos != nil {
		pos = p.mapPos(pos)
	}
	return pos
}

func (p *parser) nextTokenStart() int {
	i := p.cursor
	for i < len(p.source) {
		switch p.source[i] {
		case ' ', '\t', '\r', '\n':
			i++
		case '/':
			if i+1 < len(p.source) && p.source[i+1] == '/' {
				i += 2
				for i < len(p.source) && p.source[i] != '\n' {
					i++
				}
				continue
			}
			if i+1 < len(p.source) && p.source[i+1] == '*' {
				end := strings.Index(p.source[i+2:], "*/")
				if end < 0 {
					return -1
				}
				i += 2 + end + 2
				continue
			}
			return -1
		default:
			return i
		}
	}
	return -1
}

func (p *parser) next() {
	if p.word != "" {
		p.lastEnd = p.pos.Offset + len(p.word)
	}
	p.s.Mode &^= scanner.ScanFloats
	if p.floatAhead() {
		p.s.Mode |= scanner.ScanFloats
	}
	if offset := p.nextTokenStart(); offset >= 0 && p.source[offset] == '"' {
		end, err := scanGofaString(p.source, offset, 0)
		if err != nil {
			fail(p.sourcePosition(offset), "%s", err)
		}
		p.tok = scanner.String
		p.word = p.source[offset:end]
		p.pos = p.sourcePosition(offset)
		p.tokenStart = offset
		p.cursor = end
		p.resetScanner(end)
		return
	}
	p.tok = p.s.Scan()
	p.tokenStart = p.scanBase + p.s.Position.Offset
	p.word = p.s.TokenText()
	p.pos = p.adjustPosition(p.s.Position)
	switch p.word {
	case ":", "?", "+", "=", "!", "<", ">", "-", "&", "|":
		pair := p.word + string(p.s.Peek())
		switch pair {
		case ":=", "<-", "??", "?.", "+=", "-=", "==", "!=", "<=", ">=", "->", "=>", "&&", "||":
			p.word = pair
			p.s.Next()
		}
	}
	p.cursor = p.tokenStart + len(p.word)
}

func scanGofaString(source string, start, nesting int) (int, error) {
	if nesting >= maxParseDepth {
		return 0, fmt.Errorf("string nesting exceeds %d", maxParseDepth)
	}
	if start >= len(source) || source[start] != '"' {
		return 0, errors.New("expected string")
	}
	multi := strings.HasPrefix(source[start:], tripleQuote)
	i := start + 1
	if multi {
		i += 2
	}
	for i < len(source) {
		switch source[i] {
		case '\\':
			i += 2
		case '\n':
			if !multi {
				return 0, errors.New("unterminated string")
			}
			i++
		case '"':
			if !multi {
				return i + 1, nil
			}
			if strings.HasPrefix(source[i:], tripleQuote) {
				return i + 3, nil
			}
			i++
		case '$':
			if i+1 < len(source) && source[i+1] == '{' {
				end, err := scanInterpolationBrace(source, i+1, nesting)
				if err != nil {
					return 0, err
				}
				i = end + 1
				continue
			}
			i++
		default:
			i++
		}
	}
	return 0, errors.New("unterminated string")
}

func scanInterpolationBrace(source string, open, nesting int) (int, error) {
	depth := 1
	for i := open + 1; i < len(source); {
		switch source[i] {
		case '"':
			end, err := scanGofaString(source, i, nesting+1)
			if err != nil {
				return 0, err
			}
			i = end
		case '\\':
			if i+1 < len(source) && source[i+1] == '"' {
				i += 2
				closed := false
				for i < len(source) {
					if source[i] == '\\' && i+1 < len(source) && source[i+1] == '"' {
						i += 2
						closed = true
						break
					}
					if source[i] == '"' {
						i++
						closed = true
						break
					}
					if source[i] == '\\' {
						i += 2
						continue
					}
					i++
				}
				if !closed {
					return 0, errors.New("unterminated string")
				}
				continue
			}
			i += 2
		case '`':
			i++
			for i < len(source) && source[i] != '`' {
				i++
			}
			if i >= len(source) {
				return 0, errors.New("unterminated raw string")
			}
			i++
		case '\'':
			i++
			for i < len(source) {
				if source[i] == '\\' {
					i += 2
					continue
				}
				if source[i] == '\'' {
					i++
					break
				}
				i++
			}
		case '/':
			if i+1 < len(source) && source[i+1] == '/' {
				i += 2
				for i < len(source) && source[i] != '\n' {
					i++
				}
				continue
			}
			if i+1 < len(source) && source[i+1] == '*' {
				end := strings.Index(source[i+2:], "*/")
				if end < 0 {
					return 0, errors.New("unterminated comment")
				}
				i += 2 + end + 2
				continue
			}
			i++
		case '{':
			depth++
			i++
		case '}':
			depth--
			if depth == 0 {
				return i, nil
			}
			i++
		default:
			i++
		}
	}
	return 0, errors.New("unterminated interpolation")
}

func (p *parser) fieldTag(f field, tag, label string) string {
	p.need(tag)
	p.need("(")
	key, err := strconv.Unquote(p.word)
	if err != nil || key == "" || !strings.HasPrefix(p.word, "\"") {
		fail(p.pos, "expected a non-empty %s field name", label)
	}
	for _, ch := range key {
		if !unicode.IsLetter(ch) && !unicode.IsDigit(ch) && !strings.ContainsRune("_-.", ch) {
			fail(p.pos, "invalid %s field name %q", label, key)
		}
	}
	if !f.public {
		fail(f.pos, "@%s requires a pub field", tag)
	}
	p.next()
	p.need(")")
	return key
}

// forRangeAhead distinguishes `for bindings in expr` from a condition loop
// such as `for rows.Next()`. It only scans the current header before `{`.
func (p *parser) forRangeAhead() bool {
	if p.word == "mut" {
		return true
	}
	offset := p.tokenStart + len(p.word)
	if p.word == "(" {
		end := p.matchingParen(p.tokenStart)
		if end < 0 {
			return false
		}
		offset = end + 1
	}
	return p.keywordAt(offset) == "in"
}

func (p *parser) keywordAt(offset int) string {
	i := offset
	for i < len(p.source) {
		c := p.source[i]
		switch {
		case c == ' ' || c == '\t' || c == '\r' || c == '\n':
			i++
		case c == '/' && i+1 < len(p.source) && p.source[i+1] == '/':
			i += 2
			for i < len(p.source) && p.source[i] != '\n' {
				i++
			}
		case c == '/' && i+1 < len(p.source) && p.source[i+1] == '*':
			end := strings.Index(p.source[i+2:], "*/")
			if end < 0 {
				return ""
			}
			i += 2 + end + 2
		case c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c == '_':
			start := i
			i++
			for i < len(p.source) {
				c = p.source[i]
				if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' {
					i++
					continue
				}
				break
			}
			return p.source[start:i]
		default:
			return ""
		}
	}
	return ""
}

func (p *parser) matchingParen(open int) int {
	depth := 0
	for i := open; i < len(p.source); i++ {
		switch p.source[i] {
		case '(':
			depth++
		case ')':
			depth--
			if depth == 0 {
				return i
			}
		case '"', '`', '\'':
			quote := p.source[i]
			i++
			for i < len(p.source) && p.source[i] != quote {
				if p.source[i] == '\\' && quote != '`' {
					i++
				}
				i++
			}
		}
	}
	return -1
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
	case "mut", "fn", "let", "pub", "throws", "throw", "catch", "discard", "_":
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
func defaultHelperName(owner, name, param string, index int) string {
	raw := "GofaDefault_" + owner + "_" + name + "_" + strconv.Itoa(index) + "_" + param
	var b strings.Builder
	for _, r := range raw {
		if r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		} else {
			b.WriteByte('_')
		}
	}
	return b.String()
}

func overloadOperator(op string) bool {
	switch op {
	case "+", "-", "*", "/", "%", "==", "!=", "<", "<=", ">", ">=", "!":
		return true
	}
	return false
}

func (p *parser) signature(public bool, owner string) *function {
	f := &function{pos: p.pos, public: public, owner: owner}
	p.need("fn")
	f.namePos = p.pos
	if p.take("operator") {
		op := p.word
		if !overloadOperator(op) {
			fail(p.pos, "unsupported overloaded operator %q", op)
		}
		p.next()
		f.operator = op
		f.name = "operator" + op
	} else {
		f.name = p.ident()
	}
	f.generic = p.typeParams()
	if len(f.generic) > 0 && owner == "" && f.name == "main" {
		fail(f.pos, "main cannot declare type parameters")
	}
	p.need("(")
	for !p.take(")") {
		mut := p.take("mut")
		pos := p.pos
		name := p.ident()
		p.need(":")
		par := param{name: name, typ: p.typeName(), mutable: mut, pos: pos}
		if p.take("=") {
			if mut {
				fail(pos, "mutable parameter %s cannot have a default value", name)
			}
			par.defaultExpr = p.expression(0)
		}
		f.params = append(f.params, par)
		if !p.take(",") {
			p.need(")")
			break
		}
	}
	if f.operator != "" {
		if len(f.params) == 0 && (f.operator == "-" || f.operator == "!") {
			f.unary = true
		} else if len(f.params) != 1 {
			fail(f.pos, "operator %s requires exactly one operand (unary - requires none)", f.operator)
		}
	}
	seenDefault := false
	for i := range f.params {
		par := &f.params[i]
		if par.defaultExpr != nil {
			seenDefault = true
			if !f.unary {
				par.defaultRef = defaultHelperName(f.owner, f.name, par.name, i)
			}
		} else if seenDefault {
			fail(par.pos, "required parameter %s cannot follow a parameter with a default value", par.name)
		}
	}
	f.explicit = p.take("->")
	if f.explicit {
		if p.take("(") {
			if !p.take(")") {
				var results []Type
				for {
					results = append(results, p.typeName())
					if !p.take(",") {
						p.need(")")
						break
					}
				}
				if len(results) == 1 {
					f.result = results[0]
				} else {
					f.result = typeTuple(results)
				}
			}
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
		// Capture the source location before parsing advances to the next token
		// (possibly EOF immediately after a string literal).
		start := p.pos
		f.body = []statement{{kind: "arrow", pos: start, value: p.expression(0)}}
		f.bodyStart, f.bodyEnd = start.Offset, p.pos.Offset
	} else {
		body, span := p.blockRange()
		f.body = body
		f.bodyStart, f.bodyEnd = span.start, span.end
	}
	return f
}
func (p *parser) ifStatement(st statement) statement {
	st.kind = "if"
	if p.take("let") {
		st.namePos = p.pos
		st.name = p.ident()
		p.need("=")
	}
	if st.name == "" {
		st.value = p.expression(0)
	} else {
		st.value = p.expression(2)
		for p.take("&&") {
			if len(st.guards) >= maxParseDepth {
				fail(p.pos, "if let chain exceeds %d", maxParseDepth)
			}
			guard := statement{pos: p.pos}
			if p.take("let") {
				guard.namePos = p.pos
				guard.name = p.ident()
				p.need("=")
			}
			guard.value = p.expression(2)
			st.guards = append(st.guards, guard)
		}
	}
	var span sourceRange
	st.body, span = p.blockRange()
	st.bodyStart, st.bodyEnd = span.start, span.end
	if p.take("else") {
		if p.word == "if" {
			start := p.pos.Offset
			nestedPos := p.pos
			p.next()
			p.enter()
			defer p.leave()
			nested := p.ifStatement(statement{pos: nestedPos})
			st.other = []statement{nested}
			st.otherStart = start
			st.otherEnd = nested.bodyEnd
			if nested.otherEnd > st.otherEnd {
				st.otherEnd = nested.otherEnd
			}
			return st
		}
		st.other, span = p.blockRange()
		st.otherStart, st.otherEnd = span.start, span.end
	}
	return st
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
		body = append(body, p.parseStatement())
	}
}

func (p *parser) parseStatement() statement {
	st := statement{pos: p.pos}
	var span sourceRange
	switch {
	case p.word == "break" || p.word == "continue":
		st.kind = p.word
		p.next()
		p.take(";")
		return st
	case p.take("go"):
		st.kind = "go"
	case p.take("select"):
		st.kind = "select"
		st.body = p.selectCases()
		return st
	case p.word == "while":
		fail(st.pos, "use for instead of while")
	case p.word == "for" || p.word == "loop":
		legacy := p.word == "loop"
		if legacy {
			p.migrate(st.pos, "loop", "for", "Use an unconditional for loop")
		}
		p.next()
		if legacy || p.word == "{" {
			st.kind = "loop"
			st.body, span = p.blockRange()
			st.bodyStart, st.bodyEnd = span.start, span.end
			return st
		}
		st.kind = "for"
		if !p.forRangeAhead() {
			st.value = p.expression(0)
			st.body, span = p.blockRange()
			st.bodyStart, st.bodyEnd = span.start, span.end
			return st
		}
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
		return st
	case p.take("if"):
		return p.ifStatement(st)
	case p.shortDeclarationAhead():
		p.shortBindings(&st)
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
	case p.take("expectThrow"):
		p.migrate(st.pos, "expectThrow", "assert throws", "Use assert throws")
		st.kind, st.op = "expectThrow", "expectThrow"
	case p.take("assert"):
		st.kind = "assert"
		if p.take("throws") {
			st.kind, st.op = "expectThrow", "assert throws"
		}
	case p.take("defer"):
		st.kind = "defer"
		if p.take("discard") {
			st.op = "discard"
		}
	case p.take("throw"):
		st.kind = "throw"
	case p.take("discard"):
		st.kind = "discard"
		p.migrate(st.pos, "discard", "", "Call directly and propagate errors")
	case p.take("return"):
		st.kind = "return"
		if p.word == "}" || p.word == "," || p.word == ";" || p.pos.Line > st.pos.Line {
			p.take(";")
			return st
		}
	default:
		st.kind = "expr"
	}
	if st.kind == "let" && p.take("<-") {
		st.kind = "receive"
	}
	raw := st.kind == "let" && p.take("raw")
	start := p.tokenStart
	st.value = p.expression(0)
	if st.op == ":=" && st.kind == "let" && !raw && len(st.names) > 1 && p.word == "," {
		values := []*expr{st.value}
		for len(values) < len(st.names) && p.take(",") {
			values = append(values, p.expression(0))
		}
		st.value = &expr{kind: "tuple", pos: st.value.pos, args: values}
	}
	// Preserve the migration hint for a standalone legacy "try f()"
	// without treating try as a keyword in expressions or declarations.
	if st.kind == "expr" && isSimpleIdentifier(st.value) && st.value.atom == "try" && p.tok == scanner.Ident && p.pos.Line == st.pos.Line {
		fail(st.pos, "remove try: calls propagate automatically in throws functions; use catch to recover")
	}
	st.valueEnd = p.lastEnd
	if raw {
		if len(st.names) < 2 {
			fail(st.pos, "raw requires destructuring")
		}
		st.value.raw = true
	}
	if st.kind == "expectThrow" {
		if st.value.args == nil || st.value.kind != "" {
			fail(st.pos, "%s requires a call", st.op)
		}
		st.value.expectThrow = true
	}
	if st.kind == "assert" {
		st.name = strings.TrimSpace(p.source[start:p.tokenStart])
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
		fail(st.pos, "remove postfix ?: calls propagate automatically in throws functions")
	}
	p.take(";")
	return st
}

var precedence = map[string]int{"||": 1, "&&": 2, "==": 3, "!=": 3, "<": 3, "<=": 3, ">": 3, ">=": 3, "+": 4, "-": 4, "*": 5, "/": 5, "%": 5}

func (p *parser) bindings() ([]string, []scanner.Position) {
	group := p.take("(")
	var names []string
	var positions []scanner.Position
	for {
		positions = append(positions, p.pos)
		if group && p.take("_") {
			names = append(names, "_")
		} else {
			names = append(names, p.ident())
		}
		if !group || !p.take(",") {
			break
		}
	}
	if group {
		p.need(")")
	}
	return names, positions
}

func (p *parser) items(end string, call *expr) []*expr {
	items := []*expr{}
	for !p.take(end) {
		if call != nil && p.take(".") {
			p.need(".")
			p.need(".")
			call.spread = true
			items = append(items, p.expression(0))
			p.take(",")
			if !p.take(end) {
				fail(p.pos, "spread argument must be last")
			}
			break
		}
		mut := p.take("mut")
		a := p.expression(0)
		if call != nil && p.take(":") {
			if mut || !isSimpleIdentifier(a) || !token.IsIdentifier(a.atom) {
				fail(a.pos, "expected parameter name")
			}
			if call.labels == nil {
				call.labels = make([]string, len(items))
			}
			call.labels = append(call.labels, a.atom)
			mut = p.take("mut")
			a = p.expression(0)
		} else if call != nil && call.labels != nil {
			fail(a.pos, "positional argument after named argument")
		}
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
	startOffset := p.tokenStart
	if p.word == "if" {
		return p.ifExpr(pos)
	}
	e := &expr{pos: pos, atom: p.word, atomPos: p.pos}
	switch p.tok {
	case scanner.Int, scanner.Float, scanner.String, scanner.RawString, scanner.Char:
		if strings.HasPrefix(e.atom, tripleQuote) && !strings.Contains(e.atom, "${") {
			e.atom = strconv.Quote(multilineText(e.atom[3 : len(e.atom)-3]))
		}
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
		start := p.tokenStart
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
			e.args = p.items(")", e)
			e.callEnd = p.lastEnd
		} else if e.atom[0] >= 'A' && e.atom[0] <= 'Z' && p.take("{") {
			p.recordLiteral(e)
		}
	case '[':
		p.next()
		e.kind = "list"
		e.args = p.items("]", nil)
	case '{':
		p.next()
		e.kind = "map"
		if !p.take("}") {
			p.mapEntries(e, p.expression(0))
		}
	case '(':
		p.next()
		if p.take(")") {
			p.need("=>")
			return &expr{pos: pos, kind: "lambda", right: p.expression(0)}
		}
		items := []*expr{}
		for {
			items = append(items, p.expression(0))
			if !p.take(",") {
				break
			}
		}
		p.need(")")
		if !p.stopArrow && p.take("=>") {
			names := make([]string, len(items))
			positions := make([]scanner.Position, len(items))
			for i, item := range items {
				if item.kind != "" || item.base != nil || item.args != nil || item.left != nil || item.right != nil || item.atom == "" {
					fail(item.pos, "expected lambda parameter")
				}
				names[i] = item.atom
				positions[i] = item.atomPos
			}
			lambda := &expr{pos: pos, kind: "lambda", names: names, bindingPos: positions, atom: names[0], right: p.expression(0)}
			lambda.scopeStart, lambda.scopeEnd = pos.Offset, p.pos.Offset
			return lambda
		}
		if len(items) > 1 {
			e = &expr{pos: pos, kind: "tuple", args: items}
		} else {
			e = items[0]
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
		// A checked unwrap is shorthand for lazy error propagation.
		if p.word == "!" && p.lastEnd == p.pos.Offset {
			checkChain()
			at := p.pos
			p.next()
			msg := &expr{pos: at, atom: strconv.Quote(fmt.Sprintf("missing optional value at line %d", at.Line))}
			cause := &expr{pos: at, atom: "error", args: []*expr{msg}}
			e = &expr{pos: pos, atom: "??", left: e, right: &expr{pos: at, kind: "raise", right: cause}}
			continue
		}
		if p.take("[") {
			checkChain()
			e = &expr{pos: pos, kind: "index", base: e}
			if p.word == "." && p.s.Peek() == '.' {
				p.take(".")
				p.need(".")
				e.kind = "slice"
				if p.take("<") {
					e.right = p.expression(0)
				}
				p.need("]")
				continue
			}
			e.index = p.expression(0)
			if p.take(".") {
				p.need(".")
				e.kind = "slice"
				if p.take("<") {
					e.right = p.expression(0)
				}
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
		start := p.tokenStart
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
			e.args = p.items(")", e)
			e.callEnd = p.lastEnd
		}
	}
	if p.take("catch") {
		if (e.args == nil || e.kind != "") && e.left == nil {
			fail(pos, "catch requires a call")
		}
		e.handlerPos = p.pos
		e.handler = p.ident()
		recovery, span := p.blockRange()
		e.recovery = recovery
		e.recoveryStart, e.recoveryEnd = span.start, span.end
	}
	if e.text == "" && startOffset >= 0 && startOffset <= p.lastEnd && p.lastEnd <= len(p.source) {
		e.text = strings.TrimSpace(p.source[startOffset:p.lastEnd])
	}
	for precedence[p.word] > min {
		checkChain()
		op := p.word
		pos := p.pos
		p.next()
		e = &expr{atom: op, pos: pos, left: e, right: p.expression(precedence[op])}
		if startOffset >= 0 && startOffset <= p.lastEnd && p.lastEnd <= len(p.source) {
			e.text = strings.TrimSpace(p.source[startOffset:p.lastEnd])
		}
	}
	if min == 0 && p.take("??") {
		e = &expr{atom: "??", pos: pos, left: e, right: p.expression(0)}
		if startOffset >= 0 && startOffset <= p.lastEnd && p.lastEnd <= len(p.source) {
			e.text = strings.TrimSpace(p.source[startOffset:p.lastEnd])
		}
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
	case '.':
		return look.Scan() == '.'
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
		if p.take(".") {
			p.need(".")
			e.update = p.expression(0)
			p.take(",")
			p.need("}")
			break
		}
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

// mapEntries also handles the first key parsed in a braced match arm.
func (p *parser) mapEntries(e, key *expr) {
	for {
		p.need(":")
		e.args = append(e.args, key, p.expression(0))
		if !p.take(",") {
			p.need("}")
			return
		}
		if p.take("}") {
			return
		}
		key = p.expression(0)
	}
}
