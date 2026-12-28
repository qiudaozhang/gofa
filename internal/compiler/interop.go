package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"maps"
	"slices"
	"strings"
)

type goInstance struct {
	typeArgs []types.Type
	sig      *types.Signature
}

func exported(name string) string { return (field{name: name, public: true}).goName() }
func (c *compiler) isHTTP(alias string) bool {
	p := c.packages[alias]
	return p != nil && p.Path() == "net/http"
}
func (c *compiler) declareInterfaces(b *strings.Builder, p program) {
	for _, name := range slices.Sorted(maps.Keys(p.interfaces)) {
		fmt.Fprintf(b, "type %s interface {\n", name)
		for _, m := range p.interfaces[name] {
			var params []string
			for _, v := range m.params {
				params = append(params, pointer(v.mutable)+v.typ.String())
			}
			result := m.result.String()
			if m.throws {
				if result == "" {
					result = "error"
				} else {
					result = "(" + result + ",error)"
				}
			}
			fmt.Fprintf(b, "%s(%s) %s\n", m.goName(), strings.Join(params, ","), result)
		}
		fmt.Fprintln(b, "}")
	}
}
func (c *compiler) qualifier(p *types.Package) string {
	if p == c.localPkg || (c.pathName != "" && p.Path() == c.pathName) {
		return ""
	}
	if alias := c.aliases[p.Path()]; alias != "" {
		return alias
	}
	return p.Name()
}
func (c *compiler) goTypeList(list *types.TypeList) []Type {
	if list == nil {
		return nil
	}
	out := make([]Type, list.Len())
	for i := range list.Len() {
		out[i] = c.convertGoType(list.At(i))
	}
	return out
}
func (c *compiler) goType(t types.Type) Type {
	typ := c.convertGoType(t)
	c.foreign[typ.String()] = t
	return typ
}
func (c *compiler) convertGoType(t types.Type) Type {
	switch u := t.(type) {
	case *types.Basic:
		return typeBasic(u.Name())
	case *types.Alias:
		obj := u.Obj()
		name := qualifyTypeName(c, obj)
		return typeNamed(name, c.goTypeList(u.TypeArgs()))
	case *types.Named:
		if c.isLocalOptionNamed(u) && u.TypeArgs() != nil && u.TypeArgs().Len() == 1 {
			return typeOptional(c.convertGoType(u.TypeArgs().At(0)))
		}
		obj := u.Obj()
		name := qualifyTypeName(c, obj)
		return typeNamed(name, c.goTypeList(u.TypeArgs()))
	case *types.Pointer:
		return typePointer(c.convertGoType(u.Elem()))
	case *types.Slice:
		return typeList(c.convertGoType(u.Elem()))
	case *types.Map:
		return typeMap(c.convertGoType(u.Key()), c.convertGoType(u.Elem()))
	case *types.Chan:
		dir := chanBoth
		switch u.Dir() {
		case types.SendOnly:
			dir = chanSend
		case types.RecvOnly:
			dir = chanRecv
		}
		return typeChan(dir, c.convertGoType(u.Elem()))
	case *types.Signature:
		var params []Type
		for i := range u.Params().Len() {
			params = append(params, c.convertGoType(u.Params().At(i).Type()))
		}
		result := Type{}
		if n := u.Results().Len(); n == 1 {
			result = c.convertGoType(u.Results().At(0).Type())
		} else if n > 1 {
			elems := make([]Type, n)
			for i := range n {
				elems[i] = c.convertGoType(u.Results().At(i).Type())
			}
			result = typeTuple(elems)
		}
		return typeFunc(params, result)
	case *types.Tuple:
		elems := make([]Type, u.Len())
		for i := range u.Len() {
			elems[i] = c.convertGoType(u.At(i).Type())
		}
		return typeTuple(elems)
	default:
		return typeNamed(types.TypeString(t, c.qualifier), nil)
	}
}
func qualifyTypeName(c *compiler, obj *types.TypeName) string {
	if obj.Pkg() == nil {
		return obj.Name()
	}
	q := c.qualifier(obj.Pkg())
	if q == "" {
		return obj.Name()
	}
	return q + "." + obj.Name()
}

