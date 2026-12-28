package lsp

import (
	"fmt"
	"go/token"
	"gofa/internal/compiler"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"text/scanner"
)

type word struct {
	text   string
	loc    span
	scope  string
	offset int
	ident  bool
}
type symbol struct {
	word
	path, detail string
	kind         int
	public       bool
}

func (d symbol) location() object { return object{"uri": uriOf(d.path), "range": d.loc} }

type source struct {
	invalid   bool
	goImports map[string]string
	file      string
	words     []word
	defs      []symbol
	imports   map[string]string
}

var kinds = map[string]int{"fn": 12, "struct": 23, "interface": 11, "enum": 10, "let": 13, "var": 13}

func scan(file, text, root string) *source {
	src := &source{goImports: map[string]string{}, file: file, imports: map[string]string{}}
	var l scanner.Scanner
	l.Init(strings.NewReader(text))
	l.Error = func(*scanner.Scanner, string) { src.invalid = true }
	scope := "/"
	lines := strings.Split(text, "\n")
	for t := l.Scan(); t != scanner.EOF; t = l.Scan() {
		w := l.TokenText()
		offset := l.Position.Offset
		ln := l.Position.Line - 1
		start := position{ln, units(string([]rune(lines[ln])[:l.Position.Column-1]))}
		end := position{ln, start.Character + units(w)}
		src.words = append(src.words, word{w, span{start, end}, scope, offset, t == scanner.Ident})
		if w == "{" {
			scope += strconv.Itoa(offset) + "/"
		}
		if w == "}" && scope != "/" {
			scope = scope[:strings.LastIndex(scope[:len(scope)-1], "/")+1]
		}
	}
	for i, w := range src.words {
		if w.text == "import" && i+1 < len(src.words) && strings.HasPrefix(src.words[i+1].text, "\"") {
			goPath, _ := strconv.Unquote(src.words[i+1].text)
			alias := filepath.Base(goPath)
			if i+3 < len(src.words) && src.words[i+2].text == "as" {
				alias = src.words[i+3].text
			}
			if alias != "_" {
				src.goImports[alias] = goPath
			}
		}
		if w.text == "import" && i+2 < len(src.words) && src.words[i+1].text == "gofa" {
			path, _ := strconv.Unquote(src.words[i+2].text)
			if filepath.IsLocal(path) {
				alias := filepath.Base(path)
				if i+4 < len(src.words) && src.words[i+3].text == "as" {
					alias = src.words[i+4].text
				}
				src.imports[alias] = filepath.Join(root, path)
			}
		}
		if !w.ident || i == 0 {
			continue
		}
		kind := kinds[src.words[i-1].text]
		if kind == 0 {
			continue
		}
		detail := strings.TrimSpace(lines[w.loc.Start.Line])
		if before, _, ok := strings.Cut(detail, "{"); ok {
			detail = strings.TrimSpace(before)
		}
		src.defs = append(src.defs, symbol{w, file, detail, kind, i >= 2 && src.words[i-2].text == "pub"})
	}
	return src
}
func (s *server) index(file string) (map[string]*source, error) {
	p, err := compiler.NewProjectContext(s.ctx, filepath.Dir(file), false)
	if err != nil {
		return nil, err
	}
	sources := map[string]*source{}
	err = filepath.WalkDir(p.Root, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if s.ctx != nil && s.ctx.Err() != nil {
			return s.ctx.Err()
		}
		if d.IsDir() {
			if path != p.Root {
				if strings.HasPrefix(d.Name(), ".") || d.Name() == "vendor" || d.Name() == "node_modules" {
					return filepath.SkipDir
				}
				if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
					return filepath.SkipDir
				}
			}
			return nil
		}
		if d.Type().IsRegular() && strings.HasSuffix(path, ".gofa") {
			if doc, ok := s.docs[path]; ok {
				sources[path] = scan(path, doc.Text, p.Root)
			} else if b, err := os.ReadFile(path); err == nil {
				sources[path] = scan(path, string(b), p.Root)
			} else {
				return err
			}
		}
		return nil
	})
	for path, doc := range s.docs {
		if rel, e := filepath.Rel(p.Root, path); e == nil && filepath.IsLocal(rel) && sources[path] == nil {
			sources[path] = scan(path, doc.Text, p.Root)
		}
	}
	return sources, err
}
func resolve(all map[string]*source, src *source, i int) *symbol {
	if i < 0 || i >= len(src.words) {
		return nil
	}
	w := src.words[i]
	dir := filepath.Dir(src.file)
	qualified := i >= 2 && src.words[i-1].text == "."
	if qualified {
		dir = src.imports[src.words[i-2].text]
		if dir == "" {
			return nil
		}
	}
	var best *symbol
	for path, f := range all {
		if filepath.Dir(path) != dir {
			continue
		}
		for j := range f.defs {
			d := &f.defs[j]
			if d.text != w.text {
				continue
			}
			if d.scope != "/" {
				if qualified || path != src.file || !strings.HasPrefix(w.scope, d.scope) || w.offset < d.offset {
					continue
				}
			} else if qualified && !d.public {
				continue
			}
			if best == nil || len(d.scope) > len(best.scope) || len(d.scope) == len(best.scope) && d.offset > best.offset {
				best = d
			}
		}
	}
	return best
}
func (s *server) symbolRequest(method, file string, p params) (any, error) {
	all, indexErr := s.index(file)
	if indexErr != nil && (method == "textDocument/rename" || method == "textDocument/prepareRename" || method == "textDocument/references") {
		return nil, fmt.Errorf("incomplete symbol index: %w", indexErr)
	}
	src := all[file]
	if src == nil {
		return nil, nil
	}
	var list []object
	list = []object{}
	if method == "textDocument/documentSymbol" || method == "workspace/symbol" {
		for path, f := range all {
			if method == "textDocument/documentSymbol" && path != file {
				continue
			}
			for _, d := range f.defs {
				if d.kind == 13 || !strings.Contains(strings.ToLower(d.text), strings.ToLower(p.Query)) {
					continue
				}
				list = append(list, object{"name": d.text, "kind": d.kind, "location": d.location()})
			}
		}
		return list, nil
	}
	idx := -1
	last := -1
	for i, w := range src.words {
		if w.loc.Start.Line != p.Position.Line {
			continue
		}
		if w.loc.End.Character <= p.Position.Character {
			last = i
		}
		if w.ident && w.loc.Start.Character <= p.Position.Character && p.Position.Character <= w.loc.End.Character {
			idx = i
		}
	}
	if method == "textDocument/completion" {
		if doc, ok := s.docs[file]; ok {
			overlay := map[string][]byte{}
			for path, d := range s.docs {
				overlay[path] = []byte(d.Text)
			}
			if members := s.checker.CompleteAt(file, overlay, offsetAt(doc.Text, p.Position)); len(members) > 0 {
				for _, m := range members {
					kind := 5
					if m.Kind == "method" {
						kind = 2
					}
					list = append(list, object{"label": m.Name, "detail": m.Detail, "kind": kind})
				}
				sort.Slice(list, func(i, j int) bool { return list[i]["label"].(string) < list[j]["label"].(string) })
				return list, nil
			}
		}
		if idx > 0 && src.words[idx-1].text == "." {
			last = idx - 1
		}
		dir := filepath.Dir(file)
		qualified := last > 0 && src.words[last].text == "."
		if qualified {
			alias := src.words[last-1].text
			dir = src.imports[alias]
			if path := src.goImports[alias]; path != "" {
				for name, detail := range s.checker.GoMembers(file, path) {
					kind := 6
					if strings.HasPrefix(detail, "func ") {
						kind = 3
					}
					list = append(list, object{"label": name, "detail": detail, "kind": kind})
				}
			}
		}
		seen := map[string]bool{}
		for path, f := range all {
			if filepath.Dir(path) != dir {
				continue
			}
			for _, d := range f.defs {
				if qualified && (!d.public || d.scope != "/") || seen[d.text] {
					continue
				}
				if d.scope != "/" && (path != file || last < 0 || !strings.HasPrefix(src.words[last].scope, d.scope) || d.offset > src.words[last].offset) {
					continue
				}
				seen[d.text] = true
				k := 3
				if d.kind == 13 {
					k = 6
				}
				list = append(list, object{"label": d.text, "detail": d.detail, "kind": k})
			}
		}
		if !qualified {
			for _, w := range strings.Fields("fn pub let var if else for return try throws catch throw struct enum match interface go select case defer test assert") {
				list = append(list, object{"label": w, "kind": 14})
			}
		}
		sort.Slice(list, func(i, j int) bool { return list[i]["label"].(string) < list[j]["label"].(string) })
		return list, nil
	}
	if method == "textDocument/hover" && idx > 1 && src.words[idx-1].text == "." {
		if path := src.goImports[src.words[idx-2].text]; path != "" {
			if detail := s.checker.GoMembers(file, path)[src.words[idx].text]; detail != "" {
				return object{"range": src.words[idx].loc, "contents": object{"kind": "plaintext", "value": detail}}, nil
			}
		}
	}
	d := resolve(all, src, idx)
	if method == "textDocument/hover" {
		declaration := d != nil && d.scope == "/" && (d.kind == 12 || d.kind == 10 || d.kind == 11 || d.kind == 23)
		if !declaration {
			if doc, ok := s.docs[file]; ok {
				overlay := make(map[string][]byte, len(s.docs))
				for path, d := range s.docs {
					overlay[path] = []byte(d.Text)
				}
				if detail := s.checker.Hover(file, overlay, offsetAt(doc.Text, p.Position)); detail != "" {
					loc := span{p.Position, p.Position}
					if idx >= 0 && idx < len(src.words) {
						loc = src.words[idx].loc
					}
					return object{"range": loc, "contents": object{"kind": "plaintext", "value": detail}}, nil
				}
			}
		}
	}
	if d == nil {
		return nil, nil
	}
	switch method {
	case "textDocument/definition":
		return d.location(), nil
	case "textDocument/hover":
		return object{"range": src.words[idx].loc, "contents": object{"kind": "plaintext", "value": d.detail}}, nil
	case "textDocument/prepareRename", "textDocument/rename", "textDocument/references":
		if method != "textDocument/references" && (d.kind != 12 || d.scope != "/" || d.text == "main") {
			return nil, fmt.Errorf("rename is limited to top-level functions")
		}
		if d.kind == 12 && d.scope == "/" {
			newName := ""
			if method == "textDocument/rename" {
				newName = p.NewName
			}
			if err := checkFunctionReferences(all, d, newName); err != nil {
				return nil, err
			}
		}
		if method == "textDocument/prepareRename" {
			return src.words[idx].loc, nil
		}
		if method == "textDocument/rename" && (!token.IsIdentifier(p.NewName) || strings.HasPrefix(p.NewName, "__gofa") || strings.Contains(" main true false nil fn pub try throws catch throw match enum mut let test assert raw discard loop _ ", " "+p.NewName+" ")) {
			return nil, fmt.Errorf("invalid Gofa identifier")
		}
		changes := map[string][]object{}
		for path, f := range all {
			if method == "textDocument/rename" {
				for _, other := range f.defs {
					if other.text == p.NewName && (filepath.Dir(path) == filepath.Dir(d.path) || path == d.path) {
						return nil, fmt.Errorf("name %s already in use", p.NewName)
					}
				}
			}
			for i, w := range f.words {
				if !w.ident || w.text != d.text || resolve(all, f, i) != d {
					continue
				}
				if method == "textDocument/rename" {
					changes[uriOf(path)] = append(changes[uriOf(path)], object{"range": w.loc, "newText": p.NewName})
					continue
				}
				if p.Context.IncludeDeclaration || path != d.path || w.offset != d.offset {
					list = append(list, object{"uri": uriOf(path), "range": w.loc})
				}
			}
		}
		if method == "textDocument/rename" {
			return object{"changes": changes}, nil
		}
		return list, nil
	}
	return nil, unknown
}

