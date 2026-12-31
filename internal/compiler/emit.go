package compiler

import (
	"context"
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/importer"
	goparser "go/parser"
	goscanner "go/scanner"
	"go/token"
	"go/types"
	"io"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"text/scanner"
	"unicode"
	"unicode/utf8"
)

type signature struct {
	callee irExpr
	name   string
	result Type
	throws bool
}
type compiler struct {
	lints          []Lint
	locals         []*localCandidate
	syms           *packageSymbols
	local          map[string]bool
	methodImports  map[string]bool
	foreign        map[string]types.Type
	aliases        map[string]string
	helpers        map[string]bool
	packageHelpers map[string]bool
	packageWrap    bool
	packages       map[string]*types.Package
	generated      map[string]string
	wrap           bool
	active         map[string]bool
	imports        map[string]string
	imp            types.Importer
	probe          *probeState
	pathName       string
	// Synthetic go/types view of declarations in the package being compiled.
	// It is used only while type checking generic Go interoperability; the
	// authoritative definitions are the generated Go source checked afterwards.
	localPkg     *types.Package
	localOrigins map[string]*types.Named
	localOption  *types.Named
	localTypes   map[string]types.Type
	localErrors  map[string]error
	typedSpans   map[string][]typedSpan
	uses         []SymbolUse
	importSites  map[string]scanner.Position
	autoImports  map[string]string // import path -> generated alias
	adapters     []*goAdapter
	results      map[*function]Type
	resolver     *resolver
	disk         *functionDisk
	funcContext  string
}

func (f *function) key() string {
	if f.owner == "" {
		return f.name
	}
	if f.operator != "" {
		return f.owner + "." + operatorKey(f.operator, f.unary)
	}
	return f.owner + "." + f.name
}

func operatorKey(op string, unary bool) string {
	if unary {
		return "operator unary " + op
	}
	return "operator" + op
}

func operatorGoName(op string, unary, public bool) string {
	names := map[string]string{
		"+": "Add", "-": "Sub", "*": "Mul", "/": "Div", "%": "Mod",
		"==": "Eq", "!=": "Ne", "<": "Lt", "<=": "Le", ">": "Gt", ">=": "Ge", "!": "Not",
	}
	name := names[op]
	if unary && op == "-" {
		name = "Neg"
	}
	if !public {
		return "op" + name
	}
	return "Op" + name
}

func (f *function) goName() string {
	if f.key() == "main" && f.throws {
		return "__gofaMain"
	}
	if f.genericMethod() {
		prefix := "__gofaMethod"
		if f.public {
			prefix = "GofaMethod"
		}
		return fmt.Sprintf("%s%d_%s_%s", prefix, len(f.owner), f.owner, f.name)
	}
	if f.operator != "" {
		return operatorGoName(f.operator, f.unary, f.public)
	}
	if !f.public {
		if token.IsExported(f.name) {
			return "__gofaPrivate" + f.name
		}
		return f.name
	}
	first, n := utf8.DecodeRuneInString(f.name)
	return string(unicode.ToUpper(first)) + f.name[n:]
}

// convertGoError maps positions from //line directives back into structured
// Gofa diagnostics. Errors without a mapped .gofa position are left intact.

// usesQualifier reports whether generated Go text references alias as a
// package selector. Types recorded on intermediate expressions must not pull
// in unused imports.
func usesQualifier(source, alias string) bool {
	if !strings.Contains(source, alias) {
		return false
	}
	var sc goscanner.Scanner
	file := token.NewFileSet().AddFile("", 1, len(source))
	sc.Init(file, []byte(source), nil, 0)
	lastIdent := ""
	for {
		_, tok, lit := sc.Scan()
		if tok == token.EOF {
			return false
		}
		if tok == token.PERIOD && lastIdent == alias {
			return true
		}
		if tok == token.IDENT {
			lastIdent = lit
		} else {
			lastIdent = ""
		}
	}
}

// generatedImportError maps "imported and not used" from the generated header
// back to the original Gofa import position instead of a bare main.go line.
func generatedImportError(err error, sites map[int]scanner.Position) error {
	var pos token.Position
	var msg string
	var te types.Error
	var tep *types.Error
	switch {
	case errors.As(err, &te) && te.Fset != nil:
		pos, msg = te.Fset.Position(te.Pos), te.Msg
	case errors.As(err, &tep) && tep != nil && tep.Fset != nil:
		pos, msg = tep.Fset.Position(tep.Pos), tep.Msg
	default:
		return nil
	}
	if !strings.HasSuffix(msg, "imported and not used") {
		return nil
	}
	if site, ok := sites[pos.Line]; ok {
		return newDiagnostic(site, msg)
	}
	return nil
}

