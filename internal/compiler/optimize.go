package compiler

import "strings"

// The zero configuration keeps generic formatting and append growth.
// Both optimizations run on the same IR, without consulting the source AST.
type irOptimizations struct {
	scalarFormatting  bool
	listPreallocation bool
}

func optimizeIR(body []irStmt, imports map[string]string) []irStmt {
	return irOptimizations{scalarFormatting: true, listPreallocation: true}.run(body, imports)
}

func (opts irOptimizations) run(body []irStmt, imports map[string]string) []irStmt {
	var pass irPass
	if opts.listPreallocation {
		pass.block = preallocateLists
	}
	pass.expression = func(e irExpr) irExpr {
		f, ok := e.(irFormat)
		if !ok {
			return e
		}
		if opts.scalarFormatting {
			switch {
			case f.typ.Equal(typeBasic("string")):
				return f.x
			case f.typ.Equal(typeBasic("int")):
				imports["strconv"] = "__gofaStrconv"
				return irCallNamed("__gofaStrconv.Itoa", f.x)
			case f.typ.Equal(typeBasic("bool")):
				imports["strconv"] = "__gofaStrconv"
				return irCallNamed("__gofaStrconv.FormatBool", f.x)
			}
		}
		imports["fmt"] = "__gofaFmt"
		return irCallNamed("__gofaFmt.Sprint", f.x)
	}
	return pass.run(body)
}

// Match a fresh empty slice, two evaluated bounds and an exclusive counted
// loop. Extra statements between them can expose aliases, so skip those.
func preallocateLists(body []irStmt) []irStmt {
	var prev [3]irStmt
	var out []irStmt
	from := 0
	for i, st := range body {
		if _, ok := st.(irMark); ok {
			continue
		}
		if loop, ok := st.(irFor); ok && loop.postfix == "++" {
			if hint := listCapacityHint(prev, loop); hint != nil {
				out = append(out, body[from:i]...)
				out = append(out, hint)
				from = i
			}
		}
		prev = [3]irStmt{prev[1], prev[2], st}
	}
	if out == nil {
		return body
	}
	return append(out, body[from:]...)
}

func boundName(st irStmt) (irName, bool) {
	a, ok := st.(*irSimple)
	if !ok || a.op != ":=" || len(a.lhs) != 1 || len(a.rhs) != 1 {
		return irName{}, false
	}
	n, ok := a.lhs[0].(irName)
	return n, ok && strings.HasPrefix(n.name, "__gofa")
}

func listCapacityHint(prev [3]irStmt, loop irFor) irStmt {
	list, ok := prev[0].(irVar)
	if !ok || !strings.HasPrefix(list.typ, "[]") {
		return nil
	}
	init, ok := list.init.(irComposite)
	if !ok || init.typ != list.typ || len(init.fields) != 0 {
		return nil
	}
	start, ok := boundName(prev[1])
	if !ok {
		return nil
	}
	end, ok := boundName(prev[2])
	if !ok {
		return nil
	}
	if loop.init == nil {
		return nil
	}
	idx, ok := boundName(loop.init)
	cond, isBinary := loop.cond.(irBinary)
	if !ok || loop.init.rhs[0] != start || !isBinary || cond.op != "<" || cond.x != idx || cond.y != end || loop.postExpr != idx {
		return nil
	}

	// The append destination and its first argument must be the only two
	// uses, including in bounds, nested branches, map keys and closures.
	name := irName{list.name}
	pushes := 0
	for _, st := range loop.body {
		a, ok := st.(*irSimple)
		if !ok || a.op != "=" || len(a.lhs) != 1 || a.lhs[0] != name || len(a.rhs) != 1 {
			continue
		}
		call, ok := a.rhs[0].(irCallName)
		if ok && call.name == "append" && !call.ellipsis && len(call.args) == 2 && call.args[0] == name {
			pushes++
		}
	}
	if pushes != 1 {
		return nil
	}
	uses := 0
	counter := irPass{expression: func(e irExpr) irExpr {
		if e == name {
			uses++
		}
		return e
	}, block: func(stmts []irStmt) []irStmt {
		for _, st := range stmts {
			if v, ok := st.(irVar); ok && v.name == name.name {
				uses++
			}
		}
		return stmts
	}}
	counter.run(prev[1:])
	counter.run(loop.body)
	if uses != 2 {
		return nil
	}

	// Skip huge or overflowing spans. A loop can exit on its first iteration.
	span := irBinary{op: "-", x: end, y: start, bare: true}
	positive := irBinary{op: ">", x: span, y: irLit{"0"}, bare: true}
	bounded := irBinary{op: "<=", x: span, y: irLit{"1048576"}, bare: true}
	ascending := irBinary{op: ">", x: end, y: start, bare: true}
	return irIf{
		cond: irBinary{op: "&&", x: ascending, y: irBinary{op: "&&", x: positive, y: bounded, bare: true}, bare: true},
		body: []irStmt{irOne("=", name, irCallNamed("make", irName{list.typ}, irLit{"0"}, span))},
	}
}
