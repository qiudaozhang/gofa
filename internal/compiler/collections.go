package compiler

import (
	"fmt"
	"maps"
	"strings"
)

// Emit only the generic helpers actually used by the program.
var helpers = []struct{ name, src string }{
	{"sortedBy", `func __gofaSortedBy[T any,K __gofaCmp.Ordered](items []T, key func(T) K) []T {
 type pair struct { item T; key K }
 pairs := make([]pair,len(items))
 for i,v := range items { pairs[i]=pair{v,key(v)} }
 __gofaSort.SliceStable(pairs,func(i,j int) bool{return __gofaCmp.Less(pairs[i].key,pairs[j].key)})
 out:=make([]T,len(items))
 for i,p:=range pairs {out[i]=p.item}
 return out
 }`},
	{"filter", `func __gofaFilter[T any](items []T,f func(T)bool) []T {
 out:=make([]T,0)
 for _,v:=range items{if f(v){out=append(out,v)}}
 return out
 }`},
	{"map", `func __gofaMap[T,U any](items []T,f func(T)U) []U {
 out:=make([]U,len(items))
 for i,v:=range items{out[i]=f(v)}
 return out
 }`},
	{"get", `func __gofaGet[T any](items []T,i int) __gofaOption[T] {
 if i<0||i>=len(items){return __gofaOption[T]{}}
 return __gofaOption[T]{items[i],true}
 }`},
	{"take", `func __gofaTake[T any](items []T,n int) []T {
 n=min(n,len(items))
 out:=make([]T,n)
 copy(out,items[:n])
 return out
 }`},
}

