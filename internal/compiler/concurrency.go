package compiler

import (
	"fmt"
	"strings"
)

var channelType = map[string]string{"Channel": "chan ", "Send": "chan<- ", "Recv": "<-chan "}

func recvType(typ string) string {
	for _, prefix := range []string{"chan ", "<-chan "} {
		if strings.HasPrefix(typ, prefix) {
			return strings.TrimPrefix(typ, prefix)
		}
	}
	return ""
}
func sendType(typ string) string {
	for _, prefix := range []string{"chan ", "chan<- "} {
		if strings.HasPrefix(typ, prefix) {
			return strings.TrimPrefix(typ, prefix)
		}
	}
	return ""
}
func (g *generator) channel(e *expr) value {
	if len(e.types) != 1 || len(e.args) > 1 || e.async || e.deferred || e.attempt {
		fail(e.pos, "expected channel<T>(capacity)")
	}
	cap := "0"
	if len(e.args) == 1 {
		cap = g.eval(e.args[0]).code
	}
	typ := "chan " + e.types[0]
	temp := g.temp()
	g.line("%s := make(%s,%s)", temp, typ, cap)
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
	g.bind(name, "int", false)
	g.loops++
	g.block(s.body, nil)
	g.loops--
	g.line("}")
}
func (g *generator) send(s statement) (string, string) {
	ch := g.eval(s.target)
	typ := sendType(ch.typ)
	if typ == "" {
		fail(s.pos, "send requires a writable channel")
	}
	tmp := g.temp()
	g.line("%s := %s", tmp, ch.code)
	rhs := g.expected(s.value, typ)
	return tmp, rhs.code
}
func (g *generator) receive(s statement) (string, string) {
	ch := g.eval(s.value)
	typ := recvType(ch.typ)
	if typ == "" {
		fail(s.pos, "receive requires a readable channel")
	}
	if len(s.names) == 0 {
		return "<-" + ch.code, typ
	}
	if len(s.names) != 2 {
		fail(s.pos, "receive requires (value, ok)")
	}
	return strings.Join(s.names, ",") + " := <-" + ch.code, typ
}
func (g *generator) bindReceive(s statement, elem string) {
	if len(s.names) == 0 {
		return
	}
	g.bind(s.names[0], elem, s.mutable)
	g.bind(s.names[1], "bool", s.mutable)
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
		types := make([]string, len(s.body))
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
				types[i] = recvType(ch.typ)
				if types[i] == "" {
					fail(arm.pos, "receive requires a readable channel")
				}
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
