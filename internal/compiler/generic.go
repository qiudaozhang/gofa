package compiler

import (
	"regexp"
	"strings"
)

var typeToken = regexp.MustCompile(`[\pL_][\pL\pN_]*`)

type bindings map[string]string

func (b bindings) apply(typ string) string {
	if len(b) == 0 {
		return typ
	}
	return typeToken.ReplaceAllStringFunc(typ, func(name string) string {
		if b[name] != "" {
			return b[name]
		}
		return name
	})
}
func (f *function) genericDecl() string {
	if f.owner != "" {
		return ""
	}
	return typeDeclaration(f.generic)
}
func typeDeclaration(params []param) string {
	var decl []string
	for _, t := range params {
		decl = append(decl, t.name+" "+t.typ)
	}
	if len(decl) == 0 {
		return ""
	}
	return "[" + strings.Join(decl, ",") + "]"
}
func (f *function) constraint(typ string) string {
	for _, p := range f.generic {
		if p.name == typ {
			return p.typ
		}
	}
	return typ
}
func (g *generator) genericArgs(e *expr, f *function, sig *signature) []string {
	if len(e.args) != len(f.params) {
		fail(e.pos, "expected %d arguments for %s", len(f.params), f.name)
	}
	if len(e.types) != 0 && len(e.types) != len(f.generic) {
		fail(e.pos, "wrong type argument count for %s", f.name)
	}
	types := bindings{}
	for i, t := range f.generic {
		if i < len(e.types) {
			types[t.name] = e.types[i]
		} else {
			types[t.name] = ""
		}
	}
	var args []string
	for i, a := range e.args {
		p := f.params[i]
		if p.mutable != a.mutable {
			fail(a.pos, "mut argument must match mut parameter")
		}
		want := types.apply(p.typ)
		for name, actual := range types {
			if actual == "" && containsType(want, name) {
				want = ""
				break
			}
		}
		v := g.expected(a, want)
		types.infer(p.typ, v.typ)
		if a.mutable {
			g.requireMutable(a)
			v.code = "&" + v.code
		}
		args = append(args, v.code)
	}
	var concrete []string
	for _, t := range f.generic {
		if types[t.name] == "" {
			fail(e.pos, "cannot infer %s; provide explicit type arguments", t.name)
		}
		concrete = append(concrete, types[t.name])
	}
	sig.name += "[" + strings.Join(concrete, ",") + "]"
	sig.result = types.apply(sig.result)
	if inner(inner(sig.result)) != "" {
		fail(e.pos, "nested optional result")
	}
	return args
}
func containsType(t, name string) bool {
	for _, part := range typeToken.FindAllString(t, -1) {
		if name == part {
			return true
		}
	}
	return false
}
func (b bindings) infer(pattern, actual string) {
	if val, ok := b[pattern]; ok {
		if val == "" {
			b[pattern] = actual
		}
		return
	}
	for _, prefix := range []string{"[]", "chan ", "chan<- ", "<-chan "} {
		if strings.HasPrefix(pattern, prefix) && strings.HasPrefix(actual, prefix) {
			b.infer(pattern[len(prefix):], actual[len(prefix):])
			return
		}
	}
	if inner(pattern) != "" && inner(actual) != "" {
		b.infer(inner(pattern), inner(actual))
		return
	}
	name, args := instance(pattern)
	actualName, actualArgs := instance(actual)
	if name == actualName && len(args) > 0 && len(args) == len(actualArgs) {
		for i, arg := range args {
			b.infer(arg, actualArgs[i])
		}
		return
	}
	k, v := mapTypes(pattern)
	ak, av := mapTypes(actual)
	if k != "" && ak != "" {
		b.infer(k, ak)
		b.infer(v, av)
	}
}

// Split only outer arguments, preserving nested List, Map and function types.
func instance(typ string) (string, []string) {
	name, rest, ok := strings.Cut(typ, "[")
	if !ok || name == "" || !strings.HasSuffix(rest, "]") {
		return typ, nil
	}
	rest = rest[:len(rest)-1]
	var args []string
	start, depth := 0, 0
	for i, r := range rest {
		switch r {
		case '[', '(':
			depth++
		case ']', ')':
			depth--
		case ',':
			if depth == 0 {
				args = append(args, rest[start:i])
				start = i + 1
			}
		}
	}
	return name, append(args, rest[start:])
}
func withTypes(name string, ts []string) string {
	if len(ts) == 0 {
		return name
	}
	return name + "[" + strings.Join(ts, ",") + "]"
}
func (r *record) receiver() string {
	var names []string
	for _, t := range r.generic {
		names = append(names, t.name)
	}
	return withTypes(r.name, names)
}
func (c *compiler) recordType(typ string) (*record, bindings) {
	name, args := instance(typ)
	rec := c.records[name]
	if rec == nil || len(args) != len(rec.generic) {
		return nil, nil
	}
	b := bindings{}
	for i, t := range rec.generic {
		b[t.name] = args[i]
	}
	return rec, b
}
func (p *parser) typeParams() []param {
	if !p.take("<") {
		return nil
	}
	var out []param
	seen := map[string]bool{}
	for {
		t := param{name: p.ident(), typ: "any"}
		if seen[t.name] {
			fail(p.pos, "duplicate type parameter %s", t.name)
		}
		seen[t.name] = true
		if p.take(":") {
			t.typ = p.typeName()
		}
		out = append(out, t)
		if !p.take(",") {
			break
		}
	}
	p.need(">")
	return out
}