func (g *generator) literal(e *expr, typ Type) value {
	var parts []string
	if e.kind == "list" {
		var elem Type
		if !typ.IsZero() {
			var ok bool
			elem, ok = typ.ListElem()
			if !ok {
				fail(e.pos, "expected List type")
			}
		}
		for _, a := range e.args {
			v := g.expected(a, elem)
			if elem.IsZero() {
				elem = v.typ
			}
			parts = append(parts, v.code)
		}
		if elem.IsZero() {
			fail(e.pos, "empty list needs a type")
		}
		typ = typeList(elem)
	} else {
		var key, val Type
		if !typ.IsZero() {
			var ok bool
			key, val, ok = typ.MapKeyVal()
			if !ok {
				fail(e.pos, "expected Map type")
			}
		}
		for i := 0; i < len(e.args); i += 2 {
			k := g.expected(e.args[i], key)
			v := g.expected(e.args[i+1], val)
			if key.IsZero() {
				key, val = k.typ, v.typ
			}
			parts = append(parts, k.code+":"+v.code)
		}
		if key.IsZero() {
			fail(e.pos, "empty map needs a type")
		}
		typ = typeMap(key, val)
	}
	return value{typ.String() + "{" + strings.Join(parts, ",") + "}", typ}
}
func (g *generator) index(e *expr, write bool) value {
	base := g.eval(e.base)
	if t := g.lookupType(base.typ); t != nil {
		base.typ = g.goType(t.Underlying())
	}
	idx := g.eval(e.index)
	code := base.code + "[" + idx.code + "]"
	if elem, ok := base.typ.ListElem(); ok {
		return value{code, elem}
	}
	_, elem, ok := base.typ.MapKeyVal()
	if !ok {
		fail(e.pos, "index requires List or Map")
	}
	if write {
		return value{code, elem}
	}
	if _, nested := elem.OptionalElem(); nested {
		fail(e.pos, "use getEntry for optional map values")
	}
	item, found := g.temp(), g.temp()
	g.line("%s,%s := %s", item, found, code)
	t := g.temp()
	opt := typeOptional(elem)
	g.line("%s := %s{%s,%s}", t, opt, item, found)
	return value{t, opt}
}
func (g *generator) assign(s statement) {
	g.requireMutable(s.target)
	var to value
	if s.target.kind == "index" {
		to = g.index(s.target, true)
	} else {
		to = g.eval(s.target)
	}
	if g.iterating[to.code] {
		fail(s.pos, "cannot replace list during mutable iteration")
	}
	rhs := g.expected(s.value, to.typ)
	g.line("%s %s %s", to.code, s.op, rhs.code)
}
func (g *generator) loop(s statement) {
	defer g.scope()()
	e := s.value
	indexed := e.base != nil && e.atom == "enumerated" && e.args != nil
	if indexed {
		if len(e.args) != 0 || e.attempt {
			fail(e.pos, "invalid enumerated call")
		}
		e = e.base
	}
	v := g.eval(e)
	n := s.names
	if dir, elem, ok := v.typ.ChanInfo(); ok && dir != chanSend {
		if len(n) != 1 || indexed || s.mutable {
			fail(s.pos, "channel iteration needs one immutable binding")
		}
		g.bind(n[0], elem, false)
		g.line("for %s := range %s {", n[0], v.code)
	} else if elem, ok := v.typ.ListElem(); ok {
		if len(n) != 1 && !indexed || indexed && len(n) != 2 {
			fail(s.pos, "use two bindings with enumerated() or one without")
		}
		item := n[len(n)-1]
		index := "_"
		if indexed {
			index = n[0]
			g.bind(index, typeBasic("int"), false)
		}
		if s.mutable {
			g.requireMutable(e)
			g.iterating[v.code] = true
			if index == "_" {
				index = g.temp()
			}
			tmp := g.temp()
			g.line("%s := %s\nfor %s := range %s {\n%s := &%s[%s]", tmp, v.code, index, tmp, item, tmp, index)
		} else {
			g.line("for %s,%s := range %s {", index, item, v.code)
		}
		g.bind(item, elem, s.mutable)
		g.ref[item] = s.mutable
	} else if k, t, ok := v.typ.MapKeyVal(); ok && len(n) == 2 && !s.mutable && !indexed {
		g.line("for %s,%s := range %s {", n[0], n[1], v.code)
		g.bind(n[0], k, false)
		g.bind(n[1], t, false)
	} else {
		fail(s.pos, "expected List or key/value Map iteration")
	}
	g.loops++
	g.block(s.body, nil)
	g.loops--
	g.line("}")
}
func (g *generator) lambda(e *expr, elem Type) value {
	if e.kind != "lambda" {
		fail(e.pos, "expected arrow lambda")
	}
	sub := &generator{compiler: g.compiler, f: &function{name: "lambda", generic: g.f.generic}, vars: maps.Clone(g.vars), mutable: maps.Clone(g.mutable), ref: maps.Clone(g.ref), iterating: maps.Clone(g.iterating), seq: g.seq}
	sub.bind(e.atom, elem, false)
	result := sub.eval(e.right)
	g.seq = sub.seq
	return value{fmt.Sprintf("func(%s %s) %s {\n%sreturn %s\n}", e.atom, elem.String(), result.typ.String(), sub.b.String(), result.code), result.typ}
}
func (g *generator) collection(v value, e *expr, statement bool) value {
	if e.attempt || e.safe {
		fail(e.pos, "invalid collection call")
	}
	arity := 1
	if e.atom == "len" || e.atom == "clone" {
		arity = 0
	}
	if len(e.args) != arity {
		fail(e.pos, "invalid arguments for %s", e.atom)
	}
	elem, list := v.typ.ListElem()
	_, _, isMap := v.typ.MapKeyVal()
	if !list && !isMap && !v.typ.IsString() {
		fail(e.pos, "unknown method %s on %s", e.atom, v.typ.String())
	}
	var code string
	typ := v.typ
	switch {
	case e.atom == "len":
		code = "len(" + v.code + ")"
		typ = typeBasic("int")
	case isMap && e.atom == "remove":
		g.requireMutable(e.base)
		if !statement {
			fail(e.pos, "remove has no value")
		}
		g.line("delete(%s,%s)", v.code, g.eval(e.args[0]).code)
		return value{}
	case isMap && e.atom == "clone":
		g.imports["maps"] = "__gofaMaps"
		code = "__gofaMaps.Clone(" + v.code + ")"
	case !list:
		fail(e.pos, "unknown method %s", e.atom)
	default:
		switch e.atom {
		case "push":
			g.requireMutable(e.base)
			if g.iterating[v.code] {
				fail(e.pos, "cannot push during mutable iteration")
			}
			if !statement {
				fail(e.pos, "push has no value")
			}
			g.line("%s = append(%s,%s)", v.code, v.code, g.expected(e.args[0], elem).code)
			return value{}
		case "clone":
			code = "append(" + typ.String() + "{}, " + v.code + "...)"
		case "get", "take":
			g.helpers[e.atom] = true
			arg := g.eval(e.args[0])
			if e.atom == "get" {
				if _, nested := elem.OptionalElem(); nested {
					fail(e.pos, "nested optional value")
				}
				g.helpers["option"] = true
				typ = typeOptional(elem)
				code = "__gofaGet(" + v.code + "," + arg.code + ")"
			} else {
				code = "__gofaTake(" + v.code + "," + arg.code + ")"
			}
		case "sortedBy", "filter", "map":
			g.helpers[e.atom] = true
			lambda := g.lambda(e.args[0], elem)
			name := "__gofaFilter"
			if e.atom == "sortedBy" {
				name = "__gofaSortedBy"
				g.imports["sort"] = "__gofaSort"
				g.imports["cmp"] = "__gofaCmp"
			}
			if e.atom == "map" {
				name = "__gofaMap"
				typ = typeList(lambda.typ)
			}
			code = name + "(" + v.code + "," + lambda.code + ")"
		default:
			fail(e.pos, "unknown list method %s", e.atom)
		}
	}
	t := g.temp()
	g.line("%s := %s", t, code)
	if statement {
		g.line("_ = %s", t)
	}
	return value{t, typ}
}
