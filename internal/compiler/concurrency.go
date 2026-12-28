package compiler

import (
	"fmt"
	"strings"
)

var channelType = map[string]chanDir{"Channel": chanBoth, "Send": chanSend, "Recv": chanRecv}

func (g *generator) channel(e *expr) value {
	if len(e.types) != 1 || len(e.args) > 1 || e.async || e.deferred || e.attempt {
		fail(e.pos, "expected channel<T>(capacity)")
	}
	capacity := "0"
	if len(e.args) == 1 {
		capacity = g.eval(e.args[0]).code
	}
	typ := typeChan(chanBoth, e.types[0])
	temp := g.temp()
	g.line("%s := make(%s,%s)", temp, typ, capacity)
	return value{temp, typ}
}
func (g *generator) rangeLoop(s statement) {
	if len(s.names) != 1 || s.mutable {
		fail(s.pos, "range requires one immutable binding")
	}
	defer g.scope()()
	start, end, idx, done := g.temp(), g.temp(), g.temp(), g.temp()
	g.line("%s := %s", start, g.eval(s.value).code)
	g.line("%s := %s", end, g.eval(s.target).code)
	if s.op == "=" {
		// Remember the final iteration so overflow at MaxInt cannot restart the loop.
		g.line("for %s,%s := %s,false; !%s && %s<=%s; %s,%s = %s+1,%s==%s {", idx, done, start, done, idx, end, idx, done, idx, idx, end)
	} else {
		g.line("for %s:=%s; %s<%s; %s++ {", idx, start, idx, end, idx)
	}
	name := s.names[0]
	g.line("%s := %s\n_ = %s", name, idx, name)
	g.bind(name, typeBasic("int"), false)
	g.loops++
	g.block(s.body, nil)
	g.loops--
	g.line("}")
}
func (g *generator) send(s statement) (string, string) {
	ch := g.eval(s.target)
	dir, elem, ok := ch.typ.ChanInfo()
	if !ok || dir == chanRecv {
		fail(s.pos, "send requires a writable channel")
	}
	tmp := g.temp()
	g.line("%s := %s", tmp, ch.code)
	rhs := g.expected(s.value, elem)
	return tmp, rhs.code
}
func (g *generator) receive(s statement) (string, Type) {
	ch := g.eval(s.value)
	dir, elem, ok := ch.typ.ChanInfo()
	if !ok || dir == chanSend {
		fail(s.pos, "receive requires a readable channel")
	}
	if len(s.names) == 0 {
		return "<-" + ch.code, elem
	}
	if len(s.names) != 2 {
		fail(s.pos, "receive requires (value, ok)")
	}
	return strings.Join(s.names, ",") + " := <-" + ch.code, elem
}
func (g *generator) bindReceive(s statement, elem Type) {
	if len(s.names) == 0 {
		return
	}
	g.bind(s.names[0], elem, s.mutable)
	g.bind(s.names[1], typeBasic("bool"), s.mutable)
}
func (g *generator) concurrent(s statement) {
	switch s.kind {
	case "loop":
		g.line("for {")
		g.loops++
		g.block(s.body, nil)
		g.loops--
		g.line("}")
	case "send":
		ch, v := g.send(s)
		g.line("%s <- %s", ch, v)
	case "receive":
		code, typ := g.receive(s)
		g.line("%s", code)
		g.bindReceive(s, typ)
	case "select":
		// Materialize channel and send expressions once in source order. Only the
		// chosen arm introduces bindings and executes its body.
		heads := make([]string, len(s.body))
		types := make([]Type, len(s.body))
		for i, arm := range s.body {
			switch arm.kind {
			case "default":
				heads[i] = "default"
			case "send":
				ch, v := g.send(arm)
				t := g.temp()
				g.line("%s := %s", t, v)
				heads[i] = "case " + ch + " <- " + t
			case "receive":
				ch := g.eval(arm.value)
				dir, elem, ok := ch.typ.ChanInfo()
				if !ok || dir == chanSend {
					fail(arm.pos, "receive requires a readable channel")
				}
				types[i] = elem
				t := g.temp()
				g.line("%s := %s", t, ch.code)
				lhs := ""
				if len(arm.names) > 0 {
					lhs = strings.Join(arm.names, ",") + " := "
				}
				heads[i] = fmt.Sprintf("case %s<-%s", lhs, t)
			}
		}
		g.line("select {")
		for i, arm := range s.body {
			g.line("%s:", heads[i])
			restore := g.scope()
			if arm.kind == "receive" {
				g.bindReceive(arm, types[i])
			}
			g.block(arm.body, nil)
			restore()
		}
		g.line("}")
	}
}