// mappedSource keeps the //line directives used while checking the generated
// Go so runtime stack traces and go/parser errors point at Gofa sources. The
// directives are written at column 1 and must not be reformatted (gofmt
// indents comments inside function bodies, which disables the directive).
// Relative user paths are made absolute so a built binary can be run from any
// directory; embedded standard library paths remain virtual.
func mappedSource(raw string) []byte {
	raw = strings.TrimSuffix(raw, "\n")
	lines := strings.Split(raw, "\n")
	for i, line := range lines {
		if !strings.HasPrefix(line, "//line ") {
			continue
		}
		rest := strings.TrimPrefix(line, "//line ")
		last := strings.LastIndexByte(rest, ':')
		if last <= 0 {
			continue
		}
		prev := strings.LastIndexByte(rest[:last], ':')
		if prev <= 0 {
			continue
		}
		name := rest[:prev]
		if name != "" && !filepath.IsAbs(name) && !strings.HasPrefix(filepath.ToSlash(name), "std/") {
			if abs, err := filepath.Abs(name); err == nil {
				name = abs
			}
		}
		lines[i] = "//line " + name + rest[prev:]
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func convertGoError(err error) error {
	var pos token.Position
	var msg string
	var list goscanner.ErrorList
	switch {
	case errors.As(err, &list) && len(list) > 0:
		pos, msg = list[0].Pos, list[0].Msg
	default:
		var se *goscanner.Error
		if errors.As(err, &se) && se != nil {
			pos, msg = se.Pos, se.Msg
			break
		}
		var te types.Error
		if errors.As(err, &te) && te.Fset != nil {
			pos, msg = te.Fset.Position(te.Pos), te.Msg
			break
		}
		var tep *types.Error
		if errors.As(err, &tep) && tep != nil && tep.Fset != nil {
			pos, msg = tep.Fset.Position(tep.Pos), tep.Msg
			break
		}
		return err
	}
	if !strings.HasSuffix(pos.Filename, ".gofa") {
		return err
	}
	return newDiagnostic(scanner.Position{Filename: pos.Filename, Offset: pos.Offset, Line: pos.Line, Column: pos.Column}, msg)
}

func Compile(file string, r io.Reader) (out []byte, err error) {
	defer recoverDiagnostic(&err)
	if strings.ContainsAny(file, "\r\n") {
		return nil, fmt.Errorf("invalid source filename")
	}
	prog, err := parse(file, r)
	if err != nil {
		return nil, err
	}
	if !strings.HasSuffix(file, "_test.gofa") {
		for _, f := range prog.funcs {
			if f.test != "" {
				return nil, fmt.Errorf("%s: tests belong in _test.gofa files", file)
			}
		}
	}
	if prog.name == "" {
		prog.name = "main"
	}
	imp, err := newResolverChecked(context.Background(), filepath.Dir(file))
	if err != nil {
		return nil, err
	}
	result, err := compileUnit(file, prog, prog.name, imp)
	if err != nil {
		return nil, err
	}
	return result.source, nil
}
func compileUnit(file string, prog program, pathName string, imp *resolver) (*compiledPackage, error) {
	return compileUnitProbe(file, prog, pathName, imp, nil, compileOptions{})
}

type compileOptions struct {
	depsKey, cacheDir  string
	checkOnly, overlay bool
}

func compileUnitProbe(file string, prog program, pathName string, imp *resolver, probe *probeState, opts compileOptions) (result *compiledPackage, err error) {
	defer recoverDiagnostic(&err)
	c := &compiler{
		local: map[string]bool{}, methodImports: map[string]bool{}, foreign: map[string]types.Type{}, aliases: map[string]string{},
		packages:     make(map[string]*types.Package),
		generated:    make(map[string]string),
		active:       make(map[string]bool),
		imports:      make(map[string]string),
		imp:          imp,
		resolver:     imp,
		probe:        probe,
		pathName:     pathName,
		localPkg:     types.NewPackage(pathName, prog.name),
		localOrigins: map[string]*types.Named{},
		localTypes:   map[string]types.Type{},
		localErrors:  map[string]error{},
	}
	if imp.editor {
		c.typedSpans = make(map[string][]typedSpan)
	}
	for i, f := range prog.funcs {
		if f.test != "" {
			f.name = fmt.Sprintf("__gofaTest%d", i)
		}
	}
	syms, err := collectSymbols(prog)
	if err != nil {
		return nil, err
	}
	c.syms = syms
	c.importSites = map[string]scanner.Position{}
	if err := imp.prepare(prog.imports); err != nil {
		msg := err.Error()
		for _, code := range diagnosticCodes {
			msg = strings.TrimPrefix(msg, code+": ")
		}
		pos := scanner.Position{}
		for _, spec := range prog.imports {
			if !spec.local && !spec.stdlib && spec.pathPos.IsValid() {
				pos = spec.pathPos
				break
			}
		}
		return nil, &Diagnostic{Pos: pos, Code: CodeImportUnresolved, Message: msg, cause: err}
	}
	var importBlock strings.Builder
	generatedImports := map[int]scanner.Position{}
	nextLine := 2 // header comment + package clause
	addImport := func(line string, site scanner.Position) {
		importBlock.WriteString(line)
		nextLine++
		if site.IsValid() {
			generatedImports[nextLine] = site
		}
	}
	type pendingImport struct {
		alias   string
		exports *compiledPackage
		site    scanner.Position
	}
	var pending []pendingImport
	blank := map[string]bool{}
	for _, spec := range prog.imports {
		quoted := spec.path
		path, err := strconv.Unquote(quoted)
		if err != nil {
			return nil, err
		}
		var stdLib *compiledPackage
		if spec.stdlib {
			r, ok := c.imp.(*resolver)
			if !ok {
				return nil, fmt.Errorf("standard library import requires compiler resolver")
			}
			stdName := path
			stdLib, err = compileStdlibSpec(r, &spec)
			if err != nil {
				return nil, &Diagnostic{Pos: spec.pathPos, Code: "gofa.unknown-name", Message: fmt.Sprintf("%s", err)}
			}
			path = r.stdlibImportPath(stdName)
			quoted = strconv.Quote(path)
		}
		if spec.alias == "_" {
			if !blank[path] {
				addImport("import _ "+quoted+"\n", spec.pathPos)
				blank[path] = true
			}
			continue
		}
		pkg, err := c.imp.Import(path)
		if err != nil {
			return nil, fmt.Errorf("%s: import %s: %w", file, path, err)
		}
		alias := spec.alias
		if alias == "" {
			alias = pkg.Name()
		}
		if spec.aliasPos.Line != 0 {
			c.importSites[alias] = spec.aliasPos
			c.use(alias, ImportSymbol, spec.aliasPos, spec.aliasPos, false, false)
		}
		if existing := c.packages[alias]; existing != nil {
			if existing != pkg {
				return nil, fmt.Errorf("conflicting imports for %s", alias)
			}
			continue
		}
		c.packages[alias] = pkg
		c.aliases[pkg.Path()] = alias
		c.local[alias] = spec.local || stdLib != nil
		if exports := imp.exported(path); exports != nil {
			pending = append(pending, pendingImport{alias, exports, spec.pathPos})
			continue
		} else if spec.local || stdLib != nil {
			return nil, fmt.Errorf("%s: import %s: local package was not compiled", file, path)
		}
		if spec.alias == "" {
			addImport("import "+quoted+"\n", spec.pathPos)
		} else {
			addImport("import "+alias+" "+quoted+"\n", spec.pathPos)
		}
	}
	// Requalify exported signatures after every explicit import alias is known.
	// Exported signatures may reference a third package. Bind its public
	// declarations under an internal alias without introducing a source import.
	explicit := len(pending)
	for i := 0; i < len(pending); i++ {
		item := pending[i]
		alias, exports := item.alias, item.exports
		aliasFor := func(target string) string {
			if a := c.aliases[target]; a != "" {
				return a
			}
			if cp := imp.exported(target); cp != nil {
				a := fmt.Sprintf("__gofaPkg%x", target)
				c.aliases[target] = a
				c.local[a] = true
				c.packages[a] = cp.typesPkg
				pending = append(pending, pendingImport{alias: a, exports: cp})
				return a
			}
			if exports.typesPkg != nil {
				for _, pkg := range exports.typesPkg.Imports() {
					if pkg.Path() == target {
						return c.qualifier(pkg)
					}
				}
			}
			return ""
		}
		c.syms.bindLocalImport(alias, exports, aliasFor)
	}
	c.helpers = map[string]bool{}
	for _, f := range prog.funcs {
		for j, p := range f.params {
			if name, args, ok := p.typ.Instance(); ok && len(args) == 0 && strings.HasSuffix(name, ".Request") {
				alias := strings.TrimSuffix(name, ".Request")
				if c.isHTTP(alias) {
					f.params[j].typ = typePointer(p.typ)
				}
			}
		}
	}
	if err := validateProgram(prog, c); err != nil && probe == nil {
		return nil, err
	}
	if err := checkTypes(prog, c); err != nil && probe == nil {
		return nil, err
	}
	if opts.cacheDir != "" && !snapshotEnabled(len(prog.funcs)) {
		opts.cacheDir = ""
	}
	if probe == nil && (imp.editor || opts.cacheDir != "") {
		c.funcContext = functionContextDigest(prog, c, pathName, opts.depsKey)
		c.openFunctionDisk(file, pathName, prog, opts)
	}
	if probe != nil {
		if probe.found {
			probe.members = c.membersOf(probe.receiver)
		}
		return &compiledPackage{path: pathName, name: prog.name}, nil
	}
	var declarations strings.Builder
	c.declareConstants(&declarations, prog)
	c.declareEnums(&declarations, prog)
	c.declareInterfaces(&declarations, prog)
	c.packageHelpers, c.packageWrap = c.helpers, c.wrap
	for _, f := range prog.funcs {
		c.generate(f)
	}
	c.helpers, c.wrap = c.packageHelpers, c.packageWrap
	var body strings.Builder
	size := declarations.Len()
	for _, code := range c.generated {
		size += len(code)
	}
	body.Grow(size)
	body.WriteString(declarations.String())
	c.emitData(&body, prog)
	c.emitAdapters(&body)
	if c.helpers["jsonOption"] {
		c.imports["encoding/json"] = "__gofaJSON"
	}
	// Embedded Go helpers must not depend on transitive exports, which
	// vary between Go toolchains.
	switch prog.embeddedStdlib {
	case "sql":
		c.imports["strings"], c.imports["fmt"] = "strings", "__gofaFmt"
	case "json":
		c.imports["reflect"], c.imports["fmt"] = "reflect", "__gofaFmt"
	case "decimal":
		c.imports["math/big"], c.imports["strings"], c.imports["fmt"], c.imports["strconv"] = "__gofaBig", "__gofaStrings", "__gofaFmt", "__gofaStrconv"
	}
	var missing []string
	for name := range c.imports {
		if imp.exports[name] == "" {
			missing = append(missing, name)
		}
	}
	// Without source imports only compiler-provided standard packages are
	// referenced. Avoid the module dependency walk in this common case.
	if len(prog.imports) == 0 {
		c.imp = importer.Default()
	} else if err := imp.loadExports(missing); err != nil {
		return nil, err
	}
	for _, name := range []string{"fmt", "os", "errors", "sort", "cmp", "maps", "slices", "strconv", "encoding/json", "strings", "reflect", "math/big"} {
		if alias := c.imports[name]; alias != "" {
			addImport(fmt.Sprintf("import %s %q\n", alias, name), scanner.Position{})
		}
	}
	if c.helpers["jsonOption"] {
		body.WriteString(`
func (v *GofaOption[T]) GofaOptionalTarget() any {v.ok=true;return &v.item}
func (v GofaOption[T]) MarshalJSON() ([]byte,error){
    if !v.ok{return []byte("null"),nil}
    return __gofaJSON.Marshal(v.item)
}
func (v *GofaOption[T]) UnmarshalJSON(data []byte) error {
    var next GofaOption[T]
    if string(data)!="null" {
        if err:=__gofaJSON.Unmarshal(data,&next.item);err!=nil{return err}
        next.ok=true
    }
    *v=next
    return nil
}
`)
	}
	if c.helpers["option"] || strings.Contains(body.String(), "GofaOption[") || programExposesOptional(prog) {
		body.WriteString(`func (v GofaOption[T]) GofaUnwrap() (T,bool){return v.item,v.ok}
func (v GofaOption[T]) IsSome() bool {return v.ok}
func (v GofaOption[T]) IsNone() bool {return !v.ok}
func (v GofaOption[T]) OrZero() T {var zero T; if v.ok {return v.item}; return zero}
func GofaSome[T any](item T) GofaOption[T] {return GofaOption[T]{item:item,ok:true}}
func GofaNone[T any]() GofaOption[T] {return GofaOption[T]{}}
func GofaMakeOption[T any](item T, ok bool) GofaOption[T] {return GofaOption[T]{item:item,ok:ok}}
`)
	}
	if c.wrap {
		body.WriteString(`func __gofaWrap(err error, message string) error {
 return __gofaFmt.Errorf("%s: %w", message, err)
}
`)
	}
	if prog.hasMain() && c.syms.lookupFunction("main").throws {
		fmt.Fprintln(&body, `func main(){
 if err:=__gofaMain();err!=nil{
 __gofaFmt.Fprintln(__gofaOS.Stderr,err)
 __gofaOS.Exit(1)
 }
}`)
	}
	for _, f := range prog.funcs {
		if prog.embeddedStdlib == "sql" && f.key() == "scanInto" {
			body.WriteString(scanSQLSource)
			continue
		}
		if prog.embeddedStdlib == "json" && f.key() == "unmarshalStrict" {
			body.WriteString(strictJSONSource)
			continue
		}
		if prog.embeddedStdlib == "decimal" && strings.HasPrefix(f.name, "native") {
			if f.name == "nativeParse" {
				body.WriteString(decimalSource)
			}
			continue
		}
		body.WriteString(c.generated[f.key()])
	}
	// Signature traversal visits maps. Keep implicit import order reproducible.
	slices.SortFunc(pending[explicit:], func(a, b pendingImport) int { return strings.Compare(a.alias, b.alias) })
	// Method selectors need no Go import unless emitted code names the package.
	for i, item := range pending {
		alias := item.alias
		if (i >= explicit || c.methodImports[alias]) && !usesQualifier(body.String(), alias) {
			continue
		}
		addImport(fmt.Sprintf("import %s %q\n", alias, item.exports.path), item.site)
	}
	// Import every Go package whose types appear in inferred signatures.
	// Qualifiers are recorded during conversion, including packages the user
	// never imported explicitly (for example context.Context from r.Context()).
	if len(c.autoImports) > 0 {
		bodyText := body.String()
		paths := slices.Sorted(maps.Keys(c.autoImports))
		for _, path := range paths {
			alias := c.autoImports[path]
			if !usesQualifier(bodyText, alias) {
				continue
			}
			addImport(fmt.Sprintf("import %s %q\n", alias, path), scanner.Position{})
		}
	}
	var src strings.Builder
	src.Grow(64 + len(prog.name) + importBlock.Len() + body.Len())
	src.WriteString("// Code generated by gofa. DO NOT EDIT.\npackage " + prog.name + "\n")
	src.WriteString(importBlock.String())
	src.WriteString(body.String())
	// Check generated statements before formatting. Position directives are only
	// needed during checking, so emit stays portable and free of local paths.
	fs := token.NewFileSet()
	tree, err := goparser.ParseFile(fs, "main.go", src.String(), goparser.SkipObjectResolution)
	if err != nil {
		return nil, convertGoError(err)
	}
	cfg := types.Config{Importer: c.imp}
	checked, err := cfg.Check(pathName, fs, []*ast.File{tree}, nil)
	if err != nil {
		if d := generatedImportError(err, generatedImports); d != nil {
			return nil, d
		}
		return nil, convertGoError(err)
	}
	var formatted, mapped []byte
	if !opts.checkOnly {
		var clean strings.Builder
		clean.Grow(src.Len())
		for _, line := range strings.Split(src.String(), "\n") {
			if !strings.HasPrefix(line, "//line ") {
				clean.WriteString(line)
				clean.WriteByte('\n')
			}
		}
		formatted, err = format.Source([]byte(clean.String()))
		if err != nil {
			return nil, err
		}
		mapped = mappedSource(src.String())
	}
	c.disk.save()
	publicFuncs := map[string]*function{}
	for _, f := range prog.funcs {
		if f.public {
			publicFuncs[f.key()] = f
		}
	}
	publicRecords := map[string]*record{}
	for _, rec := range prog.records {
		if rec.public {
			publicRecords[rec.name] = rec
		}
	}
	publicConsts := map[string]*constant{}
	for _, d := range prog.consts {
		if d.public {
			publicConsts[d.name] = d
		}
	}
	publicEnums := map[string]*enumeration{}
	for _, d := range prog.enums {
		if d.public {
			publicEnums[d.name] = d
		}
	}
	var interfaces []string
	interfaceMethods := map[string][]*function{}
	interfacePos := map[string]scanner.Position{}
	for name, public := range prog.publicInterfaces {
		if public {
			interfaces = append(interfaces, name)
			interfaceMethods[name] = prog.interfaces[name]
			interfacePos[name] = prog.interfacePos[name]
		}
	}
	slices.Sort(interfaces)
	qualifiers := map[string]string{}
	for _, pkg := range c.packages {
		if q := c.qualifier(pkg); q != "" {
			qualifiers[q] = pkg.Path()
		}
	}
	return &compiledPackage{
		lints:            c.findings(prog),
		path:             pathName,
		name:             prog.name,
		source:           formatted,
		mapped:           mapped,
		qualifiers:       qualifiers,
		typesPkg:         checked,
		funcs:            publicFuncs,
		consts:           publicConsts,
		records:          publicRecords,
		enums:            publicEnums,
		interfaces:       interfaces,
		interfaceMethods: interfaceMethods,
		interfacePos:     interfacePos,
		typeInfo:         c.typedSpans,
		uses:             c.uses,
	}, nil
}

func (c *compiler) declareConstants(src *strings.Builder, p program) {
	for _, d := range p.consts {
		var body []irStmt
		g := &lowerer{compiler: c, f: &function{name: d.name}, body: &body, vars: map[string]Type{}, mutable: map[string]bool{}, ref: map[string]bool{}, iterating: map[string]bool{}}
		v := g.eval(d.value)
		if len(body) != 0 {
			fail(d.value.pos, "constant %s requires a constant expression", d.name)
		}
		fmt.Fprintf(src, "const %s %s = %s\n", d.goName(), d.typ.String(), renderIRExpr(v.code))
	}
}

func (c *compiler) resolve(e *expr) signature {
	name := e.atom
	if f := e.target; f != nil {
		if pkg, _, ok := strings.Cut(name, "."); ok && c.local[pkg] {
			callName := pkg + "." + f.goName()
			return signature{callee: qualifiedIRName(callName), name: callName, result: f.result, throws: f.throws}
		}
		if !f.explicit {
			c.generate(f)
		}
		callName := f.goName()
		return signature{callee: irName{callName}, name: callName, result: f.result, throws: f.throws}
	}
	switch name {
	case "typeAs":
		c.helpers["option"] = true
		c.helpers["typeAs"] = true
		callee := "__gofaTypeAs[" + e.types[0].String() + "]"
		return signature{callee: irName{callee}, name: callee, result: typeOptional(e.types[0])}
	case "close":
		return signature{callee: irName{name}, name: name}
	case "println":
		c.imports["fmt"] = "__gofaFmt"
		return signature{callee: qualifiedIRName("__gofaFmt.Println"), name: "__gofaFmt.Println"}
	case "error":
		c.imports["errors"] = "__gofaErrors"
		return signature{callee: qualifiedIRName("__gofaErrors.New"), name: "__gofaErrors.New", result: typeBasic("error")}
	case "wrap":
		c.wrap = true
		c.imports["fmt"] = "__gofaFmt"
		return signature{callee: irName{"__gofaWrap"}, name: "__gofaWrap", result: typeBasic("error")}
	case "bytes":
		return signature{callee: irName{"[]byte"}, name: "[]byte", result: typeList(typeBasic("byte"))}
	case "string", "int", "bool":
		return signature{callee: irName{name}, name: name, result: typeBasic(name)}
	case "len":
		return signature{callee: irName{name}, name: name, result: typeBasic("int")}
	}
	if target, ok := numericConversionName(name); ok {
		return signature{callee: irName{target}, name: target, result: typeBasic(target)}
	}
	fail(e.pos, "missing call resolution for %s", name)
	return signature{}
}

type lowerer struct {
	*compiler
	f                       *function
	body                    *[]irStmt
	vars                    map[string]Type
	mutable, ref, iterating map[string]bool
	cleanup                 bool
	loops                   int
	seq                     int
	inferred                bool
}

func qualifiedIRName(name string) irExpr {
	if pkg, member, ok := strings.Cut(name, "."); ok {
		return irSelector{x: irName{pkg}, name: member}
	}
	return irName{name}
}

func (g *lowerer) emit(s irStmt) { *g.body = append(*g.body, s) }
func (g *lowerer) mark(p scanner.Position) {
	g.emit(irMark{pos: p})
}
func (g *lowerer) temp() string { g.seq++; return fmt.Sprintf("__gofa%d", g.seq) }

// collect lowers a nested block into a fresh statement list while sharing the
// lowerer's scopes and temporary counter.
func (g *lowerer) collect(fn func()) []irStmt {
	outer := g.body
	var inner []irStmt
	g.body = &inner
	fn()
	g.body = outer
	return inner
}

// Infer callees on demand. An explicit result breaks recursive dependencies.
func (c *compiler) generate(f *function) {
	if c.generated[f.key()] != "" {
		return
	}
	if c.active[f.key()] {
		fail(f.pos, "recursive inference requires an explicit return type for %s", f.name)
	}
	// A snapshot owns only this function's requirements. Inferred callees
	// may generate recursively and must contribute directly to the package.
	if c.packageHelpers != nil {
		outer, wrap := c.helpers, c.wrap
		c.helpers, c.wrap = map[string]bool{}, false
		defer func() {
			for name, active := range c.helpers {
				if active {
					c.packageHelpers[name] = true
				}
			}
			c.packageWrap = c.packageWrap || c.wrap
			c.helpers, c.wrap = outer, wrap
		}()
	}
	cacheKey := c.functionCacheKey(f)
	if len(c.autoImports) > 0 {
		// Cached snippets embed package aliases. Keep auto-import alias
		// allocation global and deterministic by skipping this conservative case.
		cacheKey = ""
	}
	if cacheKey != "" {
		if entry := c.lookupSnapshot(cacheKey, f); entry != nil {
			c.replayFunction(f, entry)
			return
		}
		c.resolver.functionCacheMisses++
	}
	c.active[f.key()] = true
	beforeAdapters := len(c.adapters)
	var body []irStmt
	g := &lowerer{compiler: c, f: f, body: &body, vars: map[string]Type{}, mutable: map[string]bool{}, ref: map[string]bool{}, iterating: map[string]bool{}}
	receiver := ""
	var params []string
	generics := f.generic
	if f.owner != "" {
		owner := f.owner
		selfType := typeNamed(owner, nil)
		if rec := c.syms.lookupRecord(owner); rec != nil {
			owner = rec.receiver()
			var args []Type
			for _, t := range rec.generic {
				args = append(args, typeNamed(t.name, nil))
			}
			selfType = typeNamed(rec.name, args)
			if f.genericMethod() {
				generics = slices.Concat(rec.generic, f.generic)
			}
		}
		g.vars["self"] = selfType
		g.mutable["self"] = f.mutable
		g.ref["self"] = f.mutable
		self := "self " + pointer(f.mutable) + owner
		if f.genericMethod() {
			params = append(params, self)
		} else {
			receiver = "(" + self + ") "
		}
	}
	for _, p := range f.params {
		params = append(params, p.name+" "+pointer(p.mutable)+p.typ.String())
		g.vars[p.name] = p.typ
		g.mutable[p.name] = p.mutable
		g.ref[p.name] = p.mutable
	}
	if f.key() == "main" && f.throws {
		c.imports["fmt"] = "__gofaFmt"
		c.imports["os"] = "__gofaOS"
	}
	ends := g.block(f.body, nil)
	if f.key() == "main" && !f.result.IsZero() {
		fail(f.pos, "main cannot return a value")
	}
	// Missing-return analysis belongs to the semantic pass. Keeping the
	// lowering pass free of it lets terminating loops participate in that
	// analysis while generated Go still gets the toolchain's final validation.
	result := f.result.String()
	if f.throws {
		if result == "" {
			result = "error"
			if !ends {
				g.emit(irReturn{values: []irExpr{irLit{"nil"}}})
			}
		} else if f.result.kind == kindTuple {
			parts := make([]string, 0, len(f.result.args)+1)
			for _, arg := range f.result.args {
				parts = append(parts, arg.String())
			}
			parts = append(parts, "error")
			result = "(" + strings.Join(parts, ",") + ")"
		} else {
			result = "(" + result + ",error)"
		}
	}
	body = optimizeIR(body, c.imports)
	var rendered strings.Builder
	renderIRBody(&rendered, body, "", f)
	generated := fmt.Sprintf("//line %s:%d:%d\nfunc %s(%s) %s {\n%s}\n", f.pos.Filename, f.pos.Line, f.pos.Column, receiver+f.goName()+typeDeclaration(generics), strings.Join(params, ","), result, rendered.String())
	for i := range f.params {
		if f.params[i].defaultExpr != nil {
			generated += c.defaultHelperSource(f, i)
		}
	}
	c.generated[f.key()] = generated
	if cacheKey != "" && len(c.adapters) == beforeAdapters && len(c.autoImports) == 0 {
		entry := c.snapshotFunction(f, generated)
		c.resolver.rememberFunction(cacheKey, entry)
		if c.disk != nil && c.disk.current != nil {
			c.disk.current[cacheKey] = entry
			c.disk.dirty = true
		}
	}
	delete(c.active, f.key())
}

func (c *compiler) defaultHelperSource(f *function, index int) string {
	p := f.params[index]
	var body []irStmt
	g := &lowerer{
		compiler: c, f: &function{name: "default", generic: f.generic}, body: &body,
		vars: map[string]Type{}, mutable: map[string]bool{}, ref: map[string]bool{}, iterating: map[string]bool{},
	}
	var params []string
	if f.owner != "" {
		owner := f.owner
		selfType := typeNamed(owner, nil)
		if rec := c.syms.lookupRecord(owner); rec != nil {
			owner = rec.receiver()
			var args []Type
			for _, t := range rec.generic {
				args = append(args, typeNamed(t.name, nil))
			}
			selfType = typeNamed(rec.name, args)
		}
		g.vars["self"] = selfType
		g.mutable["self"] = f.mutable
		g.ref["self"] = f.mutable
		params = append(params, "self "+pointer(f.mutable)+owner)
	}
	for j := 0; j < index; j++ {
		prev := f.params[j]
		params = append(params, prev.name+" "+pointer(prev.mutable)+prev.typ.String())
		g.vars[prev.name] = prev.typ
		g.mutable[prev.name] = prev.mutable
		g.ref[prev.name] = prev.mutable
	}
	v := g.expected(p.defaultExpr, p.typ)
	body = append(body, irReturn{values: []irExpr{v.code}})
	body = optimizeIR(body, c.imports)
	var rendered strings.Builder
	renderIRBody(&rendered, body, "", g.f)
	return fmt.Sprintf("//line %s:%d:%d\nfunc %s(%s) %s {\n%s}\n", p.defaultExpr.pos.Filename, p.defaultExpr.pos.Line, p.defaultExpr.pos.Column, p.defaultRef, strings.Join(params, ","), p.typ.String(), rendered.String())
}

// programExposesOptional reports whether any public declaration mentions an
// optional value (including nested positions). Such packages provide the
// cross-package conversion helpers used by other Gofa packages.
func programExposesOptional(prog program) bool {
	typeHas := func(t Type) bool { return t.HasOptional() }
	for _, f := range prog.funcs {
		if !f.public {
			continue
		}
		for _, p := range f.params {
			if typeHas(p.typ) {
				return true
			}
		}
		if typeHas(f.result) {
			return true
		}
	}
	for _, r := range prog.records {
		if !r.public {
			continue
		}
		for _, f := range r.fields {
			if typeHas(f.typ) {
				return true
			}
		}
	}
	for _, d := range prog.enums {
		if !d.public {
			continue
		}
		for _, v := range d.variants {
			for _, f := range v.fields {
				if typeHas(f.typ) {
					return true
				}
			}
		}
	}
	for name, methods := range prog.interfaces {
		if !prog.publicInterfaces[name] {
			continue
		}
		for _, m := range methods {
			for _, p := range m.params {
				if typeHas(p.typ) {
					return true
				}
			}
			if typeHas(m.result) {
				return true
			}
		}
	}
	return false
}
