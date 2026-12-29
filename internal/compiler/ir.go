package compiler

import (
	"fmt"
	"strings"
	"text/scanner"
)

// The IR is a small, typed, Go-oriented representation produced by the
// lowering pass. Lowering owns language semantics such as optional value
// construction and coalescing, error propagation, loops and match expansion.
// The Go backend only renders IR nodes; it does not consult Gofa syntax or
// infer expression types.
type irExpr interface {
	irExprNode()
}

type irName struct{ name string }

func (irName) irExprNode() {}

type irLit struct{ text string }

func (irLit) irExprNode() {}

type irSelector struct {
	x    irExpr
	name string
}

func (irSelector) irExprNode() {}

type irIndex struct {
	x     irExpr
	index irExpr
}

func (irIndex) irExprNode() {}

type irSlice struct {
	x         irExpr
	low, high irExpr
}

func (irSlice) irExprNode() {}

type irCall struct {
	callee   irExpr
	args     []irExpr
	ellipsis bool
}

func (irCall) irExprNode() {}

type irCallName struct {
	name     string
	args     []irExpr
	ellipsis bool
}

func (irCallName) irExprNode() {}

type irUnary struct {
	op    string
	x     irExpr
	paren bool
}

func (irUnary) irExprNode() {}

type irBinary struct {
	op   string
	x, y irExpr
	// bare is used by lowered control-flow conditions, which historically had
	// no extra parentheses or padding in the generated source.
	bare bool
}

func (irBinary) irExprNode() {}

// irConcat renders a parenthesized addition chain without redundant inner
// parentheses, matching string interpolation lowering.
type irConcat struct{ parts []irExpr }

func (irConcat) irExprNode() {}

type irParen struct{ x irExpr }

func (irParen) irExprNode() {}

type irComposite struct {
	typ    string
	fields []irField
}

func (irComposite) irExprNode() {}

type irField struct {
	key   string
	value irExpr
}

type irTypeApply struct {
	base irExpr
	args []string
}

func (irTypeApply) irExprNode() {}

type irParam struct {
	name, typ string
}

type irFuncLit struct {
	params []irParam
	result string
	body   []irStmt
}

func (irFuncLit) irExprNode() {}

type irStmt interface {
	irStmtNode()
}

// irMark carries a Gofa source position as a Go //line directive for the
// generated type check. It is stripped before emit output.
type irMark struct{ pos scanner.Position }

func (irMark) irStmtNode() {}

type irVar struct {
	name, typ string
	init      irExpr
}

func (irVar) irStmtNode() {}

type irSimple struct {
	lhs []irExpr
	op  string
	rhs []irExpr
}

func (irSimple) irStmtNode() {}

type irExprStmt struct{ x irExpr }

func (irExprStmt) irStmtNode() {}

type irIf struct {
	init  *irSimple
	cond  irExpr
	body  []irStmt
	other []irStmt
	// hasElse distinguishes an absent else from an empty else block.
	hasElse bool
}

func (irIf) irStmtNode() {}

type irFor struct {
	init     *irSimple
	cond     irExpr
	post     *irSimple
	postfix  string
	postExpr irExpr
	rangeLHS []string
	rangeX   irExpr
	body     []irStmt
}

func (irFor) irStmtNode() {}

type irReturn struct{ values []irExpr }

func (irReturn) irStmtNode() {}

type irBlock struct{ body []irStmt }

func (irBlock) irStmtNode() {}

type irBranch struct{ kind string }

func (irBranch) irStmtNode() {}

// irPropagate returns the current error to the caller. The backend supplies
// the zero value for the function's result when it has one.
type irPropagate struct{ err irExpr }

func (irPropagate) irStmtNode() {}

type irGo struct{ call irExpr }

func (irGo) irStmtNode() {}

type irDefer struct{ call irExpr }

func (irDefer) irStmtNode() {}

type irDeferFunc struct{ body []irStmt }