func (c *compiler) lookupType(typ Type) types.Type {
	key := typ.String()
	if key == "" {
		return nil
	}
	if t := c.foreign[key]; t != nil {
		return t
	}
	if typ.kind == kindPointer && typ.elem != nil {
		inner := c.lookupType(*typ.elem)
		if inner == nil {
			return nil
		}
		t := types.NewPointer(inner)
		c.foreign[key] = t
		return t
	}
	name, args, ok := typ.Instance()
	if !ok {
		return nil
	}
	if !strings.Contains(name, ".") {
		if t := c.localGoTypeByType(typ); t != nil {
			c.foreign[key] = t
			return t
		}
	}
	obj, ok := c.importedType(name)
	if !ok {
		return nil
	}
	base := obj.Type()
	if len(args) == 0 {
		c.foreign[key] = base
		return base
	}
	if goTypeParamCount(base) != len(args) {
		return nil
	}
	targs := make([]types.Type, len(args))
	for i, arg := range args {
		gt, err := c.goTypeFromGofa(arg)
		if err != nil {
			return nil
		}
		targs[i] = gt
	}
	inst, err := types.Instantiate(nil, base, targs, true)
	if err != nil {
		return nil
	}
	c.foreign[key] = inst
	return inst
}

func (c *compiler) importedType(name string) (*types.TypeName, bool) {
	pkg, symbol, ok := strings.Cut(name, ".")
	if !ok || c.packages[pkg] == nil {
		return nil, false
	}
	obj, ok := c.packages[pkg].Scope().Lookup(symbol).(*types.TypeName)
	return obj, ok
}

// goTypeFromGofa converts a Gofa type expression into its Go type. It is
// used when instantiating Go generic functions and imported generic types.
func (c *compiler) goTypeFromGofa(t Type) (types.Type, error) {
	return c.goTypeSubst(t, nil)
}

func (c *compiler) goTypeSubst(t Type, subst map[string]types.Type) (types.Type, error) {
	switch t.kind {
	case kindNamed:
		if len(t.args) == 0 {
			if gt, ok := subst[t.name]; ok && gt != nil {
				return gt, nil
			}
		}
		if t.name == "error" {
			return types.Universe.Lookup("error").Type(), nil
		}
		if t.name == "any" {
			return types.Universe.Lookup("any").Type(), nil
		}
		if kind, ok := goBasicKinds[t.name]; ok {
			if len(t.args) > 0 {
				return nil, fmt.Errorf("%s is not a generic type", t.name)
			}
			return types.Typ[kind], nil
		}
		if !strings.Contains(t.name, ".") && c.localTypeDecl(t.name) {
			return c.localInstantiate(t, subst)
		}
		if gt := c.lookupType(t); gt != nil {
			return gt, nil
		}
		return nil, fmt.Errorf("type %s is not a Go type", t)
	case kindList:
		if t.elem == nil {
			return nil, fmt.Errorf("invalid list type")
		}
		elem, err := c.goTypeSubst(*t.elem, subst)
		if err != nil {
			return nil, err
		}
		return types.NewSlice(elem), nil
	case kindMap:
		if t.key == nil || t.val == nil {
			return nil, fmt.Errorf("invalid map type")
		}
		key, err := c.goTypeSubst(*t.key, subst)
		if err != nil {
			return nil, err
		}
		val, err := c.goTypeSubst(*t.val, subst)
		if err != nil {
			return nil, err
		}
		return types.NewMap(key, val), nil
	case kindChan:
		if t.elem == nil {
			return nil, fmt.Errorf("invalid channel type")
		}
		elem, err := c.goTypeSubst(*t.elem, subst)
		if err != nil {
			return nil, err
		}
		dir := types.SendRecv
		switch t.dir {
		case chanSend:
			dir = types.SendOnly
		case chanRecv:
			dir = types.RecvOnly
		}
		return types.NewChan(dir, elem), nil
	case kindPointer:
		if t.elem == nil {
			return nil, fmt.Errorf("invalid pointer type")
		}
		elem, err := c.goTypeSubst(*t.elem, subst)
		if err != nil {
			return nil, err
		}
		return types.NewPointer(elem), nil
	case kindFunc:
		vars := make([]*types.Var, len(t.params))
		for i, p := range t.params {
			gt, err := c.goTypeSubst(p, subst)
			if err != nil {
				return nil, err
			}
			vars[i] = types.NewParam(token.NoPos, nil, "", gt)
		}
		results := types.NewTuple()
		if t.result != nil {
			gt, err := c.goTypeSubst(*t.result, subst)
			if err != nil {
				return nil, err
			}
			results = types.NewTuple(types.NewParam(token.NoPos, nil, "", gt))
		}
		return types.NewSignatureType(nil, nil, nil, types.NewTuple(vars...), results, false), nil
	case kindOptional:
		return c.localOptionType(t, subst)
	default:
		return nil, fmt.Errorf("type %s cannot be used as a Go type argument", t)
	}
}

