package lsp

import (
	"fmt"
	"go/token"
	"path/filepath"
	"sort"
	"strings"

	"gofa/internal/compiler"
)

func symbolSpan(src *source, offset int, name string) (span, error) {
	if src == nil || offset < 0 || offset > len(src.text) || !strings.HasPrefix(src.text[offset:], name) {
		return span{}, fmt.Errorf("cannot verify source range for %s", name)
	}
	return span{at(src.text, offset), at(src.text, offset+len(name))}, nil
}

func (s *server) bindingRequest(method string, src *source, all map[string]*source, p params) (any, error) {
	overlay := make(map[string][]byte, len(all))
	for path, f := range all {
		overlay[path] = []byte(f.text)
	}
	uses, err := s.checker.Bindings(src.file, overlay)
	if err != nil {
		return nil, fmt.Errorf("cannot resolve symbols in %s: %w", src.file, err)
	}
	offset := offsetAt(src.text, p.Position)
	var target compiler.SymbolUse
	for _, u := range uses {
		if u.Site.File == src.file && offset >= u.Site.Offset && offset <= u.Site.Offset+len(u.Name) {
			target = u
			break
		}
	}
	editing := method == "textDocument/rename" || method == "textDocument/prepareRename"
	if target.Name == "" {
		if editing {
			return nil, fmt.Errorf("no verified declaration at this position")
		}
		return nil, nil
	}
	decl := target.Declaration
	if all[decl.File] == nil {
		if editing {
			return nil, fmt.Errorf("standard library declarations cannot be renamed")
		}
		return nil, nil
	}
	if method == "textDocument/definition" {
		loc, err := symbolSpan(all[decl.File], decl.Offset, target.Name)
		if err != nil {
			return nil, err
		}
		return object{"uri": uriOf(decl.File), "range": loc}, nil
	}
	if editing && target.Kind != compiler.LocalSymbol && (target.Kind != compiler.FunctionSymbol || target.Name == "main") {
		return nil, fmt.Errorf("only non-entry functions, parameters and local bindings can be renamed")
	}
	if method == "textDocument/rename" && (!token.IsIdentifier(p.NewName) || strings.HasPrefix(p.NewName, "__gofa") || strings.Contains(" main true false nil fn pub try throws catch throw match enum mut let test assert raw discard loop _ self as in gofa ", " "+p.NewName+" ")) {
		return nil, fmt.Errorf("invalid Gofa identifier")
	}

	// Only direct importers can refer to a public function by its declaration.
	dir := filepath.Dir(decl.File)
	packages := map[string]string{dir: decl.File}
	if target.Public {
		for path, f := range all {
			for _, dep := range f.dependencies {
				if dep == dir {
					packages[filepath.Dir(path)] = path
				}
			}
		}
	}
	packages[filepath.Dir(src.file)] = src.file
	var files []string
	for _, file := range packages {
		files = append(files, file)
	}
	sort.Strings(files)
	graph := make([]compiler.SymbolUse, 0, len(uses))
	for _, file := range files {
		group := uses
		if file != src.file {
			group, err = s.checker.Bindings(file, overlay)
			if err != nil {
				return nil, fmt.Errorf("cannot check affected package %s: %w", filepath.Dir(file), err)
			}
		}
		graph = append(graph, group...)
	}
	refs := []object{}
	changes := map[string][]object{}
	found := false
	for _, u := range graph {
		if u.Declaration != decl {
			continue
		}
		loc, err := symbolSpan(all[u.Site.File], u.Site.Offset, u.Name)
		if err != nil {
			return nil, err
		}
		if u.Site == decl {
			found = true
		}
		if method == "textDocument/prepareRename" {
			continue
		}
		uri := uriOf(u.Site.File)
		if !editing {
			if u.Site != decl || p.Context.IncludeDeclaration {
				refs = append(refs, object{"uri": uri, "range": loc})
			}
			continue
		}
		replacement := renameText(u, p.NewName)
		changes[uri] = append(changes[uri], object{"range": loc, "newText": replacement})
	}
	if !found {
		return nil, fmt.Errorf("missing declaration for %s", target.Name)
	}
	if method == "textDocument/prepareRename" {
		return symbolSpan(src, target.Site.Offset, target.Name)
	}
	if !editing {
		return refs, nil
	}
	if err := s.verifyRename(files, overlay, graph, decl, p.NewName); err != nil {
		return nil, err
	}
	return object{"changes": changes}, nil
}

func renameText(u compiler.SymbolUse, name string) string {
	if u.Shorthand {
		return u.Name + ": " + name
	}
	return name
}

// Recheck a private snapshot and compare every binding, including names that
// were not edited. A captured outer variable can still type-check successfully.
func (s *server) verifyRename(files []string, overlay map[string][]byte, graph []compiler.SymbolUse, decl compiler.SourceSite, name string) error {
	sort.Slice(graph, func(i, j int) bool {
		a, b := graph[i].Site, graph[j].Site
		if a.File != b.File {
			return a.File < b.File
		}
		return a.Offset < b.Offset
	})
	moved := map[compiler.SourceSite]compiler.SourceSite{}
	for remaining := graph; len(remaining) > 0; {
		file := remaining[0].Site.File
		data := overlay[file]
		var out strings.Builder
		cursor := 0
		for len(remaining) > 0 && remaining[0].Site.File == file {
			u := remaining[0]
			remaining = remaining[1:]
			pos := u.Site
			pos.Offset += out.Len() - cursor
			if u.Declaration == decl {
				if u.Site.Offset < cursor {
					return fmt.Errorf("overlapping rename ranges")
				}
				out.Write(data[cursor:u.Site.Offset])
				out.WriteString(renameText(u, name))
				pos.Offset = out.Len() - len(name)
				cursor = u.Site.Offset + len(u.Name)
			}
			moved[u.Site] = pos
		}
		if cursor > 0 {
			out.Write(data[cursor:])
			overlay[file] = []byte(out.String())
		}
	}
	after := map[compiler.SourceSite]compiler.SymbolUse{}
	for _, file := range files {
		group, err := s.checker.Bindings(file, overlay)
		if err != nil {
			return fmt.Errorf("cannot rename to %s: %w", name, err)
		}
		for _, u := range group {
			after[u.Site] = u
		}
	}
	for _, u := range graph {
		expected := u.Declaration
		if pos, ok := moved[expected]; ok {
			expected = pos
		}
		actual, ok := after[moved[u.Site]]
		if !ok || actual.Declaration != expected || actual.Kind != u.Kind {
			return fmt.Errorf("rename to %s would change the binding of %s", name, u.Name)
		}
	}
	// Expanding a shorthand field (Box { value } to Box { value: renamed })
	// introduces a new field-name binding at the old site without changing
	// any existing binding, so extra bindings after the rename are allowed.
	return nil
}
