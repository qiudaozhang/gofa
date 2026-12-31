package compiler

import (
	"fmt"
	"go/token"
	"go/types"
	"slices"
	"strings"
)

func (c *compiler) localTypeDecl(name string) bool {
	if c.syms == nil {
		return false
	}
	if c.syms.lookupRecord(name) != nil || c.syms.lookupEnum(name) != nil {
		return true
	}
	_, ok := c.syms.interfaces[name]
	return ok
}

// localGoTypeByType maps a local Gofa type expression (possibly generic) to a
// synthetic go/types type. It is used only for semantic checking; generated Go
// source remains the authoritative definition.
func (c *compiler) localGoTypeByType(t Type) types.Type {
	if t.kind != kindNamed || strings.Contains(t.name, ".") || !c.localTypeDecl(t.name) {
		return nil
	}
	gt, err := c.localInstantiate(t, nil)
	if err != nil {
		return nil
	}
	return gt
}

func (c *compiler) localInstantiate(t Type, subst map[string]types.Type) (types.Type, error) {
	name, args, ok := t.Instance()
	if !ok || strings.Contains(name, ".") {
		return nil, fmt.Errorf("type %s is not a local type", t)
	}
	var generic []param
	switch {
	case c.syms.lookupRecord(name) != nil:
		generic = c.syms.lookupRecord(name).generic
	case c.syms.lookupEnum(name) != nil:
		generic = nil
	default:
		if _, ok := c.syms.interfaces[name]; !ok {
			return nil, fmt.Errorf("unknown local type %s", name)
		}
		generic = nil
	}
	if len(args) != len(generic) {
		return nil, fmt.Errorf("wrong type argument count for %s", name)
	}
	origin := c.localOrigin(name)
	if origin == nil {
		if err := c.localErrors[name]; err != nil {
			return nil, err
		}
		return nil, fmt.Errorf("cannot build Go view of %s", name)
	}
	if len(args) == 0 {
		return origin, nil
	}
	key := "local:" + t.String()
	if cached := c.localTypes[key]; cached != nil {
		return cached, nil
	}
	targs := make([]types.Type, len(args))
	for i, arg := range args {
		gt, err := c.goTypeSubst(arg, subst)
		if err != nil {
			return nil, fmt.Errorf("type argument %s of %s: %w", arg, name, err)
		}
		targs[i] = gt
	}
	inst, err := types.Instantiate(nil, origin, targs, true)
	if err != nil {
		return nil, fmt.Errorf("instantiate %s: %w", name, err)
	}
	c.localTypes[key] = inst
	return inst, nil
}

func (c *compiler) localOrigin(name string) *types.Named {
	if c == nil || c.localPkg == nil {
		return nil
	}
	if n := c.localOrigins[name]; n != nil {
		return n
	}
	if err := c.localErrors[name]; err != nil {
		return nil
	}
	var err error
	switch {
	case c.syms.lookupRecord(name) != nil:
		err = c.buildLocalRecord(name)
	case c.syms.lookupEnum(name) != nil:
		err = c.buildLocalEnum(name)
	default:
		if _, ok := c.syms.interfaces[name]; ok {
			err = c.buildLocalInterface(name)
		} else {
			err = fmt.Errorf("unknown local type %s", name)
		}
	}
	if err != nil {
		c.localErrors[name] = err
		delete(c.localOrigins, name)
		return nil
	}
	return c.localOrigins[name]
}