func (irDeferFunc) irStmtNode() {}

type irSend struct {
	ch, val irExpr
}

func (irSend) irStmtNode() {}

type irClause struct {
	exprs       []irExpr
	defaultCase bool
	body        []irStmt
}

type irSwitch struct {
	tag     irExpr
	clauses []irClause
}

func (irSwitch) irStmtNode() {}

type irSelectClause struct {
	kind        string // default, send, receive
	ch          irExpr
	sendVal     irExpr
	lhs         []irExpr
	recvNoValue bool
	body        []irStmt
}

type irSelect struct{ clauses []irSelectClause }

func (irSelect) irStmtNode() {}

// renderIRBody writes a list of IR statements as Go source with one tab per
// indentation level.
func renderIRBody(b *strings.Builder, stmts []irStmt, indent string, f *function) {
	for _, s := range stmts {
		renderIRStmt(b, s, indent, f)
	}
}

func renderIRExpr(e irExpr) string {
	if e == nil {
		return ""
	}
	var b strings.Builder
	writeIRExpr(&b, e)
	return b.String()
}

func writeIRExpr(b *strings.Builder, e irExpr) {
	switch x := e.(type) {
	case irName:
		b.WriteString(x.name)
	case irLit:
		b.WriteString(x.text)
	case irSelector:
		writeIRExpr(b, x.x)
		b.WriteByte('.')
		b.WriteString(x.name)
	case irIndex:
		writeIRExpr(b, x.x)
		b.WriteByte('[')
		writeIRExpr(b, x.index)
		b.WriteByte(']')
	case irSlice:
		writeIRExpr(b, x.x)
		b.WriteByte('[')
		if x.low != nil {
			writeIRExpr(b, x.low)
		}
		b.WriteByte(':')
		if x.high != nil {
			writeIRExpr(b, x.high)
		}
		b.WriteByte(']')
	case irCall:
		writeIRExpr(b, x.callee)
		b.WriteByte('(')
		for i, a := range x.args {
			if i > 0 {
				b.WriteByte(',')
			}
			writeIRExpr(b, a)
		}
		if x.ellipsis {
			b.WriteString("...")
		}
		b.WriteByte(')')
	case irCallName:
		b.WriteString(x.name)
		b.WriteByte('(')
		for i, a := range x.args {
			if i > 0 {
				b.WriteByte(',')
			}
			writeIRExpr(b, a)
		}
		if x.ellipsis {
			b.WriteString("...")
		}
		b.WriteByte(')')
	case irUnary:
		if x.paren {
			b.WriteByte('(')
		}
		b.WriteString(x.op)
		writeIRExpr(b, x.x)
		if x.paren {
			b.WriteByte(')')
		}
	case irBinary:
		if x.bare {
			writeIRExpr(b, x.x)
			b.WriteString(x.op)
			writeIRExpr(b, x.y)
			return
		}
		b.WriteByte('(')
		writeIRExpr(b, x.x)
		b.WriteByte(' ')
		b.WriteString(x.op)
		b.WriteByte(' ')
		writeIRExpr(b, x.y)
		b.WriteByte(')')
	case irConcat:
		b.WriteByte('(')
		for i, p := range x.parts {
			if i > 0 {
				b.WriteString(" + ")
			}
			writeIRExpr(b, p)
		}
		b.WriteByte(')')
	case irParen:
		b.WriteByte('(')
		writeIRExpr(b, x.x)
		b.WriteByte(')')
	case irComposite:
		b.WriteString(x.typ)
		b.WriteByte('{')
		for i, f := range x.fields {
			if i > 0 {
				b.WriteByte(',')
			}
			if f.key != "" {
				b.WriteString(f.key)
				b.WriteByte(':')
			}
			writeIRExpr(b, f.value)
		}
		b.WriteByte('}')
	case irTypeApply:
		writeIRExpr(b, x.base)
		b.WriteByte('[')
		b.WriteString(strings.Join(x.args, ","))
		b.WriteByte(']')
	case irFuncLit:
		b.WriteString("func(")
		for i, p := range x.params {
			if i > 0 {
				b.WriteByte(',')
			}
			if p.name != "" {
				b.WriteString(p.name)
				b.WriteByte(' ')
			}
			b.WriteString(p.typ)
		}
		b.WriteByte(')')
		if x.result != "" {
			b.WriteByte(' ')
			b.WriteString(x.result)
		}
		b.WriteString(" {\n")
		renderIRBody(b, x.body, "", nil)
		b.WriteString("}")
	default:
		panic(fmt.Sprintf("unknown IR expression %T", e))
	}
}

