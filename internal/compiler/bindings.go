package compiler

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"text/scanner"
)

// SourceSite identifies a token within one source snapshot. Offset is in bytes.
type SourceSite struct {
	File   string
	Offset int
}
type SymbolKind uint8

const (
	FunctionSymbol SymbolKind = iota
	LocalSymbol
	ImportSymbol
	TypeParameterSymbol
)

// SymbolUse includes declarations, for which Site == Declaration.
type SymbolUse struct {
	Name              string
	Kind              SymbolKind
	Declaration, Site SourceSite
	Public, Shorthand bool
}

func (c *compiler) use(name string, kind SymbolKind, decl, site scanner.Position, public, short bool) {
	if !decl.IsValid() || !site.IsValid() {
		return
	}
	c.uses = append(c.uses, SymbolUse{Name: name, Kind: kind, Declaration: SourceSite{decl.Filename, decl.Offset}, Site: SourceSite{site.Filename, site.Offset}, Public: public, Shorthand: short})
}

func (v *validator) typeBindings(params []param) {
	v.typeSites = map[string]scanner.Position{}
	for _, p := range params {
		v.typeSites[p.name] = p.pos
		v.c.use(p.name, TypeParameterSymbol, p.pos, p.pos, false, false)
	}
	for _, p := range params {
		v.typeReferences(p.typ)
	}
}

func (v *validator) signatureBindings(f *function) {
	if f.owner == "" && f.test == "" {
		v.c.use(f.name, FunctionSymbol, f.namePos, f.namePos, f.public, false)
	}
	v.typeBindings(f.generic)
	if r := v.c.syms.lookupRecord(f.owner); r != nil {
		for _, p := range r.generic {
			v.typeSites[p.name] = p.pos
		}
	}
	for _, p := range f.params {
		v.typeReferences(p.typ)
	}
	v.typeReferences(f.result)
}

func (v *validator) typeReferences(t Type) {
	if pos, ok := v.typeSites[t.name]; ok {
		v.c.use(t.name, TypeParameterSymbol, pos, t.pos, false, false)
	}
	if alias, _, ok := strings.Cut(t.name, "."); ok {
		v.aliasUse(alias, t.pos)
	}
	for _, sub := range t.args {
		v.typeReferences(sub)
	}
	for _, sub := range t.params {
		v.typeReferences(sub)
	}
	for _, sub := range []*Type{t.elem, t.key, t.val, t.result} {
		if sub != nil {
			v.typeReferences(*sub)
		}
	}
}

func (v *validator) aliasUse(name string, site scanner.Position) {
	v.c.use(name, ImportSymbol, v.c.importSites[name], site, false, false)
}

func (v *validator) expressionBindings(e *expr, scope *localScope) {
	for _, t := range e.types {
		v.typeReferences(t)
	}
	if e.kind == "record" {
		if alias, _, ok := strings.Cut(e.atom, "."); ok {
			v.aliasUse(alias, e.pos)
		}
	}
	if e.kind != "" || e.left != nil || e.right != nil || v.isLiteral(e.atom) {
		return
	}
	name, pos := e.atom, e.atomPos
	if e.base != nil {
		if !v.isPackage(e.base, scope) {
			return
		}
		v.aliasUse(e.base.atom, e.base.atomPos)
		name, pos = e.base.atom+"."+name, e.namePos
	} else if decl, ok := scope.lookup(name); ok {
		if e.args != nil {
			// A local value only wins call resolution when it is callable.
			e.localDecl = decl
			return
		}
		v.c.use(name, LocalSymbol, decl, pos, false, e.shorthand)
		return
	}
	if f := v.c.syms.lookupFunction(name); f != nil && e.args == nil {
		v.c.use(e.atom, FunctionSymbol, f.namePos, pos, f.public, e.shorthand)
	}
}

// Bindings returns the checked package's own occurrences, including references
// to declarations in dependencies. Keep cached compiler data private.
func (c *Checker) Bindings(file string, overlay map[string][]byte) ([]SymbolUse, error) {
	dir := filepath.Dir(file)
	p, err := c.prepare(dir, true, overlay)
	if err != nil {
		return nil, err
	}
	if scripts, err := IndependentCommands(dir); err == nil && len(scripts) > 0 {
		data, ok := overlay[file]
		if !ok {
			data, err = os.ReadFile(file)
			if err != nil {
				return nil, err
			}
		}
		unit, err := parse(file, strings.NewReader(string(data)))
		if err != nil {
			return nil, err
		}
		unit.name = "main"
		pkg, err := compileUnit(file, unit, "main", p.imp)
		if err != nil {
			return nil, err
		}
		return pkg.uses, nil
	}
	if err := p.Load(p.Target); err != nil {
		return nil, err
	}
	pkg := p.imp.exported(p.path(p.Target))
	if pkg == nil {
		return nil, fmt.Errorf("missing checked package for %s", dir)
	}
	return slices.Clone(pkg.uses), nil
}