// Until semantic bindings are available, only edit declarations and direct
// calls. Never offer a partial edit when a token could be a different binding.
func checkFunctionReferences(all map[string]*source, d *symbol, newName string) error {
	dir := filepath.Dir(d.path)
	for path, f := range all {
		local := filepath.Dir(path) == dir
		if !local && !d.public {
			continue
		}
		if f.invalid {
			return fmt.Errorf("ambiguous references in %s: invalid tokens", path)
		}
		for i, w := range f.words {
			if strings.HasPrefix(w.text, "\"") && strings.Contains(w.text, "${") {
				text, err := strconv.Unquote(w.text)
				if err != nil || strings.Contains(text, d.text) {
					return fmt.Errorf("ambiguous interpolation containing %s in %s", d.text, path)
				}
			}
			if !w.ident || path == d.path && w.offset == d.offset {
				continue
			}
			if local && newName != "" && w.text == newName {
				return fmt.Errorf("name %s already in use in %s", newName, path)
			}
			if w.text != d.text {
				continue
			}
			qualified := i >= 2 && f.words[i-1].text == "."
			if qualified && f.imports[f.words[i-2].text] == dir {
				alias := f.words[i-2].text
				for j, tok := range f.words {
					if tok.text == alias && (j == 0 || f.words[j-1].text != "as") && (j+1 >= len(f.words) || f.words[j+1].text != ".") {
						return fmt.Errorf("ambiguous package alias %s in %s", alias, path)
					}
				}
			}
			if qualified && f.imports[f.words[i-2].text] != dir {
				if d.public && f.imports[f.words[i-2].text] == "" && f.goImports[f.words[i-2].text] == "" {
					return fmt.Errorf("ambiguous receiver for %s in %s", d.text, path)
				}
				continue
			}
			if !qualified && !local {
				continue
			}
			if i+1 >= len(f.words) || f.words[i+1].text != "(" || resolve(all, f, i) != d || i > 0 && f.words[i-1].text == "fn" {
				return fmt.Errorf("ambiguous binding for %s at %s:%d", d.text, path, w.loc.Start.Line+1)
			}
		}
	}
	return nil
}
