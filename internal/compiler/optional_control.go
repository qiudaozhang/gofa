package compiler

// Keep the bindings inside the successful branch and evaluate each guard
// only when the previous ones succeeded. The else block has its own scope.
func (g *lowerer) guardChain(s statement) bool {
	restore := g.scope()
	ok := irIdent(g.temp())
	g.emit(irOne(":=", ok, irLit{"true"}))
	var checks, bindings []irStmt
	guards := append([]statement{s}, s.guards...)
	for _, guard := range guards {
		var slot irExpr
		if guard.name != "" {
			elem, _ := guard.value.typ.OptionalElem()
			name := g.temp()
			slot = irIdent(name)
			g.emit(irVar{name: name, typ: elem.String()})
		}
		steps := g.collect(func() {
			v := g.eval(guard.value)
			if guard.name == "" {
				g.emit(irOne("=", ok, v.code))
				return
			}
			tmp := irIdent(g.temp())
			g.emit(irOne(":=", tmp, v.code))
			g.emit(irOne("=", ok, irSel(tmp, "ok")))
			g.emit(irOne("=", slot, irSel(tmp, "item")))
		})
		checks = append(checks, irIf{cond: ok, body: steps})
		if guard.name != "" {
			elem, _ := guard.value.typ.OptionalElem()
			g.bind(guard.name, elem, false)
			id := irIdent(guard.name)
			checks = append(checks, irOne(":=", id, slot), irOne("=", irIdent("_"), id))
			bindings = append(bindings, irOne(":=", id, slot), irOne("=", irIdent("_"), id))
		}
	}
	g.emit(irBlock{body: checks})
	var yesEnds, noEnds bool
	yes := g.collect(func() {
		for _, b := range bindings {
			g.emit(b)
		}
		yesEnds = g.block(s.body, nil)
	})
	restore()
	var no []irStmt
	if s.other != nil {
		no = g.collect(func() { noEnds = g.block(s.other, nil) })
	}
	g.emit(irIf{cond: ok, body: yes, other: no, hasElse: s.other != nil})
	return yesEnds && noEnds
}

// Capture the receiver once. Argument evaluation, propagation and recovery
// are all inside the present branch.
func (g *lowerer) optionalMethod(e *expr, statement, discard bool) value {
	receiver := g.eval(e.base)
	tmp := irIdent(g.temp())
	g.emit(irOne(":=", tmp, receiver.code))
	var result value
	if !statement {
		name := g.temp()
		g.emit(irVar{name: name, typ: e.typ.String()})
		result = value{irIdent(name), e.typ}
	}
	body := g.collect(func() {
		defer g.scope()()
		elem, _ := receiver.typ.OptionalElem()
		name := g.temp()
		g.bind(name, elem, false)
		g.emit(irOne(":=", irIdent(name), irSel(tmp, "item")))
		call := *e
		call.safe = false
		call.base = &expr{atom: name, typ: elem, pos: e.base.pos}
		call.typ = e.call.result
		v := g.call(&call, statement, discard)
		if statement {
			return
		}
		if !v.typ.IsOptional() {
			v.code = irComposite{typ: e.typ.String(), fields: []irField{{key: "item", value: v.code}, {key: "ok", value: irLit{"true"}}}}
		}
		g.emit(irOne("=", result.code, v.code))
	})
	g.emit(irIf{cond: irSel(tmp, "ok"), body: body})
	return result
}
