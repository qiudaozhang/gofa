package compiler

var channelType = map[string]chanDir{"Channel": chanBoth, "Send": chanSend, "Recv": chanRecv}

func (g *lowerer) channel(e *expr) value {
	if e.call == nil || e.call.kind != callChannel {
		fail(e.pos, "expected channel<T>(capacity)")
	}
	capacity := irExpr(irLit{"0"})
	if len(e.args) == 1 {
		capacity = g.callArgValue(e, 0).code
	}
	typ := typeChan(chanBoth, e.types[0])
	temp := g.temp()
	g.emit(irOne(":=", irIdent(temp), irCallNamed("make", irName{typ.String()}, capacity)))
	return value{irIdent(temp), typ}
}

func (g *lowerer) conditionLoop(s statement) {
	defer g.scope()()
	var body []irStmt
	body = g.collect(func() {
		cond := g.eval(s.value)
		g.emit(irIf{cond: irNot(cond.code), body: []irStmt{irBranch{kind: "break"}}})
		g.loops++
		g.block(s.body, nil)
		g.loops--
	})
	g.emit(irFor{body: body})
}

func (g *lowerer) rangeLoop(s statement) {
	if len(s.names) != 1 || s.mutable {
		fail(s.pos, "range requires one immutable binding")
	}
	defer g.scope()()
	start, end, idx, done := g.temp(), g.temp(), g.temp(), g.temp()
	startValue := g.eval(s.value).code
	g.emit(irOne(":=", irIdent(start), startValue))
	endValue := g.eval(s.target).code
	g.emit(irOne(":=", irIdent(end), endValue))
	name := s.names[0]
	g.bind(name, typeBasic("int"), false)
	var body []irStmt
	body = g.collect(func() {
		g.emit(irOne(":=", irIdent(name), irIdent(idx)))
		g.emit(irOne("=", irIdent("_"), irIdent(name)))
		g.loops++
		g.block(s.body, nil)
		g.loops--
	})
	if s.op == "=" {
		// Remember the final iteration so overflow at MaxInt cannot restart the loop.
		init := irAssign(":=", []irExpr{irIdent(idx), irIdent(done)}, []irExpr{irIdent(start), irLit{"false"}})
		cond := irBinary{op: "&&", x: irNot(irIdent(done)), y: irBinary{op: "<=", x: irIdent(idx), y: irIdent(end), bare: true}, bare: true}
		post := irAssign("=", []irExpr{irIdent(idx), irIdent(done)}, []irExpr{
			irBinary{op: "+", x: irIdent(idx), y: irLit{"1"}, bare: true},
			irBinary{op: "==", x: irIdent(idx), y: irIdent(end), bare: true},
		})
		g.emit(irFor{init: init, cond: cond, post: post, body: body})
	} else {
		init := irOne(":=", irIdent(idx), irIdent(start))
		cond := irBinary{op: "<", x: irIdent(idx), y: irIdent(end), bare: true}
		g.emit(irFor{init: init, cond: cond, postfix: "++", postExpr: irIdent(idx), body: body})
	}
}
func (g *lowerer) send(s statement) (irExpr, irExpr) {
	ch := g.eval(s.target)
	dir, elem, ok := ch.typ.ChanInfo()
	if !ok || dir == chanRecv {
		fail(s.pos, "send requires a writable channel")
	}
	tmp := g.temp()
	g.emit(irOne(":=", irIdent(tmp), ch.code))
	rhs := g.expected(s.value, elem)
	return irIdent(tmp), rhs.code
}
func (g *lowerer) receiveExpr(s statement) (irExpr, Type) {
	ch := g.eval(s.value)
	dir, elem, ok := ch.typ.ChanInfo()
	if !ok || dir == chanSend {
		fail(s.pos, "receive requires a readable channel")
	}
	if len(s.names) != 0 && len(s.names) != 2 && !(s.op == ":=" && len(s.names) == 1) {
		fail(s.pos, "receive requires (value, ok)")
	}
	return irUnary{op: "<-", x: ch.code}, elem
}
func (g *lowerer) bindReceive(s statement, elem Type) {
	if len(s.names) == 0 {
		return
	}
	g.bind(s.names[0], elem, s.mutable)
	if len(s.names) == 2 {
		g.bind(s.names[1], typeBasic("bool"), s.mutable)
	}
}
func (g *lowerer) concurrent(s statement) {
	switch s.kind {
	case "loop":
		var body []irStmt
		body = g.collect(func() {
			g.loops++
			g.block(s.body, nil)
			g.loops--
		})
		g.emit(irFor{body: body})
	case "send":
		ch, v := g.send(s)
		g.emit(irSend{ch: ch, val: v})
	case "receive":
		recv, elem := g.receiveExpr(s)
		if len(s.names) == 0 {
			g.emit(irExprStmt{recv})
		} else {
			g.bindResults(s, []Type{elem, typeBasic("bool")}, []irExpr{recv})
		}
	case "select":
		// Materialize channel and send expressions once in source order. Only the
		// chosen arm introduces bindings and executes its body.
		type armInfo struct {
			clause  irSelectClause
			recvTyp Type
			arm     statement
		}
		infos := make([]armInfo, len(s.body))
		for i, arm := range s.body {
			switch arm.kind {
			case "default":
				infos[i].clause.kind = "default"
			case "send":
				ch, v := g.send(arm)
				t := g.temp()
				g.emit(irOne(":=", irIdent(t), v))
				infos[i].clause = irSelectClause{kind: "send", ch: ch, sendVal: irIdent(t)}
			case "receive":
				ch := g.eval(arm.value)
				dir, elem, ok := ch.typ.ChanInfo()
				if !ok || dir == chanSend {
					fail(arm.pos, "receive requires a readable channel")
				}
				infos[i].recvTyp = elem
				t := g.temp()
				g.emit(irOne(":=", irIdent(t), ch.code))
				var lhs []irExpr
				for _, n := range arm.names {
					lhs = append(lhs, irIdent(n))
				}
				infos[i].clause = irSelectClause{kind: "receive", ch: irIdent(t), lhs: lhs, recvNoValue: len(arm.names) == 0}
			}
			infos[i].arm = arm
		}
		clauses := make([]irSelectClause, len(s.body))
		for i, info := range infos {
			arm := info.arm
			restore := g.scope()
			if arm.kind == "receive" {
				g.bindReceive(arm, info.recvTyp)
			}
			clause := info.clause
			clause.body = g.collect(func() { g.block(arm.body, nil) })
			restore()
			clauses[i] = clause
		}
		g.emit(irSelect{clauses: clauses})
	}
}
