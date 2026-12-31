package compiler

import (
	"go/types"
	"strings"
	"text/scanner"
)

type typeKind uint8

const (
	kindInvalid typeKind = iota
	kindNamed
	kindOptional
	kindList
	kindMap
	kindChan
	kindFunc
	kindPointer
	kindTuple
	kindVoid
)

type chanDir uint8

const (
	chanBoth chanDir = iota
	chanSend
	chanRecv
)

// Type is the structural representation of a Gofa type. String renders the
// corresponding Go type syntax used by the code generator.
type Type struct {
	// Preserve Go provenance without changing structural Gofa equality.
	// In particular, func signatures retain variadics and trailing errors.
	origin types.Type
	kind   typeKind
	name   string
	args   []Type
	elem   *Type
	key    *Type
	val    *Type
	params []Type
	result *Type
	dir    chanDir
	// pos points at the source token where a parsed type was written. It is
	// only used for diagnostics, bindings and hover and is intentionally
	// ignored by String/Equal. memberPos is set for qualified type names.
	pos       scanner.Position
	memberPos scanner.Position
}

var basicTypeAliases = map[string]string{
	"i8": "int8", "i16": "int16", "i32": "int32", "i64": "int64",
	"u8": "uint8", "u16": "uint16", "u32": "uint32", "u64": "uint64",
	"f32": "float32", "f64": "float64",
}

func canonicalTypeName(name string) string {
	if canonical, ok := basicTypeAliases[name]; ok {
		return canonical
	}
	return name
}

func typeNamed(name string, args []Type) Type {
	return Type{kind: kindNamed, name: name, args: args}
}

func typeBasic(name string) Type { return typeNamed(name, nil) }

func typeOptional(elem Type) Type {
	if elem.IsZero() {
		return Type{}
	}
	return Type{kind: kindOptional, elem: &elem}
}

func typeList(elem Type) Type { return Type{kind: kindList, elem: &elem} }

func typeMap(key, val Type) Type {
	return Type{kind: kindMap, key: &key, val: &val}
}

func typeChan(dir chanDir, elem Type) Type {
	return Type{kind: kindChan, dir: dir, elem: &elem}
}

func typeFunc(params []Type, result Type) Type {
	t := Type{kind: kindFunc, params: params}
	if !result.IsZero() {
		t.result = &result
	}
	return t
}

func typePointer(elem Type) Type { return Type{kind: kindPointer, elem: &elem} }

func typeTuple(elems []Type) Type {
	if len(elems) == 1 {
		return elems[0]
	}
	return Type{kind: kindTuple, args: elems}
}

// IsGoNilable reports whether t is a Go nilable type whose nil value keeps
// Go semantics. Gofa optionals are deliberately excluded.
func (t Type) IsGoNilable() bool {
	if t.IsZero() || t.IsOptional() {
		return false
	}
	if t.kind == kindPointer || t.name == "error" || t.name == "any" {
		return true
	}
	return t.origin != nil && goNilableType(t.origin)
}

func (t Type) IsZero() bool { return t.kind == kindInvalid }

func (t Type) String() string {
	switch t.kind {
	case kindInvalid:
		return ""
	case kindNamed:
		if len(t.args) == 0 {
			return t.name
		}
		parts := make([]string, len(t.args))
		for i, arg := range t.args {
			parts[i] = arg.String()
		}
		return t.name + "[" + strings.Join(parts, ",") + "]"
	case kindOptional:
		if t.elem == nil {
			return ""
		}
		return "GofaOption[" + t.elem.String() + "]"
	case kindList:
		if t.elem == nil {
			return ""
		}
		return "[]" + t.elem.String()
	case kindMap:
		if t.key == nil || t.val == nil {
			return ""
		}
		return "map[" + t.key.String() + "]" + t.val.String()
	case kindChan:
		if t.elem == nil {
			return ""
		}
		switch t.dir {
		case chanSend:
			return "chan<- " + t.elem.String()
		case chanRecv:
			return "<-chan " + t.elem.String()
		default:
			return "chan " + t.elem.String()
		}
	case kindFunc:
		parts := make([]string, len(t.params))
		for i, p := range t.params {
			parts[i] = p.String()
			if sig, ok := t.origin.(*types.Signature); ok && sig.Variadic() && i == len(t.params)-1 {
				parts[i] = "..." + strings.TrimPrefix(parts[i], "[]")
			}
		}
		if t.result == nil {
			return "func(" + strings.Join(parts, ",") + ")"
		}
		return "func(" + strings.Join(parts, ",") + ") " + t.result.String()
	case kindPointer:
		if t.elem == nil {
			return ""
		}
		return "*" + t.elem.String()
	case kindTuple:
		parts := make([]string, len(t.args))
		for i, arg := range t.args {
			parts[i] = arg.String()
		}
		return "(" + strings.Join(parts, ", ") + ")"
	case kindVoid:
		return "()"
	default:
		return ""
	}
}

func (t Type) Equal(other Type) bool {
	return t.String() == other.String()
}

