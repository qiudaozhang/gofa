package compiler

import "maps"

// Emit only the generic helpers actually used by the program.
var helpers = []struct{ name, src string }{
	{"typeAs", `func __gofaTypeAs[T any](input any) __gofaOption[T] {
 item, ok := input.(T)
 return __gofaOption[T]{item:item,ok:ok}
 }`},
	{"emptyList", `func __gofaEmptyList[T any](_ T) []T { return []T{} }`},
	{"emptyMap", `func __gofaEmptyMap[K comparable,V any](_ K,_ V) map[K]V { return map[K]V{} }`},
	{"sortedBy", `func __gofaSortedBy[T any,K __gofaCmp.Ordered](items []T, key func(T) K) []T {
 type entry struct { key K; index int }
 order := make([]entry,len(items))
 for i,v := range items { order[i]=entry{key(v),i} }
 __gofaSlices.SortStableFunc(order,func(a,b entry) int{return __gofaCmp.Compare(a.key,b.key)})
 out:=make([]T,len(items))
 for i,e:=range order {out[i]=items[e.index]}
 return out
 }`},
	{"find", `func __gofaFind[T any](items []T, f func(T)bool) __gofaOption[T] {
 for _,v:=range items{if f(v){return __gofaOption[T]{v,true}}}
 return __gofaOption[T]{}
 }`},
	{"any", `func __gofaAny[T any](items []T, f func(T)bool) bool {
 for _,v:=range items{if f(v){return true}}
 return false
 }`},
	{"all", `func __gofaAll[T any](items []T, f func(T)bool) bool {
 for _,v:=range items{if !f(v){return false}}
 return true
 }`},
	{"flatMap", `func __gofaFlatMap[T,U any](items []T,f func(T)[]U) []U {
 out:=make([]U,0)
 for _,v:=range items{out=append(out,f(v)...)}
 return out
 }`},
	{"sum", `func __gofaSum[T any,N ~int|~int8|~int16|~int32|~int64|~uint|~uint8|~uint16|~uint32|~uint64|~uintptr|~float32|~float64|~complex64|~complex128](items []T,f func(T)N) N {
 var total N
 for _,v:=range items{total+=f(v)}
 return total
 }`},
	{"filter", `func __gofaFilter[T any](items []T,f func(T)bool) []T {
 out:=make([]T,0,len(items))
 for _,v:=range items{if f(v){out=append(out,v)}}
 return out
 }`},
	{"map", `func __gofaMap[T,U any](items []T,f func(T)U) []U {
 out:=make([]U,len(items))
 for i,v:=range items{out[i]=f(v)}
 return out
 }`},
	{"findErr", `func __gofaFindErr[T any](items []T, f func(T)(bool,error)) (__gofaOption[T],error) {
 for _,v:=range items{if ok,err:=f(v);err!=nil{return __gofaOption[T]{},err}else if ok{return __gofaOption[T]{v,true},nil}}
 return __gofaOption[T]{},nil
 }`},
	{"anyErr", `func __gofaAnyErr[T any](items []T, f func(T)(bool,error)) (bool,error) {
 for _,v:=range items{if ok,err:=f(v);err!=nil{return false,err}else if ok{return true,nil}}
 return false,nil
 }`},
	{"allErr", `func __gofaAllErr[T any](items []T, f func(T)(bool,error)) (bool,error) {
 for _,v:=range items{if ok,err:=f(v);err!=nil{return false,err}else if !ok{return false,nil}}
 return true,nil
 }`},
	{"flatMapErr", `func __gofaFlatMapErr[T,U any](items []T,f func(T)([]U,error)) ([]U,error) {
 out:=make([]U,0)
 for _,v:=range items{r,err:=f(v);if err!=nil{var zero []U;return zero,err};out=append(out,r...)}
 return out,nil
 }`},
	{"sumErr", `func __gofaSumErr[T any,N ~int|~int8|~int16|~int32|~int64|~uint|~uint8|~uint16|~uint32|~uint64|~uintptr|~float32|~float64|~complex64|~complex128](items []T,f func(T)(N,error)) (N,error) {
 var total N
 for _,v:=range items{n,err:=f(v);if err!=nil{return total,err};total+=n}
 return total,nil
 }`},
	{"filterErr", `func __gofaFilterErr[T any](items []T,f func(T)(bool,error)) ([]T,error) {
 out:=make([]T,0,len(items))
 for _,v:=range items{ok,err:=f(v);if err!=nil{var zero []T;return zero,err};if ok{out=append(out,v)}}
 return out,nil
 }`},
	{"mapErr", `func __gofaMapErr[T,U any](items []T,f func(T)(U,error)) ([]U,error) {
 out:=make([]U,len(items))
 for i,v:=range items{r,err:=f(v);if err!=nil{var zero []U;return zero,err};out[i]=r}
 return out,nil
 }`},
	{"sortedByErr", `func __gofaSortedByErr[T any,K __gofaCmp.Ordered](items []T, key func(T)(K,error)) ([]T,error) {
 type entry struct { key K; index int }
 order := make([]entry,len(items))
 for i,v:=range items{k,err:=key(v);if err!=nil{var zero []T;return zero,err};order[i]=entry{key:k,index:i}}
 __gofaSlices.SortStableFunc(order,func(a,b entry) int{return __gofaCmp.Compare(a.key,b.key)})
 out:=make([]T,len(items))
 for i,e:=range order {out[i]=items[e.index]}
 return out,nil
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
	o := operands{g: g}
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
			o.add(v.code)
		}
		if elem.IsZero() {
			fail(e.pos, "empty list needs a type")
		}
		for _, x := range o.values {
			fields = append(fields, irField{value: x})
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
			o.add(k.code)
			v := g.expected(e.args[i+1], val)
			if key.IsZero() {
				key, val = k.typ, v.typ
			}
			o.add(v.code)
		}
		if key.IsZero() {
			fail(e.pos, "empty map needs a type")
		}
		for i := 0; i < len(o.values); i += 2 {
			fields = append(fields, irField{mapKey: o.values[i], value: o.values[i+1]})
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
	o := operands{g: g}
	o.add(base.code)
	o.add(g.eval(e.index).code)
	code := irIndex{x: o.values[0], index: o.values[1]}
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
	if s.target.base != nil && s.target.kind == "" && s.target.selectorPlan != nil &&
		s.target.selectorPlan.kind == selectorRecordField && s.target.selectorPlan.foreignPkg != "" &&
		s.target.selectorPlan.typ.HasOptional() {
		plan := s.target.selectorPlan
		base := g.eval(s.target.base)
		o := operands{g: g}
		target := o.destination(irSel(base.code, plan.name))
		rhs := g.expected(s.value, plan.typ)
		rhs = g.convertToForeign(rhs, plan.declared, plan.foreignPkg)
		g.emit(irOne(s.op, target(), rhs.code))
		return
	}
	var to value
	if s.target.kind == "index" {
		to = g.index(s.target, true)
	} else {
		to = g.eval(s.target)
	}
	if g.iterating[renderIRExpr(to.code)] {
		fail(s.pos, "cannot replace list during mutable iteration")
	}
	// Preserve the destination (including a map key) before lowering the RHS.
	o := operands{g: g}
	target := o.destination(to.code)
	o.add(g.expected(s.value, to.typ).code)
	g.emit(irOne(s.op, target(), o.values[len(o.values)-1]))
}
func (g *lowerer) loop(s statement) {
	defer g.scope()()
	e := s.value
	indexed := e.base != nil && e.atom == "enumerated" && e.args != nil
	if indexed {
		if len(e.args) != 0 || e.handler != "" {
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
	funcResult := result.typ.String()
	retValues := []irExpr{result.code}
	if e.throws {
		funcResult = "(" + result.typ.String() + ",error)"
		retValues = append(retValues, irLit{"nil"})
	}
	body = append(body, irReturn{values: retValues})
	g.seq = sub.seq
	fn := irFuncLit{
		params: []irParam{{name: e.atom, typ: elem.String()}},
		result: funcResult,
		throws: e.throws,
		value:  result.typ,
		body:   body,
	}
	return value{fn, result.typ}
}

func (g *lowerer) throwingCollection(v value, e *expr) (irCall, Type) {
	elem, _ := v.typ.ListElem()
	g.helpers[e.atom+"Err"] = true
	if e.atom == "find" {
		g.helpers["option"] = true
	}
	lambda := g.lambda(e.args[0], elem)
	if e.atom == "sortedBy" {
		g.imports["slices"] = "__gofaSlices"
		g.imports["cmp"] = "__gofaCmp"
	}
	name := "__gofa" + exported(e.atom) + "Err"
	return irCall{callee: irName{name}, args: []irExpr{v.code, lambda.code}}, e.call.result
}
func (g *lowerer) collection(v value, e *expr, statement bool) value {
	elem, list := v.typ.ListElem()
	_, _, isMap := v.typ.MapKeyVal()
	var code irExpr
	typ := v.typ
	if v.typ.IsString() {
		switch e.atom {
		case "len", "byteLen":
			code = irCallNamed("len", v.code)
			typ = typeBasic("int")
		case "bytes":
			code = irCallNamed("[]byte", v.code)
			typ = typeList(typeBasic("byte"))
		case "runes":
			code = irCallNamed("[]rune", v.code)
			typ = typeList(typeBasic("rune"))
		default:
			fail(e.pos, "unknown method %s", e.atom)
		}
	} else {
		switch {
		case e.atom == "len":
			code = irCallNamed("len", v.code)
			typ = typeBasic("int")
		case isMap && e.atom == "remove":
			o := operands{g: g}
			o.add(v.code)
			o.add(g.callArgValue(e, 0).code)
			g.emit(irExprStmt{irCallNamed("delete", o.values...)})
			return value{}
		case isMap && e.atom == "clone":
			g.imports["maps"] = "__gofaMaps"
			code = irCallNamed("__gofaMaps.Clone", v.code)
		case !list:
			fail(e.pos, "unknown method %s", e.atom)
		default:
			switch e.atom {
			case "push":
				if g.iterating[renderIRExpr(v.code)] {
					fail(e.pos, "cannot push during mutable iteration")
				}
				o := operands{g: g}
				target := o.destination(v.code)
				o.add(v.code)
				o.add(g.callArgValue(e, 0).code)
				g.emit(irOne("=", target(), irCallNamed("append", o.values[len(o.values)-2:]...)))
				return value{}
			case "clone":
				code = irCallNamed("append", irComposite{typ: typ.String()}, v.code)
				if call, ok := code.(irCallName); ok {
					call.ellipsis = true
					code = call
				}
			case "get", "take":
				g.helpers[e.atom] = true
				o := operands{g: g}
				o.add(v.code)
				o.add(g.callArgValue(e, 0).code)
				if e.atom == "get" {
					g.helpers["option"] = true
					typ = typeOptional(elem)
					code = irCallNamed("__gofaGet", o.values...)
				} else {
					code = irCallNamed("__gofaTake", o.values...)
				}
			case "sum", "find", "any", "all", "flatMap":
				g.helpers[e.atom] = true
				if e.atom == "find" {
					g.helpers["option"] = true
				}
				typ = e.call.result
				var fn irExpr
				if len(e.args) == 0 {
					fn = irFuncLit{params: []irParam{{name: "x", typ: elem.String()}}, result: elem.String(), body: []irStmt{irReturn{values: []irExpr{irIdent("x")}}}}
				} else {
					fn = g.lambda(e.args[0], elem).code
				}
				code = irCallNamed("__gofa"+exported(e.atom), v.code, fn)
			case "sortedBy", "filter", "map":
				g.helpers[e.atom] = true
				lambda := g.lambda(e.args[0], elem)
				name := "__gofaFilter"
				if e.atom == "sortedBy" {
					name = "__gofaSortedBy"
					g.imports["slices"] = "__gofaSlices"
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
	}
	t := g.temp()
	g.emit(irOne(":=", irIdent(t), code))
	if statement {
		g.emit(irOne("=", irIdent("_"), irIdent(t)))
	}
	return value{irIdent(t), typ}
}
