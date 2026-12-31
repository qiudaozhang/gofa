package compiler

import (
	"bytes"
	"go/types"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Member describes one type-aware completion candidate exposed to editors.
type Member struct {
	Name   string
	Detail string
	Kind   string // "field" or "method"
}

type probeState struct {
	receiver Type
	found    bool
	members  []Member
}

// CompleteAt infers the receiver type before a selector dot at offset in file
// and returns its fields and methods. It works on unsaved overlays and on
// incomplete buffers such as "task." by inserting a temporary probe member.
func (c *Checker) CompleteAt(file string, overlay map[string][]byte, offset int) []Member {
	dir := filepath.Dir(file)
	overlayCopy := make(map[string][]byte, len(overlay)+1)
	for path, data := range overlay {
		overlayCopy[path] = data
	}
	p, err := c.prepare(dir, true, overlayCopy)
	if err != nil {
		return nil
	}
	src, ok := p.Overlay[file]
	if !ok {
		src, err = os.ReadFile(file)
		if err != nil {
			return nil
		}
	}
	rewritten, ok := injectProbe(src, offset)
	if !ok {
		return nil
	}
	probe := &probeState{}
	if scripts, err := IndependentCommands(dir); err == nil && len(scripts) > 0 {
		unit, err := parseUnit(file, bytes.NewReader(rewritten))
		if err != nil {
			return nil
		}
		unit.name = "main"
		if _, err := compileUnitProbe(file, unit, "main", p.imp, probe, compileOptions{}); err != nil || !probe.found {
			return nil
		}
		return probe.members
	}
	p.Overlay[file] = rewritten
	p.probe = probe
	p.CheckOnly = true
	if err := p.Load(p.Target); err != nil || !probe.found {
		return nil
	}
	return probe.members
}

func isIdentRune(r rune) bool {
	return r == '_' || unicode.IsLetter(r) || unicode.IsDigit(r)
}

// injectProbe replaces the partial member name after the selector dot with a
// sentinel that the type checker recognizes without emitting diagnostics.
func injectProbe(src []byte, offset int) ([]byte, bool) {
	if offset < 0 || offset > len(src) {
		return nil, false
	}
	start := offset
	for start > 0 {
		r, size := utf8.DecodeLastRune(src[:start])
		if !isIdentRune(r) {
			break
		}
		start -= size
	}
	if start == 0 || src[start-1] != '.' {
		return nil, false
	}
	dot := start - 1
	if dot > 0 && src[dot-1] == '.' {
		return nil, false
	}
	if start < len(src) && src[start] == '.' {
		return nil, false
	}
	end := offset
	for end < len(src) {
		r, size := utf8.DecodeRune(src[end:])
		if !isIdentRune(r) {
			break
		}
		end += size
	}
	out := make([]byte, 0, len(src)-(end-start)+len("_gofaProbe"))
	out = append(out, src[:start]...)
	out = append(out, "_gofaProbe"...)
	out = append(out, src[end:]...)
	return out, true
}

func (c *compiler) membersOf(t Type) []Member {
	if t.IsZero() || isVoidType(t) {
		return nil
	}
	seen := map[string]bool{}
	var out []Member
	add := func(m Member) {
		if m.Name == "" || strings.HasPrefix(m.Name, "__gofa") || seen[m.Name] {
			return
		}
		seen[m.Name] = true
		out = append(out, m)
	}
	if elem, ok := t.OptionalElem(); ok {
		t = elem
	}
	if elem, ok := t.ListElem(); ok {
		_ = elem
		add(Member{Name: "len", Detail: "fn len() -> int", Kind: "method"})
		add(Member{Name: "clone", Detail: "fn clone() -> " + t.String(), Kind: "method"})
		add(Member{Name: "get", Detail: "fn get(index: int) -> " + elem.String() + "?", Kind: "method"})
		add(Member{Name: "take", Detail: "fn take(n: int) -> " + t.String(), Kind: "method"})
		add(Member{Name: "push", Detail: "fn push(value: " + elem.String() + ")", Kind: "method"})
		for _, name := range []string{"any", "all", "find"} {
			result := "bool"
			if name == "find" {
				result = elem.String() + "?"
			}
			add(Member{Name: name, Detail: "fn " + name + "(predicate: fn(" + elem.String() + ") -> bool) -> " + result, Kind: "method"})
		}
		add(Member{Name: "sum", Detail: "fn sum(selector: fn(" + elem.String() + ") -> N) -> N", Kind: "method"})
		add(Member{Name: "flatMap", Detail: "fn flatMap(transform: fn(" + elem.String() + ") -> List<U>) -> List<U>", Kind: "method"})
		add(Member{Name: "sortedBy", Detail: "fn sortedBy(key: fn(" + elem.String() + ") -> K) -> " + t.String(), Kind: "method"})
		add(Member{Name: "filter", Detail: "fn filter(keep: fn(" + elem.String() + ") -> bool) -> " + t.String(), Kind: "method"})
		add(Member{Name: "map", Detail: "fn map(transform: fn(" + elem.String() + ") -> U) -> List<U>", Kind: "method"})
		return sortedMembers(out)
	}
	if _, _, ok := t.MapKeyVal(); ok {
		add(Member{Name: "len", Detail: "fn len() -> int", Kind: "method"})
		add(Member{Name: "clone", Detail: "fn clone() -> " + t.String(), Kind: "method"})
		add(Member{Name: "getEntry", Detail: "fn getEntry(key: K) -> (V, bool)", Kind: "method"})
		add(Member{Name: "remove", Detail: "fn remove(key: K)", Kind: "method"})
		return sortedMembers(out)
	}
	if t.kind == kindNamed {
		if rec := c.syms.lookupRecord(t.name); rec != nil {
			b := bindings{}
			for i, gp := range rec.generic {
				if i < len(t.args) {
					b[gp.name] = t.args[i]
				}
			}
			for _, f := range rec.fields {
				if strings.Contains(rec.name, ".") && !f.public {
					continue
				}
				add(Member{Name: f.name, Detail: f.name + ": " + b.apply(f.typ).String(), Kind: "field"})
			}
			for key, f := range c.syms.funcs {
				prefix := rec.name + "."
				if !strings.HasPrefix(key, prefix) || strings.Contains(key[len(prefix):], ".") {
					continue
				}
				add(Member{Name: f.name, Detail: formatMethod(f, b), Kind: "method"})
			}
			return sortedMembers(out)
		}
		if enum := c.syms.lookupEnum(t.name); enum != nil {
			_ = enum
			return nil
		}
		if methods, ok := c.syms.interfaces[t.name]; ok {
			for _, m := range methods {
				add(Member{Name: m.name, Detail: formatMethod(m, nil), Kind: "method"})
			}
			return sortedMembers(out)
		}
	}
	if gt := c.lookupType(t); gt != nil {
		c.addGoMembers(gt, add)
	}
	return sortedMembers(out)
}

func sortedMembers(out []Member) []Member {
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func formatMethod(f *function, b bindings) string {
	var params []string
	for _, p := range f.params {
		name := p.name
		if p.mutable {
			name = "mut " + name
		}
		params = append(params, name+": "+b.apply(p.typ).String())
	}
	detail := "fn " + f.name
	if len(f.generic) > 0 {
		var types []string
		for _, p := range f.generic {
			name := p.name
			if constraint := b.apply(p.typ).String(); constraint != "any" {
				name += ": " + constraint
			}
			types = append(types, name)
		}
		detail += "<" + strings.Join(types, ", ") + ">"
	}
	detail += "(" + strings.Join(params, ", ") + ")"
	if !f.result.IsZero() {
		detail += " -> " + b.apply(f.result).String()
	}
	if f.throws {
		detail += " throws"
	}
	if f.mutable {
		detail = "mut " + detail
	}
	return detail
}

func (c *compiler) addGoMembers(gt types.Type, add func(Member)) {
	base := types.Unalias(gt)
	if ptr, ok := base.(*types.Pointer); ok {
		base = types.Unalias(ptr.Elem())
	}
	if st, ok := base.Underlying().(*types.Struct); ok {
		for i := 0; i < st.NumFields(); i++ {
			f := st.Field(i)
			if !f.Exported() {
				continue
			}
			add(Member{Name: f.Name(), Detail: f.Name() + ": " + types.TypeString(f.Type(), c.qualifier), Kind: "field"})
		}
	}
	ms := types.NewMethodSet(gt)
	for i := 0; i < ms.Len(); i++ {
		sel := ms.At(i)
		obj := sel.Obj()
		if !obj.Exported() {
			continue
		}
		sig := types.TypeString(sel.Type(), c.qualifier)
		detail := "fn " + obj.Name()
		if strings.HasPrefix(sig, "func") {
			detail += strings.TrimPrefix(sig, "func")
		} else {
			detail += " " + sig
		}
		add(Member{Name: obj.Name(), Detail: detail, Kind: "method"})
	}
}
