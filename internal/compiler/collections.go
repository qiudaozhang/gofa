package compiler

import "maps"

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

func (g *lowerer) literal(e *expr, typ Type) value {
	var fields []irField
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
			fields = append(fields, irField{value: v.code})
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
			fields = append(fields, irField{key: renderIRExpr(k.code), value: v.code})
		}
		if key.IsZero() {
			fail(e.pos, "empty map needs a type")
		}
		typ = typeMap(key, val)
	}
	return value{irComposite{typ: typ.String(), fields: fields}, typ}
}
func (g *lowerer) index(e *expr, write bool) value {
	base := g.eval(e.base)
	if t := g.lookupType(base.typ); t != nil {
		base.typ = g.goType(t.Underlying())
	}
	idx := g.eval(e.index)
	code := irIndex{x: base.code, index: idx.code}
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
	g.emit(irSimple{
		lhs: []irExpr{irIdent(item), irIdent(found)},
		op:  ":=",
		rhs: []irExpr{code},
	})
	t := g.temp()
	opt := typeOptional(elem)
	g.emit(irOne(":=", irIdent(t), irComposite{
		typ: opt.String(),
		fields: []irField{
			{value: irIdent(item)},
			{value: irIdent(found)},
		},
	}))
	return value{irIdent(t), opt}
}
func (g *lowerer) assign(s statement) {
	g.requireMutable(s.target)
	var to value
	if s.target.kind == "index" {
		to = g.index(s.target, true)
	} else {
		to = g.eval(s.target)
	}
	if g.iterating[renderIRExpr(to.code)] {
		fail(s.pos, "cannot replace list during mutable iteration")
	}
	rhs := g.expected(s.value, to.typ)
	g.emit(irSimple{lhs: []irExpr{to.code}, op: s.op, rhs: []irExpr{rhs.code}})
}
func (g *lowerer) loop(s statement) {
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
		body := g.collect(func() {
			g.loops++
			g.block(s.body, nil)
			g.loops--
		})
		g.emit(irFor{rangeLHS: []string{n[0]}, rangeX: v.code, body: body})
		return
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
		var body []irStmt
		if s.mutable {
			g.requireMutable(e)
			g.iterating[renderIRExpr(v.code)] = true
			if index == "_" {
				index = g.temp()
			}
			tmp := g.temp()
			g.emit(irOne(":=", irIdent(tmp), v.code))
			g.bind(item, elem, s.mutable)
			g.ref[item] = s.mutable
			body = g.collect(func() {
				g.emit(irOne(":=", irIdent(item), irUnary{op: "&", x: irIndex{x: irIdent(tmp), index: irIdent(index)}}))
				g.loops++
				g.block(s.body, nil)
				g.loops--
			})
			g.emit(irFor{rangeLHS: []string{index}, rangeX: irIdent(tmp), body: body})
			return
		}
		g.bind(item, elem, s.mutable)
		g.ref[item] = s.mutable
		body = g.collect(func() {
			g.loops++
			g.block(s.body, nil)
			g.loops--
		})
		g.emit(irFor{rangeLHS: []string{index, item}, rangeX: v.code, body: body})
		return
	} else if k, t, ok := v.typ.MapKeyVal(); ok && len(n) == 2 && !s.mutable && !indexed {
		g.bind(n[0], k, false)
		g.bind(n[1], t, false)
		body := g.collect(func() {
			g.loops++
			g.block(s.body, nil)
			g.loops--
		})
		g.emit(irFor{rangeLHS: []string{n[0], n[1]}, rangeX: v.code, body: body})
		return
	}
	fail(s.pos, "expected List or key/value Map iteration")
}
func (g *lowerer) lambda(e *expr, elem Type) value {
	if e.kind != "lambda" {
		fail(e.pos, "expected arrow lambda")
	}
	var body []irStmt
	sub := &lowerer{
		compiler: g.compiler, f: &function{name: "lambda", generic: g.f.generic},
		body: &body, vars: maps.Clone(g.vars), mutable: maps.Clone(g.mutable),
		ref: maps.Clone(g.ref), iterating: maps.Clone(g.iterating), seq: g.seq,
	}
	sub.bind(e.atom, elem, false)
	result := sub.eval(e.right)
	body = append(body, irReturn{values: []irExpr{result.code}})
	g.seq = sub.seq
	fn := irFuncLit{
		params: []irParam{{name: e.atom, typ: elem.String()}},
		result: result.typ.String(),
		body:   body,
	}
	return value{fn, result.typ}
}
func (g *lowerer) collection(v value, e *expr, statement bool) value {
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
	var code irExpr
	typ := v.typ
	switch {
	case e.atom == "len":
		code = irCallNamed("len", v.code)
		typ = typeBasic("int")
	case isMap && e.atom == "remove":
		g.requireMutable(e.base)
		if !statement {
			fail(e.pos, "remove has no value")
		}
		g.emit(irExprStmt{irCallNamed("delete", v.code, g.eval(e.args[0]).code)})
		return value{}
	case isMap && e.atom == "clone":
		g.imports["maps"] = "__gofaMaps"
		code = irCallNamed("__gofaMaps.Clone", v.code)
	case !list:
		fail(e.pos, "unknown method %s", e.atom)
	default:
		switch e.atom {
		case "push":
			g.requireMutable(e.base)
			if g.iterating[renderIRExpr(v.code)] {
				fail(e.pos, "cannot push during mutable iteration")
			}
			if !statement {
				fail(e.pos, "push has no value")
			}
			g.emit(irSimple{
				lhs: []irExpr{v.code},
				op:  "=",
				rhs: []irExpr{irCallNamed("append", v.code, g.expected(e.args[0], elem).code)},
			})
			return value{}
		case "clone":
			code = irCallNamed("append", irComposite{typ: typ.String()}, v.code)
			if call, ok := code.(irCallName); ok {
				call.ellipsis = true
				code = call
			}
		case "get", "take":
			g.helpers[e.atom] = true
			arg := g.eval(e.args[0])
			if e.atom == "get" {
				if _, nested := elem.OptionalElem(); nested {
					fail(e.pos, "nested optional value")
				}
				g.helpers["option"] = true
				typ = typeOptional(elem)
				code = irCallNamed("__gofaGet", v.code, arg.code)
			} else {
				code = irCallNamed("__gofaTake", v.code, arg.code)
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
			code = irCallNamed(name, v.code, lambda.code)
		default:
			fail(e.pos, "unknown list method %s", e.atom)
		}
	}
	t := g.temp()
	g.emit(irOne(":=", irIdent(t), code))
	if statement {
		g.emit(irOne("=", irIdent("_"), irIdent(t)))
	}
	return value{irIdent(t), typ}
}