func (t Type) IsOptional() bool { return t.kind == kindOptional }

func (t Type) OptionalElem() (Type, bool) {
	if t.kind == kindOptional && t.elem != nil {
		return *t.elem, true
	}
	return Type{}, false
}

func (t Type) ListElem() (Type, bool) {
	if t.kind == kindList && t.elem != nil {
		return *t.elem, true
	}
	return Type{}, false
}

func (t Type) MapKeyVal() (Type, Type, bool) {
	if t.kind == kindMap && t.key != nil && t.val != nil {
		return *t.key, *t.val, true
	}
	return Type{}, Type{}, false
}

func (t Type) ChanInfo() (chanDir, Type, bool) {
	if t.kind == kindChan && t.elem != nil {
		return t.dir, *t.elem, true
	}
	return chanBoth, Type{}, false
}

func (t Type) Func() ([]Type, Type, bool) {
	if t.kind != kindFunc {
		return nil, Type{}, false
	}
	if t.result == nil {
		return t.params, Type{}, true
	}
	return t.params, *t.result, true
}

func (t Type) Instance() (string, []Type, bool) {
	if t.kind != kindNamed {
		return "", nil, false
	}
	return t.name, t.args, true
}

func (t Type) IsNamed(name string) bool {
	return t.kind == kindNamed && t.name == name && len(t.args) == 0
}

func (t Type) IsString() bool { return t.IsNamed("string") }

// HasOptional reports whether t is or contains an optional value. It is used
// at package boundaries where optional representations are converted.
func (t Type) HasOptional() bool {
	switch t.kind {
	case kindOptional:
		return true
	case kindNamed:
		for _, arg := range t.args {
			if arg.HasOptional() {
				return true
			}
		}
	case kindList, kindPointer, kindChan:
		return t.elem != nil && t.elem.HasOptional()
	case kindMap:
		return t.key != nil && t.key.HasOptional() || t.val != nil && t.val.HasOptional()
	case kindFunc:
		for _, p := range t.params {
			if p.HasOptional() {
				return true
			}
		}
		return t.result != nil && t.result.HasOptional()
	case kindTuple:
		for _, arg := range t.args {
			if arg.HasOptional() {
				return true
			}
		}
	}
	return false
}

func (t Type) ContainsName(name string) bool {
	switch t.kind {
	case kindNamed:
		if t.name == name && len(t.args) == 0 {
			return true
		}
		for _, arg := range t.args {
			if arg.ContainsName(name) {
				return true
			}
		}
	case kindOptional, kindList, kindPointer:
		return t.elem != nil && t.elem.ContainsName(name)
	case kindMap:
		return t.key != nil && t.val != nil && (t.key.ContainsName(name) || t.val.ContainsName(name))
	case kindChan:
		return t.elem != nil && t.elem.ContainsName(name)
	case kindFunc:
		for _, p := range t.params {
			if p.ContainsName(name) {
				return true
			}
		}
		return t.result != nil && t.result.ContainsName(name)
	case kindTuple:
		for _, arg := range t.args {
			if arg.ContainsName(name) {
				return true
			}
		}
	}
	return false
}

// Substitute replaces type-variable or type-name references according to m.
// Unlike a textual replacement it only rewrites complete type names, so a
// package qualifier or an unrelated identifier with the same substring is
// left untouched.
func (t Type) Substitute(m map[string]Type) Type {
	if len(m) == 0 || t.IsZero() {
		return t
	}
	switch t.kind {
	case kindNamed:
		args := make([]Type, len(t.args))
		for i, arg := range t.args {
			args[i] = arg.Substitute(m)
		}
		if repl, ok := m[t.name]; ok && !repl.IsZero() {
			if len(t.args) == 0 {
				return repl
			}
			if repl.kind == kindNamed && len(repl.args) == 0 {
				return typeNamed(repl.name, args)
			}
			return repl
		}
		return typeNamed(t.name, args)
	case kindOptional:
		if t.elem == nil {
			return Type{}
		}
		return typeOptional(t.elem.Substitute(m))
	case kindList:
		if t.elem == nil {
			return Type{}
		}
		return typeList(t.elem.Substitute(m))
	case kindMap:
		if t.key == nil || t.val == nil {
			return Type{}
		}
		return typeMap(t.key.Substitute(m), t.val.Substitute(m))
	case kindChan:
		if t.elem == nil {
			return Type{}
		}
		return typeChan(t.dir, t.elem.Substitute(m))
	case kindFunc:
		params := make([]Type, len(t.params))
		for i, p := range t.params {
			params[i] = p.Substitute(m)
		}
		if t.result == nil {
			return typeFunc(params, Type{})
		}
		return typeFunc(params, t.result.Substitute(m))
	case kindPointer:
		if t.elem == nil {
			return Type{}
		}
		return typePointer(t.elem.Substitute(m))
	case kindTuple:
		args := make([]Type, len(t.args))
		for i, arg := range t.args {
			args[i] = arg.Substitute(m)
		}
		return typeTuple(args)
	default:
		return t
	}
}
