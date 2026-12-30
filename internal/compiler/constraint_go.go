package compiler

import (
	"go/types"
	"strings"
)

type basicProps uint16

const (
	propOrdered basicProps = 1 << iota
	propNumeric
	propString
	propBool
	propInteger
	propUnsigned
	propFloat
	propComplex
)

func propsOfBasic(info types.BasicInfo) basicProps {
	var p basicProps
	if info&types.IsOrdered != 0 {
		p |= propOrdered
	}
	if info&types.IsNumeric != 0 {
		p |= propNumeric
	}
	if info&types.IsString != 0 {
		p |= propString
	}
	if info&types.IsBoolean != 0 {
		p |= propBool
	}
	if info&types.IsInteger != 0 {
		p |= propInteger
	}
	if info&types.IsUnsigned != 0 {
		p |= propUnsigned
	}
	if info&types.IsFloat != 0 {
		p |= propFloat
	}
	if info&types.IsComplex != 0 {
		p |= propComplex
	}
	return p
}

func (p basicProps) basicInfo() types.BasicInfo {
	var info types.BasicInfo
	if p&propBool != 0 {
		info |= types.IsBoolean
	}
	if p&propInteger != 0 {
		info |= types.IsInteger
	}
	if p&propUnsigned != 0 {
		info |= types.IsUnsigned
	}
	if p&propFloat != 0 {
		info |= types.IsFloat
	}
	if p&propComplex != 0 {
		info |= types.IsComplex
	}
	if p&propString != 0 {
		info |= types.IsString
	}
	if p&propOrdered != 0 {
		info |= types.IsOrdered
	}
	if p&propNumeric != 0 {
		info |= types.IsNumeric
	}
	return info
}

// constraintBasicInfo returns the basic-type properties shared by every type
// in a Go interface constraint's type set. The boolean is false when the
// constraint provides no underlying-type terms (methods-only interfaces).
func (tc *typeChecker) constraintBasicInfo(constraint Type) (types.BasicInfo, bool) {
	name, args, ok := constraint.Instance()
	if !ok || len(args) != 0 {
		return 0, false
	}
	c, exists := tc.generics()[name]
	if !exists || c.IsZero() || tc.isGofaInterfaceType(c) {
		return 0, false
	}
	gt := tc.c.lookupType(c)
	if gt == nil {
		return 0, false
	}
	iface, ok := gt.Underlying().(*types.Interface)
	if !ok {
		return 0, false
	}
	props, ok := goInterfaceProps(iface, map[*types.Interface]bool{})
	if !ok {
		return 0, false
	}
	return props.basicInfo(), true
}

func goInterfaceProps(iface *types.Interface, seen map[*types.Interface]bool) (basicProps, bool) {
	if iface == nil {
		return 0, false
	}
	iface.Complete()
	if seen[iface] {
		return 0, false
	}
	seen[iface] = true
	var merged basicProps
	any := false
	for i := 0; i < iface.NumEmbeddeds(); i++ {
		props, ok := goTermProps(iface.EmbeddedType(i), seen)
		if !ok {
			continue
		}
		// Embedded constraints intersect type sets: a property guaranteed by
		// any embedded constraint also holds for the intersection.
		merged |= props
		any = true
	}
	return merged, any
}

func goTermProps(t types.Type, seen map[*types.Interface]bool) (basicProps, bool) {
	if t == nil {
		return 0, false
	}
	t = types.Unalias(t)
	switch u := t.(type) {
	case *types.Union:
		if u.Len() == 0 {
			return 0, false
		}
		var merged basicProps
		for i := 0; i < u.Len(); i++ {
			props, ok := goTermProps(u.Term(i).Type(), seen)
			if !ok {
				props = 0
			}
			if i == 0 {
				merged = props
			} else {
				// Union terms all belong to the type set, so a property must
				// hold for every term.
				merged &= props
			}
		}
		return merged, true
	case *types.Basic:
		return propsOfBasic(u.Info()), true
	case *types.Named:
		if iface, ok := u.Underlying().(*types.Interface); ok {
			return goInterfaceProps(iface, seen)
		}
		if b, ok := u.Underlying().(*types.Basic); ok {
			return propsOfBasic(b.Info()), true
		}
		return 0, true
	case *types.Interface:
		return goInterfaceProps(u, seen)
	default:
		if b, ok := t.Underlying().(*types.Basic); ok {
			return propsOfBasic(b.Info()), true
		}
		return 0, true
	}
}

// constraintComparable reports whether every type in a Go interface
// constraint's type set is comparable.
func (tc *typeChecker) constraintComparable(constraint Type) bool {
	name, args, ok := constraint.Instance()
	if !ok || len(args) != 0 {
		return false
	}
	c, exists := tc.generics()[name]
	if !exists || c.IsZero() || tc.isGofaInterfaceType(c) {
		return false
	}
	gt := tc.c.lookupType(c)
	if gt == nil {
		return false
	}
	iface, ok := gt.Underlying().(*types.Interface)
	if !ok {
		return false
	}
	all, hasTerms := goInterfaceComparable(iface, map[*types.Interface]bool{})
	return hasTerms && all
}

func goInterfaceComparable(iface *types.Interface, seen map[*types.Interface]bool) (bool, bool) {
	if iface == nil {
		return false, false
	}
	iface.Complete()
	if seen[iface] {
		return false, false
	}
	seen[iface] = true
	all := false
	has := false
	for i := 0; i < iface.NumEmbeddeds(); i++ {
		ok, terms := goTermComparable(iface.EmbeddedType(i), seen)
		if !terms {
			continue
		}
		has = true
		if ok {
			all = true
		}
	}
	return all, has
}

func goTermComparable(t types.Type, seen map[*types.Interface]bool) (bool, bool) {
	if t == nil {
		return false, false
	}
	t = types.Unalias(t)
	switch u := t.(type) {
	case *types.Union:
		if u.Len() == 0 {
			return false, false
		}
		all := true
		for i := 0; i < u.Len(); i++ {
			ok, _ := goTermComparable(u.Term(i).Type(), seen)
			if !ok {
				all = false
			}
		}
		return all, true
	case *types.Named:
		if iface, ok := u.Underlying().(*types.Interface); ok {
			return goInterfaceComparable(iface, seen)
		}
		return types.Comparable(u), true
	case *types.Interface:
		return goInterfaceComparable(u, seen)
	default:
		return types.Comparable(t), true
	}
}

func goConstraintTypeSet(iface *types.Interface) string {
	if iface == nil {
		return ""
	}
	iface.Complete()
	text := iface.String()
	if rest, ok := strings.CutPrefix(text, "interface{"); ok && strings.HasSuffix(rest, "}") {
		text = strings.TrimSpace(rest[:len(rest)-1])
	}
	if text == "any" || text == "" {
		return ""
	}
	return text
}