func (c *compiler) renderGoTypeArgs(args []types.Type) string {
	if len(args) == 0 {
		return ""
	}
	parts := make([]string, len(args))
	for i, arg := range args {
		parts[i] = types.TypeString(arg, c.qualifier)
	}
	return "[" + strings.Join(parts, ",") + "]"
}
func (c *compiler) method(typ Type, name string) *types.Signature {
	t := c.lookupType(typ)
	if t == nil {
		return nil
	}
	obj, _, _ := types.LookupFieldOrMethod(t, true, nil, name)
	if m, ok := obj.(*types.Func); ok && m.Exported() {
		return m.Type().(*types.Signature)
	}
	return nil
}
func endsInError(res *types.Tuple) bool {
	return res.Len() > 0 && types.Identical(res.At(res.Len()-1).Type(), types.Universe.Lookup("error").Type())
}
func (c *compiler) goSignature(e *expr, name string, fn *types.Signature) signature {
	res := fn.Results()
	count := res.Len()
	sig := signature{name: name, throws: endsInError(res), variadic: fn.Variadic()}
	params := fn.Params()
	if params != nil {
		for i := 0; i < params.Len(); i++ {
			t := params.At(i).Type()
			if fn.Variadic() && i == params.Len()-1 {
				if slice, ok := t.Underlying().(*types.Slice); ok {
					t = slice.Elem()
				}
			}
			sig.params = append(sig.params, c.goType(t))
		}
	}
	if sig.throws {
		count--
	}
	if count > 1 {
		fail(e.pos, "multiple value results require destructuring: %s", name)
	}
	if count == 1 {
		t := res.At(0).Type()
		sig.result = c.goType(t)
		switch t.Underlying().(type) {
		case *types.Pointer, *types.Interface, *types.Chan, *types.Signature:
			sig.result = typeOptional(sig.result)
		}
	}
	return sig
}
func (g *lowerer) foreignResult(t irExpr, typ Type) value {
	if elem, ok := typ.OptionalElem(); ok {
		// A Go generic function can return __gofaOption[T] directly; it is
		// already the runtime representation of the optional type.
		if g.isLocalOptionNamed(g.foreign[typ.String()]) {
			return value{t, typ}
		}
		if _, ok := g.foreign[elem.String()]; ok {
			dest := g.temp()
			g.emit(irOne(":=", irIdent(dest), irComposite{
				typ: typ.String(),
				fields: []irField{
					{key: "item", value: t},
					{key: "ok", value: irBinary{op: "!=", x: t, y: irLit{"nil"}}},
				},
			}))
			return value{irIdent(dest), typ}
		}
	}
	return value{t, typ}
}
func (g *lowerer) rawResults(s statement) {
	e := s.value
	if e.base == nil || e.args == nil || e.attempt {
		fail(e.pos, "raw requires a direct Go call")
	}
	var fn *types.Signature
	var callee irExpr
	name := ""
	if g.isPackage(e) {
		pkg := e.base.atom
		if g.local[pkg] {
			fail(e.pos, "raw requires a Go call")
		}
		obj, ok := g.packages[pkg].Scope().Lookup(e.atom).(*types.Func)
		if ok && obj.Exported() {
			fn = obj.Type().(*types.Signature)
		}
		name = pkg + "." + e.atom
		callee = qualifiedIRName(name)
	} else {
		v := g.eval(e.base)
		fn = g.method(v.typ, e.atom)
		callee = irSel(v.code, e.atom)
	}
	if fn == nil || !endsInError(fn.Results()) || fn.Results().Len() != len(s.names) {
		fail(e.pos, "raw requires matching Go results ending in error")
	}
	if e.goInst != nil && e.base != nil && g.isPackage(e) {
		fn = e.goInst.sig
		name += g.renderGoTypeArgs(e.goInst.typeArgs)
		callee = irName{name}
	}
	o := operands{g: g}
	o.add(callee)
	for _, a := range e.args {
		o.add(g.eval(a).code)
	}
	callee, args := o.values[0], o.values[1:]
	names := slices.Clone(s.names)
	last := len(names) - 1
	tmp := g.temp()
	names[last] = tmp
	var lhs []irExpr
	for _, n := range names {
		lhs = append(lhs, irIdent(n))
	}
	g.emit(irSimple{lhs: lhs, op: ":=", rhs: []irExpr{irCallExpr(callee, args...)}})
	g.emit(irOne(":=", irIdent(s.names[last]), irComposite{
		typ: "__gofaOption[error]",
		fields: []irField{
			{value: irIdent(tmp)},
			{value: irBinary{op: "!=", x: irIdent(tmp), y: irLit{"nil"}}},
		},
	}))
	for i, n := range s.names {
		typ := g.goType(fn.Results().At(i).Type())
		if i == last {
			typ = typeOptional(typeBasic("error"))
		}
		g.bind(n, typ, s.mutable)
	}
}

