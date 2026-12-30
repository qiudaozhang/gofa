package compiler

// irPass rewrites a function bottom-up. Visit nested blocks, including
// closures and deferred cleanups, before transforming their parent.
type irPass struct {
	expression func(irExpr) irExpr
	block      func([]irStmt) []irStmt
}

func (p irPass) expressions(xs []irExpr) {
	for i := range xs {
		xs[i] = p.expr(xs[i])
	}
}

func (p irPass) expr(e irExpr) irExpr {
	switch x := e.(type) {
	case nil:
		return nil
	case irName, irLit:
	case irSelector:
		x.x = p.expr(x.x)
		e = x
	case irIndex:
		x.x, x.index = p.expr(x.x), p.expr(x.index)
		e = x
	case irSlice:
		x.x, x.low, x.high = p.expr(x.x), p.expr(x.low), p.expr(x.high)
		e = x
	case irCall:
		x.callee = p.expr(x.callee)
		p.expressions(x.args)
		e = x
	case irCallName:
		p.expressions(x.args)
	case irUnary:
		x.x = p.expr(x.x)
		e = x
	case irBinary:
		x.x, x.y = p.expr(x.x), p.expr(x.y)
		e = x
	case irConcat:
		p.expressions(x.parts)
	case irFormat:
		x.x = p.expr(x.x)
		e = x
	case irParen:
		x.x = p.expr(x.x)
		e = x
	case irComposite:
		for i := range x.fields {
			f := &x.fields[i]
			f.mapKey, f.value = p.expr(f.mapKey), p.expr(f.value)
		}
	case irTypeApply:
		x.base = p.expr(x.base)
		e = x
	case irFuncLit:
		x.body = p.run(x.body)
		e = x
	default:
		panic("unknown IR expression")
	}
	if p.expression != nil {
		return p.expression(e)
	}
	return e
}

func (p irPass) simple(s *irSimple) {
	if s != nil {
		p.expressions(s.lhs)
		p.expressions(s.rhs)
	}
}

func (p irPass) run(body []irStmt) []irStmt {
	for i, st := range body {
		switch x := st.(type) {
		case irMark, irBranch:
		case *irSimple:
			p.simple(x)
		case irSimple:
			p.simple(&x)
		case irVar:
			x.init = p.expr(x.init)
			body[i] = x
		case irExprStmt:
			x.x = p.expr(x.x)
			body[i] = x
		case irIf:
			p.simple(x.init)
			x.cond = p.expr(x.cond)
			x.body, x.other = p.run(x.body), p.run(x.other)
			body[i] = x
		case irFor:
			p.simple(x.init)
			p.simple(x.post)
			x.cond, x.postExpr, x.rangeX = p.expr(x.cond), p.expr(x.postExpr), p.expr(x.rangeX)
			x.body = p.run(x.body)
			body[i] = x
		case irReturn:
			p.expressions(x.values)
		case irBlock:
			x.body = p.run(x.body)
			body[i] = x
		case irPropagate:
			x.err = p.expr(x.err)
			body[i] = x
		case irGo:
			x.call = p.expr(x.call)
			body[i] = x
		case irDefer:
			x.call = p.expr(x.call)
			body[i] = x
		case irDeferFunc:
			x.body = p.run(x.body)
			body[i] = x
		case irSend:
			x.ch, x.val = p.expr(x.ch), p.expr(x.val)
			body[i] = x
		case irSelect:
			for j := range x.clauses {
				c := &x.clauses[j]
				c.ch, c.sendVal = p.expr(c.ch), p.expr(c.sendVal)
				p.expressions(c.lhs)
				c.body = p.run(c.body)
			}
		default:
			panic("unknown IR statement")
		}
	}
	if p.block != nil {
		return p.block(body)
	}
	return body
}
