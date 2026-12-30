package compiler

import "strconv"

func isComparisonAtom(op string) bool {
	switch op {
	case "==", "!=", "<", "<=", ">", ">=":
		return true
	}
	return false
}

// isCompoundAssert reports whether an assertion condition has boolean
// structure that deserves per-clause failure details.
func isCompoundAssert(e *expr) bool {
	if e == nil {
		return false
	}
	if e.left != nil && (e.atom == "&&" || e.atom == "||") {
		return true
	}
	return e.left == nil && e.atom == "!" && e.right != nil
}

func assertLeafText(e *expr) string {
	if e != nil && e.text != "" {
		return e.text
	}
	if e != nil && e.atom != "" {
		return e.atom
	}
	return "condition"
}

func (g *lowerer) emitAssertion(s statement) {
	if g.f.test == "" {
		fail(s.pos, "assert outside test")
	}
	if isCompoundAssert(s.value) {
		g.emitCompoundAssertion(s)
		return
	}
	cond := g.eval(s.value)
	msg := irLit{strconv.Quote(s.pos.String() + ": assertion failed: " + s.name)}
	var failure irExpr
	// Capture both operands before comparing. Only format on failure.
	if cmp, ok := cond.code.(irBinary); ok && precedence[cmp.op] == 3 && !isNilExpr(s.value.left) && !isNilExpr(s.value.right) {
		cmp.x = g.snapshot(cmp.x)
		cmp.y = g.snapshot(cmp.y)
		cond.code = cmp
		g.imports["fmt"] = "__gofaFmt"
		format := "%s\n  left:  %#v\n  right: %#v"
		if cmp.op == "==" {
			format = "%s\n  got:  %#v\n  want: %#v"
		}
		failure = irCallNamed("__gofaFmt.Errorf", irLit{strconv.Quote(format)}, msg, cmp.x, cmp.y)
	} else {
		g.imports["errors"] = "__gofaErrors"
		failure = irCallNamed("__gofaErrors.New", msg)
	}
	ret := irReturn{values: []irExpr{failure}}
	g.emit(irIf{cond: irUnary{op: "!", x: irParen{cond.code}}, body: []irStmt{ret}})
}

func (g *lowerer) emitCompoundAssertion(s statement) {
	cond, detail := g.assertCondition(s.value)
	g.imports["errors"] = "__gofaErrors"
	prefix := s.pos.String() + ": assertion failed: " + s.name + "\n"
	failure := irCallNamed("__gofaErrors.New", irBinary{op: "+", x: irLit{strconv.Quote(prefix)}, y: detail})
	g.emit(irIf{cond: irUnary{op: "!", x: irParen{cond}}, body: []irStmt{irReturn{values: []irExpr{failure}}}})
}

// assertCondition lowers one boolean subtree and returns temporary names for
// its result and for the failure detail produced when the subtree is false.
// It preserves short-circuit evaluation and evaluates each leaf once.
func (g *lowerer) assertCondition(e *expr) (irExpr, irExpr) {
	if e == nil {
		cond := g.temp()
		g.emit(irVar{name: cond, typ: "bool", init: irLit{"false"}})
		msg := g.temp()
		g.emit(irVar{name: msg, typ: "string"})
		return irIdent(cond), irIdent(msg)
	}
	if e.left != nil && (e.atom == "&&" || e.atom == "||") {
		return g.assertLogical(e)
	}
	if e.left == nil && e.atom == "!" && e.right != nil {
		return g.assertNegation(e)
	}
	return g.assertLeaf(e)
}

func (g *lowerer) assertLogical(e *expr) (irExpr, irExpr) {
	leftCond, leftMsg := g.assertCondition(e.left)
	res := g.temp()
	msg := g.temp()
	g.emit(irVar{name: res, typ: "bool", init: leftCond})
	g.emit(irVar{name: msg, typ: "string"})

	var rightCond, rightMsg irExpr
	rightBody := g.collect(func() {
		rightCond, rightMsg = g.assertCondition(e.right)
	})
	if e.atom == "&&" {
		rightBody = append(rightBody,
			irOne("=", irIdent(res), rightCond),
			irOne("=", irIdent(msg), rightMsg),
		)
		g.emit(irIf{
			cond:    leftCond,
			body:    rightBody,
			other:   []irStmt{irOne("=", irIdent(msg), leftMsg)},
			hasElse: true,
		})
	} else {
		rightBody = append(rightBody,
			irOne("=", irIdent(res), rightCond),
			irIf{
				cond: irUnary{op: "!", x: irParen{rightCond}},
				body: []irStmt{irOne("=", irIdent(msg), irBinary{op: "+", x: irBinary{op: "+", x: leftMsg, y: irLit{"\"\\n\""}}, y: rightMsg})},
			},
		)
		g.emit(irIf{cond: irUnary{op: "!", x: irParen{leftCond}}, body: rightBody})
	}
	return irIdent(res), irIdent(msg)
}

func (g *lowerer) assertNegation(e *expr) (irExpr, irExpr) {
	child := g.eval(e.right)
	cond := g.temp()
	g.emit(irVar{name: cond, typ: "bool", init: irUnary{op: "!", x: irParen{child.code}}})
	msg := g.temp()
	g.emit(irVar{name: msg, typ: "string"})
	detail := "  failed: " + assertLeafText(e) + "\n    got:  false\n    want: true"
	g.emit(irIf{
		cond: irUnary{op: "!", x: irParen{irIdent(cond)}},
		body: []irStmt{irOne("=", irIdent(msg), irLit{strconv.Quote(detail)})},
	})
	return irIdent(cond), irIdent(msg)
}

func (g *lowerer) assertLeaf(e *expr) (irExpr, irExpr) {
	v := g.eval(e)
	msg := g.temp()
	g.emit(irVar{name: msg, typ: "string"})
	text := assertLeafText(e)
	if cmp, ok := v.code.(irBinary); ok && precedence[cmp.op] == 3 && !isNilExpr(e.left) && !isNilExpr(e.right) {
		cmp.x = g.snapshot(cmp.x)
		cmp.y = g.snapshot(cmp.y)
		cond := g.temp()
		g.emit(irVar{name: cond, typ: "bool", init: cmp})
		format := "  failed: " + text + "\n    left:  %#v\n    right: %#v"
		if cmp.op == "==" {
			format = "  failed: " + text + "\n    got:  %#v\n    want: %#v"
		}
		g.imports["fmt"] = "__gofaFmt"
		g.emit(irIf{
			cond: irUnary{op: "!", x: irParen{irIdent(cond)}},
			body: []irStmt{irOne("=", irIdent(msg), irCallNamed("__gofaFmt.Sprintf", irLit{strconv.Quote(format)}, cmp.x, cmp.y))},
		})
		return irIdent(cond), irIdent(msg)
	}
	cond := g.temp()
	g.emit(irVar{name: cond, typ: "bool", init: v.code})
	detail := "  failed: " + text + "\n    got:  false\n    want: true"
	g.emit(irIf{
		cond: irUnary{op: "!", x: irParen{irIdent(cond)}},
		body: []irStmt{irOne("=", irIdent(msg), irLit{strconv.Quote(detail)})},
	})
	return irIdent(cond), irIdent(msg)
}