func (c *compiler) buildLocalRecord(name string) error {
	rec := c.syms.lookupRecord(name)
	obj := types.NewTypeName(token.NoPos, c.localPkg, name, nil)
	named := types.NewNamed(obj, nil, nil)
	c.localOrigins[name] = named
	subst := map[string]types.Type{}
	tparams := make([]*types.TypeParam, len(rec.generic))
	for i, gp := range rec.generic {
		tp := types.NewTypeParam(types.NewTypeName(token.NoPos, c.localPkg, gp.name, nil), types.Universe.Lookup("any").Type())
		tparams[i] = tp
		subst[gp.name] = tp
	}
	if len(tparams) > 0 {
		named.SetTypeParams(tparams)
	}
	fields := make([]*types.Var, 0, len(rec.fields))
	tags := make([]string, 0, len(rec.fields))
	for _, f := range rec.fields {
		ft, err := c.goTypeSubst(f.typ, subst)
		if err != nil {
			return err
		}
		fields = append(fields, types.NewField(token.NoPos, c.localPkg, f.goName(), ft, false))
		tags = append(tags, f.tag())
	}
	named.SetUnderlying(types.NewStruct(fields, tags))
	var keys []string
	for key := range c.syms.funcs {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	for _, key := range keys {
		f := c.syms.funcs[key]
		if f.owner != rec.name || f.genericMethod() {
			continue
		}
		sig, err := c.localCallableSignature(f, subst)
		if err != nil {
			return err
		}
		recvType := types.Type(named)
		if f.mutable {
			recvType = types.NewPointer(named)
		}
		recv := types.NewParam(token.NoPos, c.localPkg, "", recvType)
		params := sig.Params()
		results := sig.Results()
		msig := types.NewSignatureType(recv, nil, nil, params, results, sig.Variadic())
		named.AddMethod(types.NewFunc(token.NoPos, c.localPkg, f.goName(), msig))
	}
	return nil
}

func (c *compiler) localCallableSignature(f *function, subst map[string]types.Type) (*types.Signature, error) {
	var params []*types.Var
	for _, p := range f.params {
		pt, err := c.goTypeSubst(p.typ, subst)
		if err != nil {
			return nil, err
		}
		if p.mutable {
			pt = types.NewPointer(pt)
		}
		params = append(params, types.NewParam(token.NoPos, c.localPkg, p.name, pt))
	}
	var results []*types.Var
	if !f.result.IsZero() {
		rt, err := c.goTypeSubst(f.result, subst)
		if err != nil {
			return nil, err
		}
		results = append(results, types.NewParam(token.NoPos, c.localPkg, "", rt))
	}
	if f.throws {
		results = append(results, types.NewParam(token.NoPos, c.localPkg, "", types.Universe.Lookup("error").Type()))
	}
	return types.NewSignatureType(nil, nil, nil, types.NewTuple(params...), types.NewTuple(results...), false), nil
}

func (c *compiler) buildLocalEnum(name string) error {
	d := c.syms.lookupEnum(name)
	obj := types.NewTypeName(token.NoPos, c.localPkg, name, nil)
	named := types.NewNamed(obj, nil, nil)
	c.localOrigins[name] = named
	fields := []*types.Var{types.NewField(token.NoPos, c.localPkg, "tag", types.Typ[types.Int], false)}
	for _, v := range d.variants {
		for i, f := range v.fields {
			ft, err := c.goTypeSubst(f.typ, nil)
			if err != nil {
				return err
			}
			fields = append(fields, types.NewField(token.NoPos, c.localPkg, v.slot(i), ft, false))
		}
	}
	named.SetUnderlying(types.NewStruct(fields, nil))
	if d.public {
		intType := types.Typ[types.Int]
		named.AddMethod(types.NewFunc(token.NoPos, c.localPkg, "GofaTag", types.NewSignatureType(
			types.NewParam(token.NoPos, c.localPkg, "", named), nil, nil, types.NewTuple(), types.NewTuple(types.NewParam(token.NoPos, nil, "", intType)), false)))
		for _, v := range d.variants {
			named.AddMethod(types.NewFunc(token.NoPos, c.localPkg, "Is"+exported(v.name), types.NewSignatureType(
				types.NewParam(token.NoPos, c.localPkg, "", named), nil, nil, types.NewTuple(), types.NewTuple(types.NewParam(token.NoPos, nil, "", types.Typ[types.Bool])), false)))
			for i, f := range v.fields {
				ft, err := c.goTypeSubst(f.typ, nil)
				if err != nil {
					return err
				}
				named.AddMethod(types.NewFunc(token.NoPos, c.localPkg, enumGetterName(v, i), types.NewSignatureType(
					types.NewParam(token.NoPos, c.localPkg, "", named), nil, nil, types.NewTuple(), types.NewTuple(types.NewParam(token.NoPos, nil, "", ft)), false)))
			}
		}
	}
	return nil
}

// localOptionOrigin builds the synthetic go/types view of __gofaOption[T].
// The runtime declaration is emitted by emitData with the same field layout,
// so values of optional types can cross Go generic boundaries.
func (c *compiler) localOptionOrigin() (*types.Named, error) {
	if c.localOption != nil {
		return c.localOption, nil
	}
	if c == nil || c.localPkg == nil {
		return nil, fmt.Errorf("no local package for optional type")
	}
	obj := types.NewTypeName(token.NoPos, c.localPkg, "__gofaOption", nil)
	named := types.NewNamed(obj, nil, nil)
	tp := types.NewTypeParam(types.NewTypeName(token.NoPos, c.localPkg, "T", nil), types.Universe.Lookup("any").Type())
	named.SetTypeParams([]*types.TypeParam{tp})
	named.SetUnderlying(types.NewStruct([]*types.Var{
		types.NewField(token.NoPos, c.localPkg, "item", tp, false),
		types.NewField(token.NoPos, c.localPkg, "ok", types.Typ[types.Bool], false),
	}, nil))
	c.localOption = named
	return named, nil
}

// localOptionType maps a Gofa optional type to __gofaOption[T] for go/types.
func (c *compiler) localOptionType(t Type, subst map[string]types.Type) (types.Type, error) {
	elem, ok := t.OptionalElem()
	if !ok {
		return nil, fmt.Errorf("type %s is not optional", t)
	}
	if _, nested := elem.OptionalElem(); nested {
		return nil, fmt.Errorf("nested optional type %s cannot be used as a Go type argument", t)
	}
	gt, err := c.goTypeSubst(elem, subst)
	if err != nil {
		return nil, err
	}
	origin, err := c.localOptionOrigin()
	if err != nil {
		return nil, err
	}
	key := "option:" + types.TypeString(gt, func(p *types.Package) string {
		if p == nil {
			return ""
		}
		return p.Path()
	})
	if cached := c.localTypes[key]; cached != nil {
		return cached, nil
	}
	inst, err := types.Instantiate(nil, origin, []types.Type{gt}, true)
	if err != nil {
		return nil, fmt.Errorf("instantiate optional type: %w", err)
	}
	if c.localTypes == nil {
		c.localTypes = map[string]types.Type{}
	}
	c.localTypes[key] = inst
	return inst, nil
}

func (c *compiler) isLocalOptionNamed(t types.Type) bool {
	if t == nil {
		return false
	}
	t = types.Unalias(t)
	named, ok := t.(*types.Named)
	if !ok || named.Obj() == nil || named.Obj().Pkg() == nil {
		return false
	}
	if c.localOption != nil && named.Origin() == c.localOption {
		return true
	}
	return c.localPkg != nil && named.Obj().Pkg() == c.localPkg && named.Obj().Name() == "__gofaOption"
}

func (c *compiler) buildLocalInterface(name string) error {
	methods := c.syms.interfaces[name]
	obj := types.NewTypeName(token.NoPos, c.localPkg, name, nil)
	named := types.NewNamed(obj, nil, nil)
	c.localOrigins[name] = named
	var funcs []*types.Func
	for _, m := range methods {
		sig, err := c.localCallableSignature(m, nil)
		if err != nil {
			return err
		}
		funcs = append(funcs, types.NewFunc(token.NoPos, c.localPkg, m.goName(), sig))
	}
	iface := types.NewInterfaceType(funcs, nil)
	iface.Complete()
	named.SetUnderlying(iface)
	return nil
}