func renderIRStmt(b *strings.Builder, s irStmt, indent string, f *function) {
	switch x := s.(type) {
	case *irSimple:
		renderIRStmt(b, *x, indent, f)
	case irMark:
		fmt.Fprintf(b, "//line %s:%d:%d\n", x.pos.Filename, x.pos.Line, x.pos.Column)
	case irVar:
		b.WriteString(indent)
		if x.init == nil {
			fmt.Fprintf(b, "var %s %s\n", x.name, x.typ)
		} else {
			fmt.Fprintf(b, "var %s %s = %s\n", x.name, x.typ, renderIRExpr(x.init))
		}
	case irSimple:
		b.WriteString(indent)
		for i, l := range x.lhs {
			if i > 0 {
				b.WriteByte(',')
			}
			writeIRExpr(b, l)
		}
		fmt.Fprintf(b, " %s ", x.op)
		for i, r := range x.rhs {
			if i > 0 {
				b.WriteByte(',')
			}
			writeIRExpr(b, r)
		}
		b.WriteByte('\n')
	case irExprStmt:
		b.WriteString(indent)
		b.WriteString(renderIRExpr(x.x))
		b.WriteByte('\n')
	case irIf:
		b.WriteString(indent)
		b.WriteString("if ")
		if x.init != nil {
			var head strings.Builder
			renderIRStmt(&head, *x.init, "", f)
			b.WriteString(strings.TrimSpace(head.String()))
			b.WriteString("; ")
		}
		b.WriteString(renderIRExpr(x.cond))
		b.WriteString(" {\n")
		renderIRBody(b, x.body, indent+"\t", f)
		b.WriteString(indent)
		if x.hasElse {
			b.WriteString("} else {\n")
			renderIRBody(b, x.other, indent+"\t", f)
			b.WriteString(indent)
		}
		b.WriteString("}\n")
	case irFor:
		b.WriteString(indent)
		b.WriteString("for ")
		switch {
		case x.rangeX != nil:
			b.WriteString(strings.Join(x.rangeLHS, ","))
			b.WriteString(" := range ")
			b.WriteString(renderIRExpr(x.rangeX))
		case x.init == nil && x.cond == nil && x.post == nil && x.postfix == "" && x.postExpr == nil:
		default:
			if x.init != nil {
				var head strings.Builder
				renderIRStmt(&head, *x.init, "", f)
				b.WriteString(strings.TrimSpace(head.String()))
			}
			b.WriteString("; ")
			if x.cond != nil {
				b.WriteString(renderIRExpr(x.cond))
			}
			b.WriteString("; ")
			switch {
			case x.post != nil:
				var head strings.Builder
				renderIRStmt(&head, *x.post, "", f)
				b.WriteString(strings.TrimSpace(head.String()))
			case x.postfix != "":
				b.WriteString(renderIRExpr(x.postExpr))
				b.WriteString(x.postfix)
			}
		}
		b.WriteString(" {\n")
		renderIRBody(b, x.body, indent+"\t", f)
		b.WriteString(indent)
		b.WriteString("}\n")
	case irReturn:
		b.WriteString(indent)
		b.WriteString("return")
		for i, v := range x.values {
			if i == 0 {
				b.WriteByte(' ')
			} else {
				b.WriteByte(',')
			}
			writeIRExpr(b, v)
		}
		b.WriteByte('\n')
	case irBlock:
		b.WriteString(indent)
		b.WriteString("{\n")
		renderIRBody(b, x.body, indent+"\t", f)
		b.WriteString(indent)
		b.WriteString("}\n")
	case irBranch:
		b.WriteString(indent)
		b.WriteString(x.kind)
		b.WriteByte('\n')
	case irPropagate:
		if f != nil && !f.result.IsZero() && f.result.kind == kindTuple {
			for i, elem := range f.result.args {
				b.WriteString(indent)
				fmt.Fprintf(b, "var __gofaZero%d %s\n", i, elem.String())
			}
			b.WriteString(indent)
			b.WriteString("return ")
			for i := range f.result.args {
				fmt.Fprintf(b, "__gofaZero%d,", i)
			}
			writeIRExpr(b, x.err)
			b.WriteByte('\n')
			return
		}
		if f != nil && !f.result.IsZero() {
			b.WriteString(indent)
			fmt.Fprintf(b, "var __gofaZero %s\n", f.result.String())
			b.WriteString(indent)
			b.WriteString("return __gofaZero,")
			writeIRExpr(b, x.err)
			b.WriteByte('\n')
			return
		}
		b.WriteString(indent)
		b.WriteString("return ")
		writeIRExpr(b, x.err)
		b.WriteByte('\n')
	case irGo:
		b.WriteString(indent)
		b.WriteString("go ")
		b.WriteString(renderIRExpr(x.call))
		b.WriteByte('\n')
	case irDefer:
		b.WriteString(indent)
		b.WriteString("defer ")
		b.WriteString(renderIRExpr(x.call))
		b.WriteByte('\n')
	case irDeferFunc:
		b.WriteString(indent)
		b.WriteString("defer func(){\n")
		renderIRBody(b, x.body, indent+"\t", f)
		b.WriteString(indent)
		b.WriteString("}()\n")
	case irSend:
		b.WriteString(indent)
		writeIRExpr(b, x.ch)
		b.WriteString(" <- ")
		writeIRExpr(b, x.val)
		b.WriteByte('\n')
	case irSwitch:
		b.WriteString(indent)
		b.WriteString("switch")
		if x.tag != nil {
			b.WriteByte(' ')
			b.WriteString(renderIRExpr(x.tag))
		}
		b.WriteString(" {\n")
		for _, c := range x.clauses {
			b.WriteString(indent)
			if c.defaultCase {
				b.WriteString("default:\n")
			} else {
				b.WriteString("case ")
				for i, e := range c.exprs {
					if i > 0 {
						b.WriteString(", ")
					}
					writeIRExpr(b, e)
				}
				b.WriteString(":\n")
			}
			renderIRBody(b, c.body, indent+"\t", f)
		}
		b.WriteString(indent)
		b.WriteString("}\n")
	case irSelect:
		b.WriteString(indent)
		b.WriteString("select {\n")
		for _, c := range x.clauses {
			b.WriteString(indent)
			switch c.kind {
			case "default":
				b.WriteString("default:\n")
			case "send":
				b.WriteString("case ")
				writeIRExpr(b, c.ch)
				b.WriteString(" <- ")
				writeIRExpr(b, c.sendVal)
				b.WriteString(":\n")
			case "receive":
				b.WriteString("case ")
				if !c.recvNoValue {
					for i, l := range c.lhs {
						if i > 0 {
							b.WriteByte(',')
						}
						writeIRExpr(b, l)
					}
					b.WriteString(" := ")
				}
				b.WriteString("<-")
				writeIRExpr(b, c.ch)
				b.WriteString(":\n")
			}
			renderIRBody(b, c.body, indent+"\t", f)
		}
		b.WriteString(indent)
		b.WriteString("}\n")
	default:
		panic(fmt.Sprintf("unknown IR statement %T", s))
	}
}
