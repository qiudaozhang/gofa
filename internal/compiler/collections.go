package compiler

import (
	"fmt"
	"maps"
	"strings"
)

// Emit only the generic helpers actually used by the program.
var helpers = []struct{ name, src string }{
	{"sortedBy", `func __goraSortedBy[T any,K __goraCmp.Ordered](items []T, key func(T) K) []T {
 type pair struct { item T; key K }
 pairs := make([]pair,len(items))
 for i,v := range items { pairs[i]=pair{v,key(v)} }
 __goraSort.SliceStable(pairs,func(i,j int) bool{return __goraCmp.Less(pairs[i].key,pairs[j].key)})
 out:=make([]T,len(items))
 for i,p:=range pairs {out[i]=p.item}
 return out
 }`},
	{"filter", `func __goraFilter[T any](items []T,f func(T)bool) []T {
 out:=make([]T,0)
 for _,v:=range items{if f(v){out=append(out,v)}}
 return out
 }`},
	{"map", `func __goraMap[T,U any](items []T,f func(T)U) []U {
 out:=make([]U,len(items))
 for i,v:=range items{out[i]=f(v)}
 return out
 }`},
	{"get", `func __goraGet[T any](items []T,i int) __goraOption[T] {
 if i<0||i>=len(items){return __goraOption[T]{}}
 return __goraOption[T]{items[i],true}
 }`},
	{"take", `func __goraTake[T any](items []T,n int) []T {
 n=min(n,len(items))
 out:=make([]T,n)
 copy(out,items[:n])
 return out
 }`},
}

func mapTypes(t string) (string, string) {
	if !strings.HasPrefix(t, "map[") {
		return "", ""
	}
	depth := 1
	for i := 4; i < len(t); i++ {
		switch t[i] {
		case '[':
			depth++
		case ']':
			depth--
			if depth == 0 {
				return t[4:i], t[i+1:]
			}
		}
	}
	return "", ""
}
func (g *generator) literal(e *expr, typ string) value {
	var parts []string
	if e.kind == "list" {
		if typ != "" && !strings.HasPrefix(typ, "[]") {
			fail(e.pos, "expected List type")
		}
		elem := strings.TrimPrefix(typ, "[]")
		for _, a := range e.args {
			v := g.expected(a, elem)
			if elem == "" {
				elem = v.typ
			}
			parts = append(parts, v.code)
		}
		if elem == "" {
			fail(e.pos, "empty list needs a type")
		}
		typ = "[]" + elem
	} else {
		k, t := mapTypes(typ)
		if typ != "" && k == "" {
			fail(e.pos, "expected Map type")
		}
		for i := 0; i < len(e.args); i += 2 {
			key := g.expected(e.args[i], k)
			v := g.expected(e.args[i+1], t)
			if k == "" {
				k = key.typ
				t = v.typ
			}
			parts = append(parts, key.code+":"+v.code)
		}
		if k == "" {
			fail(e.pos, "empty map needs a type")
		}
		typ = "map[" + k + "]" + t
	}
	return value{typ + "{" + strings.Join(parts, ",") + "}", typ}
}
func (g *generator) index(e *expr, write bool) value {
	base := g.eval(e.base)
	if t := g.lookupType(base.typ); t != nil {
		base.typ = g.goType(t.Underlying())
	}
	idx := g.eval(e.index)
	code := base.code + "[" + idx.code + "]"
	if strings.HasPrefix(base.typ, "[]") {
		return value{code, base.typ[2:]}
	}
	_, elem := mapTypes(base.typ)
	if elem == "" {
		fail(e.pos, "index requires List or Map")
	}
	if write {
		return value{code, elem}
	}
	if inner(elem) != "" {
		fail(e.pos, "use getEntry for optional map values")
	}
	item, ok := g.temp(), g.temp()
	g.line("%s,%s := %s", item, ok, code)
	t := g.temp()
	g.line("%s := %s{%s,%s}", t, optional(elem), item, ok)
	return value{t, optional(elem)}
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
	if elem := recvType(v.typ); elem != "" {
		if len(n) != 1 || indexed || s.mutable {
			fail(s.pos, "channel iteration needs one immutable binding")
		}
		g.bind(n[0], elem, false)
		g.line("for %s := range %s {", n[0], v.code)
	} else if strings.HasPrefix(v.typ, "[]") {
		if len(n) != 1 && !indexed || indexed && len(n) != 2 {
			fail(s.pos, "use two bindings with enumerated() or one without")
		}
		item := n[len(n)-1]
		index := "_"
		if indexed {
			index = n[0]
			g.bind(index, "int", false)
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
		g.bind(item, v.typ[2:], s.mutable)
		g.ref[item] = s.mutable
	} else if k, t := mapTypes(v.typ); k != "" && len(n) == 2 && !s.mutable && !indexed {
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
func (g *generator) lambda(e *expr, elem string) value {
	if e.kind != "lambda" {
		fail(e.pos, "expected arrow lambda")
	}
	sub := &generator{compiler: g.compiler, f: &function{name: "lambda", generic: g.f.generic}, vars: maps.Clone(g.vars), mutable: maps.Clone(g.mutable), ref: maps.Clone(g.ref), iterating: maps.Clone(g.iterating), seq: g.seq}
	sub.bind(e.atom, elem, false)
	result := sub.eval(e.right)
	g.seq = sub.seq
	return value{fmt.Sprintf("func(%s %s) %s {\n%sreturn %s\n}", e.atom, elem, result.typ, sub.b.String(), result.code), result.typ}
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
	list := strings.HasPrefix(v.typ, "[]")
	k, _ := mapTypes(v.typ)
	if !list && k == "" && v.typ != "string" {
		fail(e.pos, "unknown method %s on %s", e.atom, v.typ)
	}
	var code string
	typ := v.typ
	switch {
	case e.atom == "len":
		code = "len(" + v.code + ")"
		typ = "int"
	case k != "" && e.atom == "remove":
		g.requireMutable(e.base)
		if !statement {
			fail(e.pos, "remove has no value")
		}
		g.line("delete(%s,%s)", v.code, g.eval(e.args[0]).code)
		return value{}
	case k != "" && e.atom == "clone":
		g.imports["maps"] = "__goraMaps"
		code = "__goraMaps.Clone(" + v.code + ")"
	case !list:
		fail(e.pos, "unknown method %s", e.atom)
	default:
		elem := v.typ[2:]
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
			code = "append(" + typ + "{}," + v.code + "...)"
		case "get", "take":
			g.helpers[e.atom] = true
			arg := g.eval(e.args[0])
			if e.atom == "get" {
				if inner(elem) != "" {
					fail(e.pos, "nested optional value")
				}
				g.helpers["option"] = true
				typ = optional(elem)
				code = "__goraGet(" + v.code + "," + arg.code + ")"
			} else {
				code = "__goraTake(" + v.code + "," + arg.code + ")"
			}
		case "sortedBy", "filter", "map":
			g.helpers[e.atom] = true
			lambda := g.lambda(e.args[0], elem)
			name := "__goraFilter"
			if e.atom == "sortedBy" {
				name = "__goraSortedBy"
				g.imports["sort"] = "__goraSort"
				g.imports["cmp"] = "__goraCmp"
			}
			if e.atom == "map" {
				name = "__goraMap"
				typ = "[]" + lambda.typ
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
