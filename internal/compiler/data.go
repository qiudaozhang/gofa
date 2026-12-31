package compiler

import (
	"fmt"
	"maps"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

func pointer(mut bool) string {
	if mut {
		return "*"
	}
	return ""
}
func (f field) goName() string {
	if !f.public {
		return f.name
	}
	r, n := utf8.DecodeRuneInString(f.name)
	return string(unicode.ToUpper(r)) + f.name[n:]
}
func (f field) tag() string {
	var tags []string
	if f.jsonName != "" {
		tags = append(tags, "json:"+strconv.Quote(f.jsonName))
	}
	if f.dbName != "" {
		tags = append(tags, "db:"+strconv.Quote(f.dbName))
	}
	return strings.Join(tags, " ")
}

func (c *compiler) emitData(src *strings.Builder, prog program) {
	for _, r := range prog.records {
		fmt.Fprintf(src, "type %s struct {\n", r.name+typeDeclaration(r.generic))
		for _, f := range r.fields {
			if f.public && f.typ.HasOptional() {
				c.helpers["jsonOption"] = true
			}
			fmt.Fprint(src, f.goName(), " ", f.typ.String())
			if tag := f.tag(); tag != "" {
				fmt.Fprintf(src, " `%s`", tag)
			}
			fmt.Fprintln(src)
		}
		fmt.Fprintln(src, "}")
	}
	if c.helpers["option"] || strings.Contains(src.String(), "GofaOption[") || hasOptional(c.generated) {
		c.helpers["jsonOption"] = true
		src.WriteString("type GofaOption[T any] struct{item T; ok bool}\n")
	}
	for _, h := range helpers {
		if c.helpers[h.name] {
			src.WriteString(h.src + "\n")
		}
	}
}
func hasOptional(src map[string]string) bool {
	for _, s := range src {
		if strings.Contains(s, "GofaOption[") {
			return true
		}
	}
	return false
}
func (g *lowerer) scope() func() {
	vars, mut, refs, iter := g.vars, g.mutable, g.ref, g.iterating
	g.vars = maps.Clone(vars)
	g.mutable = maps.Clone(mut)
	g.ref = maps.Clone(refs)
	g.iterating = maps.Clone(iter)
	return func() { g.vars = vars; g.mutable = mut; g.ref = refs; g.iterating = iter }
}
func (g *lowerer) bind(name string, typ Type, mut bool) {
	g.vars[name] = typ
	g.mutable[name] = mut
	g.ref[name] = false
}
func (g *lowerer) requireMutable(e *expr) {
	for e.base != nil {
		if e.args != nil || e.safe {
			fail(e.pos, "expected mutable target")
		}
		e = e.base
	}
	if e.args != nil || !g.mutable[e.atom] {
		fail(e.pos, "expected mutable target, use var or mut for %s", e.atom)
	}
}
func (g *lowerer) expected(e *expr, typ Type) value {
	if e.goAdapter != nil {
		v := g.adaptCallback(e)
		if _, optional := typ.OptionalElem(); optional {
			if v.typ.IsOptional() {
				return v
			}
			return value{irComposite{typ: typ.String(), fields: []irField{{key: "item", value: v.code}, {key: "ok", value: irLit{"true"}}}}, typ}
		}
		return v
	}
	if e.kind == "lambda" {
		return g.closure(e, typ)
	}
	target, optional := typ.OptionalElem()
	if e.atom == "nil" {
		if optional {
			return value{irComposite{typ: typ.String()}, typ}
		}
		return value{irLit{"nil"}, typ}
	}
	var v value
	if e.kind == "list" || e.kind == "map" {
		t := typ
		if optional {
			t = target
		}
		v = g.special(e, t)
	} else {
		v = g.eval(e)
	}
	if optional && !v.typ.IsOptional() {
		if v.typ.IsGoNilable() {
			return goOption(v.code, typ)
		}
		return value{irComposite{typ: typ.String(), fields: []irField{{key: "item", value: v.code}, {key: "ok", value: irLit{"true"}}}}, typ}
	}
	return v
}
func (g *lowerer) ifValue(e *expr) value {
	cond := g.eval(e.left)
	resultType := e.typ
	if resultType.IsZero() || isVoidType(resultType) {
		yes := g.collect(func() { g.block(e.thenBody, nil) })
		no := g.collect(func() { g.block(e.elseBody, nil) })
		g.mark(e.pos)
		g.emit(irIf{cond: cond.code, body: yes, other: no, hasElse: true})
		return value{typ: typeVoid()}
	}
	temp := g.temp()
	g.emit(irVar{name: temp, typ: resultType.String()})
	yield := value{code: irIdent(temp), typ: resultType}
	yes := g.collect(func() { g.block(e.thenBody, &yield) })
	no := g.collect(func() { g.block(e.elseBody, &yield) })
	g.mark(e.pos)
	g.emit(irIf{cond: cond.code, body: yes, other: no, hasElse: true})
	return value{code: irIdent(temp), typ: resultType}
}

func (g *lowerer) special(e *expr, typ Type) value {
	switch e.kind {
	case "if":
		return g.ifValue(e)
	case "match":
		return g.matchValue(e)
	case "record":
		plan := e.recordPlan
		if plan == nil {
			fail(e.pos, "missing record resolution")
		}
		recordType := e.typ
		var parts []irField
		o := operands{g: g}
		foreignPkg := ""
		if strings.Contains(plan.rec.name, ".") {
			foreignPkg = strings.SplitN(plan.rec.name, ".", 2)[0]
		}
		for i, f := range plan.fields {
			parts = append(parts, irField{key: f.goName()})
			ft := plan.binding.apply(f.typ)
			v := g.expected(e.args[i], ft)
			if foreignPkg != "" && ft.HasOptional() {
				v = g.convertToForeign(v, f.typ, foreignPkg)
			}
			o.add(v.code)
		}
		if e.update != nil {
			// Evaluate explicit fields before the base, then modify a copy.
			for i, x := range o.values {
				o.values[i] = g.snapshot(x)
			}
			base := g.eval(e.update)
			out := irIdent(g.temp())
			g.emit(irOne(":=", out, base.code))
			for i, f := range parts {
				g.emit(irOne("=", irSel(out, f.key), o.values[i]))
			}
			return value{out, recordType}
		}
		for _, f := range plan.defaults {
			key := "default:" + plan.rec.name + "." + f.name
			if g.active[key] {
				fail(f.initial.pos, "recursive field default for %s", f.name)
			}
			g.active[key] = true
			parts = append(parts, irField{key: f.goName()})
			o.add(g.expected(f.initial, plan.binding.apply(f.typ)).code)
			delete(g.active, key)
		}
		for i := range parts {
			parts[i].value = o.values[i]
		}
		return value{irComposite{typ: recordType.String(), fields: parts}, recordType}
	case "list", "map":
		return g.literal(e, typ)
	case "slice":
		base := g.eval(e.base)
		o := operands{g: g}
		o.add(base.code)
		if e.index != nil {
			o.add(g.eval(e.index).code)
		}
		if e.right != nil {
			o.add(g.eval(e.right).code)
		}
		slice := irSlice{x: o.values[0]}
		if e.index != nil {
			slice.low = o.values[1]
		}
		if e.right != nil {
			slice.high = o.values[len(o.values)-1]
		}
		return value{slice, base.typ}
	case "index":
		return g.index(e, false)
	}
	fail(e.pos, "unexpected %s expression", e.kind)
	return value{}
}
func (g *lowerer) field(e *expr) value {
	if e.constDecl != nil {
		name := e.constDecl.goName()
		if e.base != nil {
			name = e.base.atom + "." + name
		}
		return value{qualifiedIRName(name), e.constDecl.typ}
	}
	if g.isPackage(e) {
		obj := g.packages[e.base.atom].Scope().Lookup(e.atom)
		if obj == nil || !obj.Exported() {
			fail(e.pos, "unknown Go symbol %s", e.atom)
		}
		return value{irSelector{x: irIdent(e.base.atom), name: e.atom}, g.goType(obj.Type())}
	}
	plan := e.selectorPlan
	if plan == nil {
		fail(e.pos, "missing field resolution")
	}
	v := g.eval(e.base)
	switch plan.kind {
	case selectorGoField:
		if !e.safe {
			return value{irSel(v.code, e.atom), plan.typ}
		}
		tmp := g.temp()
		g.emit(irVar{name: tmp, typ: e.typ.String()})
		body := g.collect(func() {
			field := irSel(irSel(v.code, "item"), e.atom)
			var rhs irExpr = field
			if !plan.typ.IsOptional() {
				if goNilableType(plan.typ.origin) {
					rhs = goOption(g.snapshot(field), e.typ).code
				} else {
					rhs = irComposite{typ: e.typ.String(), fields: []irField{{key: "item", value: field}, {key: "ok", value: irLit{"true"}}}}
				}
			}
			g.emit(irOne("=", irIdent(tmp), rhs))
		})
		g.emit(irIf{cond: irSel(v.code, "ok"), body: body})
		return value{irIdent(tmp), e.typ}
	case selectorRecordMethodValue:
		method := value{irSel(v.code, plan.name), plan.typ}
		pkg := g.foreignPackageAlias(v.typ)
		if pkg == "" || !plan.typ.HasOptional() {
			return method
		}
		// Capture the bound receiver once. Private option types must never
		// appear in a signature outside their defining package.
		bound := g.snapshot(method.code)
		params, result, _ := plan.typ.Func()
		var decl []irParam
		body := g.collect(func() {
			var args []irExpr
			for i, t := range params {
				name := g.temp()
				decl = append(decl, irParam{name: name, typ: t.String()})
				args = append(args, g.convertToForeign(value{irIdent(name), t}, e.target.params[i].typ, pkg).code)
			}
			call := irCall{callee: bound, args: args}
			if result.IsZero() {
				g.emit(irExprStmt{call})
				return
			}
			out := g.convertFromForeign(value{call, result}, e.target.result)
			g.emit(irReturn{values: []irExpr{out.code}})
		})
		return value{irFuncLit{params: decl, result: result.String(), body: body}, plan.typ}
	case selectorRecordField:
		if !e.safe {
			val := value{irSel(v.code, plan.name), plan.typ}
			if plan.foreignPkg != "" && plan.typ.HasOptional() {
				return g.convertFromForeign(val, plan.declared)
			}
			return val
		}
		if plan.foreignPkg != "" && plan.typ.HasOptional() {
			result := plan.typ
			if !result.IsOptional() {
				result = typeOptional(result)
			}
			t := g.temp()
			g.emit(irVar{name: t, typ: result.String()})
			body := g.collect(func() {
				raw := value{irSel(irSel(v.code, "item"), plan.name), plan.typ}
				converted := g.convertFromForeign(raw, plan.declared)
				final := converted
				if !plan.typ.IsOptional() {
					final = value{irComposite{typ: result.String(), fields: []irField{
						{key: "item", value: converted.code},
						{key: "ok", value: irLit{"true"}},
					}}, result}
				}
				g.emit(irOne("=", irIdent(t), final.code))
			})
			g.emit(irIf{cond: irSel(v.code, "ok"), body: body})
			return value{irIdent(t), result}
		}
		result := plan.typ
		rhs := irExpr(irSel(irSel(v.code, "item"), plan.name))
		if !result.IsOptional() {
			result = typeOptional(result)
			rhs = irComposite{typ: result.String(), fields: []irField{
				{key: "item", value: rhs},
				{key: "ok", value: irLit{"true"}},
			}}
		}
		t := g.temp()
		g.emit(irVar{name: t, typ: result.String()})
		g.emit(irIf{cond: irSel(v.code, "ok"), body: []irStmt{irOne("=", irIdent(t), rhs)}})
		return value{irIdent(t), result}
	}
	fail(e.pos, "missing field resolution")
	return value{}
}
func (g *lowerer) coalesce(e *expr, v value) value {
	typ, ok := v.typ.OptionalElem()
	if !ok {
		fail(e.pos, "?? requires optional value")
	}
	t := g.temp()
	g.emit(irOne(":=", irIdent(t), irSel(v.code, "item")))
	body := g.collect(func() {
		if e.right.kind == "raise" {
			if !g.f.throws {
				fail(e.pos, "throw requires throws")
			}
			err := g.eval(e.right.right)
			g.emit(irPropagate{err: err.code})
		} else {
			rhs := g.expected(e.right, typ)
			g.emit(irOne("=", irIdent(t), rhs.code))
		}
	})
	g.emit(irIf{cond: irNot(irSel(v.code, "ok")), body: body})
	return value{irIdent(t), typ}
}
func (g *lowerer) interpolate(e *expr) value {
	parts := operands{g: g}
	for _, part := range e.stringParts() {
		if part.value == nil {
			parts.add(irLit{strconv.Quote(part.literal)})
			continue
		}
		v := g.eval(part.value)
		parts.add(irFormat{x: v.code, typ: v.typ})
	}
	return value{irConcat{parts: parts.values}, typeBasic("string")}
}

func (g *lowerer) isPackage(e *expr) bool {
	return e.base != nil && e.base.base == nil && e.base.args == nil && g.vars[e.base.atom].IsZero() && g.packages[e.base.atom] != nil
}

// Materialize a multi-result call once, before declaring any user bindings.
// Each imported result may need its own package-local optional conversion.
func (g *lowerer) tupleValues(e *expr) []irExpr {
	if e.kind == "tuple" {
		o := operands{g: g}
		for i, a := range e.args {
			o.add(g.expected(a, e.typ.args[i]).code)
		}
		return o.values
	}
	call, pkg := g.tupleCallExpr(e)
	return g.tupleCallValues(e, call, pkg)
}

func (g *lowerer) tupleCallValues(e *expr, call irExpr, pkg string) []irExpr {
	slots := make([]irExpr, len(e.typ.args))
	for i := range slots {
		slots[i] = irIdent(g.temp())
	}
	lhs := append([]irExpr(nil), slots...)
	throws := e.call != nil && e.call.throws
	var errName string
	if throws {
		errName = g.temp()
		lhs = append(lhs, irIdent(errName))
	}
	g.emit(irAssign(":=", lhs, []irExpr{call}))
	values := slots
	if pkg != "" {
		converted := append([]irExpr(nil), slots...)
		for i, typ := range e.typ.args {
			converted[i] = g.convertFromForeign(value{converted[i], typ}, e.target.result.args[i]).code
		}
		values = converted
	}
	for i, mode := range e.call.tupleModes {
		target := e.typ.args[i]
		switch mode {
		case goLiftNil:
			values[i] = goOption(slots[i], target).code
		case goPresent:
			values[i] = irComposite{typ: target.String(), fields: []irField{{key: "item", value: slots[i]}, {key: "ok", value: irLit{"true"}}}}
		case goConvertBasic:
			values[i] = irCallNamed(target.String(), slots[i])
		}
		if mode != goDirect && e.handler != "" {
			values[i] = g.snapshot(values[i])
		}
	}
	if throws {
		var handler []irStmt
		if e.handler != "" {
			restore := g.scope()
			g.bind(e.handler, typeBasic("error"), false)
			handler = g.collect(func() {
				g.emit(irOne(":=", irIdent(e.handler), irIdent(errName)))
				g.emit(irOne("=", irIdent("_"), irIdent(e.handler)))
				prefix := e.recovery
				var last *statement
				if len(prefix) > 0 && prefix[len(prefix)-1].kind == "expr" {
					last = &prefix[len(prefix)-1]
					prefix = prefix[:len(prefix)-1]
				}
				if len(prefix) > 0 {
					g.block(prefix, nil)
				}
				if last != nil {
					recovered := g.tupleValues(last.value)
					for i := range slots {
						if i < len(recovered) {
							g.emit(irOne("=", values[i], recovered[i]))
						}
					}
				}
			})
			restore()
		} else {
			handler = []irStmt{irPropagate{err: irIdent(errName)}}
		}
		g.emit(irIf{
			cond: irBinary{op: "!=", x: irIdent(errName), y: irLit{"nil"}},
			body: handler,
		})
	}
	return values
}

func (g *lowerer) tupleCallExpr(e *expr) (irExpr, string) {
	if e.call == nil {
		fail(e.pos, "missing call resolution")
	}
	targetPkg := ""
	switch e.call.kind {
	case callGoFunc, callGoMethod, callGoValue:
		return g.prepareCall(e, g.goCallee(e), ""), ""
	case callGofaFree:
		f := e.target
		name := e.atom
		if e.base != nil {
			name = e.base.atom + "." + name
			if g.isPackage(e) && g.local[e.base.atom] {
				targetPkg = e.base.atom
			}
		}
		copy := *e
		copy.atom = name
		sig := g.resolve(&copy)
		if f != nil && f.owner == "" && len(f.generic) > 0 {
			var concrete []string
			for _, tp := range f.generic {
				concrete = append(concrete, e.instance[tp.name].String())
			}
			if sig.callee != nil {
				sig.callee = irTypeApply{base: sig.callee, args: concrete}
			}
		}
		return g.prepareCall(e, sig.callee, targetPkg), targetPkg
	case callGofaMethod:
		receiver := g.eval(e.base)
		f := e.target
		targetPkg = g.foreignPackageAlias(receiver.typ)
		if !f.explicit {
			g.generate(f)
		}
		return g.prepareCall(e, irSel(receiver.code, f.goName()), targetPkg), targetPkg
	default:
		fail(e.pos, "tuple calls require destructuring")
	}
	return nil, ""
}

func (g *lowerer) destructureRecord(s statement) {
	plan := s.recordPlan
	if plan == nil {
		fail(s.pos, "missing record destructuring plan")
	}
	v := g.eval(s.value)
	temp := g.temp()
	g.emit(irOne(":=", irIdent(temp), v.code))
	used := false
	for i, name := range s.names {
		if name == "_" {
			continue
		}
		f := plan.fields[i]
		typ := plan.binding.apply(f.typ)
		item := value{irSel(irIdent(temp), f.goName()), typ}
		if strings.Contains(plan.rec.name, ".") && f.typ.HasOptional() {
			item = g.convertFromForeign(item, f.typ)
		}
		g.emit(irOne(":=", irIdent(name), item.code))
		g.bind(name, typ, s.mutable)
		used = true
	}
	if !used {
		g.emit(irOne("=", irIdent("_"), irIdent(temp)))
	}
}

// A mut parameter is a pointer in Go. Capture its result in a fresh
// name, then write through the pointer after all RHS values are evaluated.
func (g *lowerer) bindResults(s statement, types []Type, values []irExpr) {
	lhs := make([]irExpr, len(s.names))
	var refs, temps []irExpr
	op := "="
	for i, name := range s.names {
		lhs[i] = irIdent(name)
		if name == "_" {
			continue
		}
		if s.reused != nil && s.reused[i] {
			if g.ref[name] {
				refs = append(refs, irUnary{op: "*", x: lhs[i], paren: true})
				lhs[i] = irIdent(g.temp())
				temps = append(temps, lhs[i])
			}
			continue
		}
		op = ":="
		g.bind(name, types[i], s.mutable)
	}
	g.emit(irAssign(op, lhs, values))
	if len(refs) > 0 {
		g.emit(irAssign("=", refs, temps))
	}
}

func (g *lowerer) destructure(s statement) {
	e := s.value
	if e.typ.kind == kindTuple {
		var values []irExpr
		if e.call != nil && e.call.goSig != nil && len(e.call.tupleModes) == 0 && !e.call.throws {
			// Go can bind all results directly when there is no error slot.
			values = []irExpr{g.prepareCall(e, g.goCallee(e), "")}
		} else {
			values = g.tupleValues(e)
		}
		g.bindResults(s, e.typ.args, values)
		return
	}
	if e.base != nil && e.atom == "getEntry" && e.handler == "" && len(e.args) == 1 && len(s.names) == 2 {
		v := g.eval(e.base)
		k, t, ok := v.typ.MapKeyVal()
		if !ok {
			fail(e.pos, "getEntry requires Map")
		}
		o := operands{g: g}
		o.add(v.code)
		o.add(g.expected(e.args[0], k).code)
		g.bindResults(s, []Type{t, typeBasic("bool")}, []irExpr{irIndex{x: o.values[0], index: o.values[1]}})
		return
	}
	fail(s.pos, "expected multi-result call")
}
