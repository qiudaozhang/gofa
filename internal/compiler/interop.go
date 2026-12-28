package compiler

import (
	"fmt"
	"go/types"
	"maps"
	"slices"
	"strings"
)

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
				params = append(params, pointer(v.mutable)+v.typ)
			}
			result := m.result
			if m.throws {
				if result == "" {
					result = "error"
				} else {
					result = "(" + result + ",error)"
				}
			}
			fmt.Fprintf(b, "%s(%s) %s\n", m.goName(), strings.Join(params, ","), result)
			c.funcs[m.key()] = m
		}
		fmt.Fprintln(b, "}")
	}
}
func (c *compiler) goType(t types.Type) string {
	name := types.TypeString(t, func(p *types.Package) string {
		if alias := c.aliases[p.Path()]; alias != "" {
			return alias
		}
		return p.Name()
	})
	c.foreign[name] = t
	return name
}
func (c *compiler) lookupType(name string) types.Type {
	if typ := c.foreign[name]; typ != nil {
		return typ
	}
	pkg, symbol, ok := strings.Cut(strings.TrimPrefix(name, "*"), ".")
	if !ok || c.packages[pkg] == nil {
		return nil
	}
	obj, ok := c.packages[pkg].Scope().Lookup(symbol).(*types.TypeName)
	if !ok {
		return nil
	}
	typ := obj.Type()
	if strings.HasPrefix(name, "*") {
		typ = types.NewPointer(typ)
	}
	c.foreign[name] = typ
	return typ
}
func (c *compiler) method(typ, name string) *types.Signature {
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
	sig := signature{name: name, throws: endsInError(res)}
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
			sig.result = optional(sig.result)
		}
	}
	return sig
}
func (g *generator) foreignResult(t string, typ string) value {
	if inner(typ) != "" {
		if _, ok := g.foreign[inner(typ)]; ok {
			dest := g.temp()
			g.line("%s := %s{item:%s,ok:%s!=nil}", dest, typ, t, t)
			return value{dest, typ}
		}
	}
	return value{t, typ}
}
func (g *generator) rawResults(s statement) {
	e := s.value
	if e.base == nil || e.args == nil || e.attempt {
		fail(e.pos, "raw requires a direct Go call")
	}
	var fn *types.Signature
	var name string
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
	} else {
		v := g.eval(e.base)
		fn = g.method(v.typ, e.atom)
		name = v.code + "." + e.atom
	}
	if fn == nil || !endsInError(fn.Results()) || fn.Results().Len() != len(s.names) {
		fail(e.pos, "raw requires matching Go results ending in error")
	}
	var args []string
	for _, a := range e.args {
		args = append(args, g.eval(a).code)
	}
	names := slices.Clone(s.names)
	last := len(names) - 1
	tmp := g.temp()
	names[last] = tmp
	g.line("%s := %s(%s)", strings.Join(names, ","), name, strings.Join(args, ","))
	g.line("%s := __goraOption[error]{%s,%s!=nil}", s.names[last], tmp, tmp)
	for i, n := range s.names {
		typ := g.goType(fn.Results().At(i).Type())
		if i == last {
			typ = optional("error")
		}
		g.bind(n, typ, s.mutable)
	}
}

// Adapt only the documented HandlerFunc boundary, without copying Request.
func (g *generator) callback(f *function) string {
	if len(f.params) != 2 || f.throws || f.result != "" {
		return f.goName()
	}
	alias, _, _ := strings.Cut(f.params[0].typ, ".")
	if !g.isHTTP(alias) || f.params[0].typ != alias+".ResponseWriter" || f.params[1].typ != "*"+alias+".Request" {
		return f.goName()
	}
	return fmt.Sprintf("func(w %s.ResponseWriter,r *%s.Request){if w==nil||r==nil{return};%s(w,r)}", alias, alias, f.goName())
}
func functionParts(typ string) ([]string, string, bool) {
	if !strings.HasPrefix(typ, "func(") {
		return nil, "", false
	}
	list, result, ok := strings.Cut(typ[5:], ") ")
	if list == "" {
		return nil, result, ok
	}
	return strings.Split(list, ","), result, ok
}
func (g *generator) closure(e *expr, typ string) value {
	params, result, ok := functionParts(typ)
	names := e.names
	if len(names) == 0 && e.atom != "" {
		names = []string{e.atom}
	}
	if !ok || len(params) != len(names) {
		fail(e.pos, "lambda requires a matching fn type")
	}
	sub := &generator{compiler: g.compiler, f: &function{name: "lambda"}, vars: maps.Clone(g.vars), mutable: maps.Clone(g.mutable), ref: maps.Clone(g.ref), iterating: maps.Clone(g.iterating), seq: g.seq}
	var decl []string
	for i, n := range names {
		sub.bind(n, params[i], false)
		decl = append(decl, n+" "+params[i])
	}
	v := sub.expected(e.right, result)
	g.seq = sub.seq
	return value{fmt.Sprintf("func(%s) %s {\n%sreturn %s\n}", strings.Join(decl, ","), result, sub.b.String(), v.code), typ}
}
