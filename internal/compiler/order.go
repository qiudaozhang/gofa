package compiler

import (
	"go/types"
	"slices"
	"strings"
)

// An operand can consist of statements (e.g. a call) and a remaining Go
// expression (e.g. reading x). Before a later operand emits statements,
// evaluate pending reads at their original position. Keep pure expressions
// inline when there are no intervening statements.
type operands struct {
	g            *lowerer
	values       []irExpr
	pending, end int
}

func (o *operands) add(x irExpr) {
	g := o.g
	body := *g.body
	if o.pending < len(o.values) && len(body) > o.end {
		later := slices.Clone(body[o.end:])
		*g.body = body[:o.end]
		for i := o.pending; i < len(o.values); i++ {
			o.values[i] = g.snapshot(o.values[i])
		}
		*g.body = append(*g.body, later...)
		o.pending = len(o.values)
	}
	o.values = append(o.values, x)
	o.end = len(*g.body)
}

func (g *lowerer) snapshot(x irExpr) irExpr {
	if g.stable(x) {
		return x
	}
	t := g.temp()
	g.emit(irOne(":=", irIdent(t), x))
	return irIdent(t)
}

// Save the location, not a copy of the value. Map elements cannot be
// addressed, so retain the container and key separately. A field such as
// xs[i].n must keep the address computed with the original i.
func (o *operands) destination(x irExpr) func() irExpr {
	switch v := x.(type) {
	case irIndex:
		o.add(v.x)
		o.add(v.index)
		return func() irExpr { return irIndex{x: o.values[0], index: o.values[1]} }
	case irSelector:
		o.add(irUnary{op: "&", x: x})
		return func() irExpr {
			if o.pending == 0 {
				return x
			}
			return irUnary{op: "*", x: o.values[0], paren: true}
		}
	default:
		return func() irExpr { return x }
	}
}

// In particular, do not default untyped constants or nil through := .
func (g *lowerer) stable(x irExpr) bool {
	switch v := x.(type) {
	case irLit:
		return true
	case irName:
		return strings.HasPrefix(v.name, "__gofa")
	case irSelector:
		if name, ok := v.x.(irName); ok && g.vars[name.name].IsZero() {
			if pkg := g.packages[name.name]; pkg != nil {
				_, constant := pkg.Scope().Lookup(v.name).(*types.Const)
				return constant
			}
		}
	case irUnary:
		return v.op != "*" && v.op != "&" && v.op != "<-" && g.stable(v.x)
	case irBinary:
		return g.stable(v.x) && g.stable(v.y) && v.op != "/" && v.op != "%"
	}
	return false
}

func (g *lowerer) evalArgs(args []*expr) []irExpr {
	o := operands{g: g}
	for _, a := range args {
		o.add(g.eval(a).code)
	}
	return o.values
}