// Adapt only the documented HandlerFunc boundary, without copying Request.
func (g *lowerer) callback(f *function) string {
	if len(f.params) != 2 || f.throws || !f.result.IsZero() {
		return f.goName()
	}
	name, args, ok := f.params[0].typ.Instance()
	if !ok || len(args) != 0 {
		return f.goName()
	}
	alias, _, _ := strings.Cut(name, ".")
	if !g.isHTTP(alias) ||
		!f.params[0].typ.Equal(typeNamed(alias+".ResponseWriter", nil)) ||
		!f.params[1].typ.Equal(typePointer(typeNamed(alias+".Request", nil))) {
		return f.goName()
	}
	return fmt.Sprintf("func(w %s.ResponseWriter,r *%s.Request){if w==nil||r==nil{return};%s(w,r)}", alias, alias, f.goName())
}
func (g *lowerer) closure(e *expr, typ Type) value {
	params, result, ok := typ.Func()
	names := e.names
	if len(names) == 0 && e.atom != "" {
		names = []string{e.atom}
	}
	if !ok || len(params) != len(names) {
		fail(e.pos, "lambda requires a matching fn type")
	}
	var body []irStmt
	sub := &lowerer{
		compiler: g.compiler, f: &function{name: "lambda"}, body: &body,
		vars: maps.Clone(g.vars), mutable: maps.Clone(g.mutable), ref: maps.Clone(g.ref), iterating: maps.Clone(g.iterating), seq: g.seq,
	}
	var decl []irParam
	for i, n := range names {
		sub.bind(n, params[i], false)
		decl = append(decl, irParam{name: n, typ: params[i].String()})
	}
	if result.IsZero() {
		if e.right != nil && e.right.kind == "" && e.right.args != nil {
			sub.call(e.right, true, false)
		} else {
			v := sub.expected(e.right, result)
			if v.code != nil {
				body = append(body, irExprStmt{v.code})
			}
		}
	} else {
		v := sub.expected(e.right, result)
		body = append(body, irReturn{values: []irExpr{v.code}})
	}
	g.seq = sub.seq
	return value{irFuncLit{params: decl, result: result.String(), body: body}, typ}
}
