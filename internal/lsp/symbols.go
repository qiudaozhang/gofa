package lsp

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	pathpkg "path"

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
	text         string
	goImports    map[string]string
	stdImports   map[string]string
	file         string
	words        []word
	defs         []symbol
	imports      map[string]string
	dependencies []string
}

var kinds = map[string]int{"fn": 12, "struct": 23, "interface": 11, "enum": 10, "let": 13, "var": 13}

// Keep indexing useful when an edit leaves the rest of the file incomplete.
func scanImport(words []word) (kind, alias, path string) {
	kind = "go"
	if len(words) > 0 && (words[0].text == "gofa" || words[0].text == "std") {
		kind = words[0].text
		words = words[1:]
	}
	if len(words) > 0 && words[0].ident {
		alias = words[0].text
		words = words[1:]
	}
	if len(words) == 0 || !strings.HasPrefix(words[0].text, "\"") {
		return "", "", ""
	}
	path, err := strconv.Unquote(words[0].text)
	if err != nil || path == "" {
		return "", "", ""
	}
	if len(words) > 1 && words[1].text == "as" {
		if alias != "" || len(words) < 3 || !words[2].ident {
			return "", "", ""
		}
		alias = words[2].text
	}
	if alias == "" {
		alias = filepath.Base(path)
	}
	return kind, alias, path
}

func scan(file, text, root string) *source {
	src := &source{text: text, goImports: map[string]string{}, stdImports: map[string]string{}, file: file, imports: map[string]string{}}
	var l scanner.Scanner
	l.Init(strings.NewReader(text))
	l.Error = func(*scanner.Scanner, string) {}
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
	// Keep local completion available while incomplete code cannot bind.
	short := map[int]bool{}
	for i, w := range src.words {
		if w.text != ":" || i+1 >= len(src.words) || src.words[i+1].text != "=" || src.words[i+1].offset != w.offset+1 {
			continue
		}
		for j := i - 1; j >= 0 && src.words[j].ident; j -= 2 {
			if src.words[j].text != "_" {
				short[j] = true
			}
			if j == 0 || src.words[j-1].text != "," {
				break
			}
		}
	}
	locals := map[string]bool{}
	for i, w := range src.words {
		if w.text == "import" {
			kind, alias, path := scanImport(src.words[i+1:])
			if alias == "" || alias == "_" {
				continue
			}
			switch kind {
			case "go":
				src.goImports[alias] = path
			case "std":
				src.stdImports[alias] = path
			case "gofa":
				dir := ""
				cleaned := pathpkg.Clean(path)
				first := strings.SplitN(path, "/", 2)[0]
				localSyntax := cleaned == path && cleaned != "." && cleaned != ".." && !strings.HasPrefix(cleaned, "../") &&
					!strings.HasPrefix(path, "/") && !strings.ContainsAny(path, "\\:\x00")
				if localSyntax && !strings.Contains(first, ".") {
					candidate := filepath.Join(root, filepath.FromSlash(path))
					if info, err := os.Stat(candidate); err == nil && info.IsDir() {
						dir = candidate
					}
				}
				if dir == "" {
					if resolved, err := compiler.ResolveGofaSourceDir(file, path); err == nil {
						dir = resolved
					} else if localSyntax && !strings.Contains(first, ".") {
						dir = filepath.Join(root, filepath.FromSlash(path))
					}
				}
				if dir != "" {
					src.imports[alias] = dir
					src.dependencies = append(src.dependencies, dir)
				}
			}
		}
		if !w.ident || i == 0 {
			continue
		}
		kind := kinds[src.words[i-1].text]
		if short[i] {
			if locals[w.scope+w.text] {
				continue
			}
			kind = 13
		}
		if kind == 13 {
			locals[w.scope+w.text] = true
		}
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
func moduleRootOfDir(dir string) string {
	cur := filepath.Clean(dir)
	for {
		if info, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil && !info.IsDir() {
			return cur
		}
		next := filepath.Dir(cur)
		if next == cur {
			return filepath.Clean(dir)
		}
		cur = next
	}
}

// scanCached reuses the lexical index for unchanged files. It is content
// based: an editor overlay or a modified file is rescanned on the next request,
// while the rest of the workspace stays indexed.
func (s *server) scanCached(path, root, text string) *source {
	sum := sha256.Sum256([]byte(text))
	hash := hex.EncodeToString(sum[:])
	if s.indexCache == nil {
		s.indexCache = map[string]indexedSource{}
	}
	if entry, ok := s.indexCache[path]; ok && entry.root == root && entry.hash == hash && entry.src != nil {
		return entry.src
	}
	s.indexScans++
	src := scan(path, text, root)
	s.indexCache[path] = indexedSource{root: root, hash: hash, src: src}
	return src
}

func (s *server) index(file string, workspace bool) (map[string]*source, error) {
	p, err := compiler.NewProjectContext(s.ctx, filepath.Dir(file), false)
	if err != nil {
		return nil, err
	}
	sources := map[string]*source{}
	scannedRoots := map[string]bool{}
	queuedDirs := map[string]bool{}
	queue := []string{p.Root}
	if workspace {
		// Importers may live in a sibling module not reachable from the declaration.
		queue = p.WorkspaceRoots()
	}
	queueDir := func(dir string) {
		dir = filepath.Clean(dir)
		if dir == "" || queuedDirs[dir] {
			return
		}
		queuedDirs[dir] = true
		if info, err := os.Stat(dir); err != nil || !info.IsDir() {
			return
		}
		queue = append(queue, moduleRootOfDir(dir))
	}
	for len(queue) > 0 {
		root := queue[0]
		queue = queue[1:]
		root = filepath.Clean(root)
		if scannedRoots[root] {
			continue
		}
		scannedRoots[root] = true
		newDeps := []string{}
		err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if s.ctx != nil && s.ctx.Err() != nil {
				return s.ctx.Err()
			}
			if d.IsDir() {
				if path != root {
					if strings.HasPrefix(d.Name(), ".") || d.Name() == "vendor" || d.Name() == "node_modules" {
						return filepath.SkipDir
					}
					if _, err := os.Stat(filepath.Join(path, "go.mod")); err == nil {
						return filepath.SkipDir
					}
				}
				return nil
			}
			if d.Type()&os.ModeSymlink != 0 || !d.Type().IsRegular() || !strings.HasSuffix(path, ".gofa") {
				return nil
			}
			var src *source
			if doc, ok := s.docs[path]; ok {
				src = s.scanCached(path, root, doc.Text)
			} else if b, err := os.ReadFile(path); err == nil {
				src = s.scanCached(path, root, string(b))
			} else {
				return err
			}
			sources[path] = src
			for _, dep := range src.dependencies {
				newDeps = append(newDeps, dep)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
		for path, doc := range s.docs {
			if _, ok := sources[path]; ok {
				continue
			}
			if rel, e := filepath.Rel(root, path); e == nil && filepath.IsLocal(rel) && strings.HasSuffix(path, ".gofa") {
				sources[path] = s.scanCached(path, root, doc.Text)
				for _, dep := range sources[path].dependencies {
					newDeps = append(newDeps, dep)
				}
			}
		}
		for _, dep := range newDeps {
			queueDir(dep)
		}
	}
	return sources, nil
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
func (s *server) overlay() map[string][]byte {
	overlay := make(map[string][]byte, len(s.docs))
	for path, doc := range s.docs {
		overlay[path] = []byte(doc.Text)
	}
	return overlay
}

func compilerSymbolKind(u compiler.SymbolUse) int {
	switch u.Kind {
	case compiler.FunctionSymbol:
		return 12
	case compiler.MethodSymbol:
		return 6
	case compiler.FieldSymbol:
		return 8
	case compiler.TypeSymbol:
		switch u.Detail {
		case "struct":
			return 23
		case "interface":
			return 11
		case "enum":
			return 10
		}
	}
	return 0
}

func symbolObject(u compiler.SymbolUse, all map[string]*source) (object, bool) {
	kind := compilerSymbolKind(u)
	if kind == 0 {
		return nil, false
	}
	src := all[u.Declaration.File]
	if src == nil {
		return nil, false
	}
	loc, err := symbolSpan(src, u.Declaration.Offset, u.Name)
	if err != nil {
		return nil, false
	}
	return object{"name": u.Name, "kind": kind, "location": object{"uri": uriOf(u.Declaration.File), "range": loc}}, true
}

func sortSymbols(list []object) {
	sort.SliceStable(list, func(i, j int) bool {
		a := list[i]["location"].(object)
		b := list[j]["location"].(object)
		au, bu := a["uri"].(string), b["uri"].(string)
		if au != bu {
			return au < bu
		}
		ar, br := a["range"].(span), b["range"].(span)
		if ar.Start.Line != br.Start.Line {
			return ar.Start.Line < br.Start.Line
		}
		return ar.Start.Character < br.Start.Character
	})
}

func lexicalDefSymbols(src *source, query string) []object {
	var list []object
	if src == nil {
		return list
	}
	for _, d := range src.defs {
		if d.kind == 13 || !strings.Contains(strings.ToLower(d.text), strings.ToLower(query)) {
			continue
		}
		list = append(list, object{"name": d.text, "kind": d.kind, "location": d.location()})
	}
	return list
}

func lexicalDocumentSymbols(src *source, query string) []object {
	list := lexicalDefSymbols(src, query)
	sortSymbols(list)
	return list
}

func (s *server) compilerDocumentSymbols(file string, all map[string]*source) ([]object, bool) {
	uses, err := s.checker.Bindings(file, s.overlay())
	if err != nil {
		return nil, false
	}
	list := []object{}
	for _, u := range uses {
		if u.Site != u.Declaration || u.Declaration.File != file {
			continue
		}
		if item, ok := symbolObject(u, all); ok {
			list = append(list, item)
		}
	}
	sortSymbols(list)
	return list, true
}

func (s *server) compilerWorkspaceSymbols(all map[string]*source, query string) []object {
	paths := make([]string, 0, len(all))
	for path := range all {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	groups := map[string][]string{}
	for _, path := range paths {
		dir := filepath.Dir(path)
		groups[dir] = append(groups[dir], path)
	}
	dirs := make([]string, 0, len(groups))
	for dir := range groups {
		dirs = append(dirs, dir)
	}
	sort.Strings(dirs)
	list := []object{}
	seen := map[compiler.SourceSite]bool{}
	for _, dir := range dirs {
		files := groups[dir]
		units := [][]string{files}
		if scripts, err := compiler.IndependentCommands(dir); err == nil && len(scripts) > 0 {
			units = units[:0]
			for _, path := range files {
				units = append(units, []string{path})
			}
		}
		for _, group := range units {
			uses, err := s.checker.Bindings(group[0], s.overlay())
			if err != nil {
				for _, path := range group {
					list = append(list, lexicalDefSymbols(all[path], query)...)
				}
				continue
			}
			for _, u := range uses {
				if u.Site != u.Declaration || seen[u.Declaration] {
					continue
				}
				if !strings.Contains(strings.ToLower(u.Name), strings.ToLower(query)) {
					continue
				}
				if item, ok := symbolObject(u, all); ok {
					seen[u.Declaration] = true
					list = append(list, item)
				}
			}
		}
	}
	sortSymbols(list)
	return list
}

func symbolDetail(all map[string]*source, u compiler.SymbolUse) string {
	src := all[u.Declaration.File]
	if src == nil || u.Declaration.Offset < 0 || u.Declaration.Offset > len(src.text) {
		return ""
	}
	lineStart := strings.LastIndexByte(src.text[:u.Declaration.Offset], '\n') + 1
	lineEnd := strings.IndexByte(src.text[u.Declaration.Offset:], '\n')
	if lineEnd < 0 {
		lineEnd = len(src.text)
	} else {
		lineEnd += u.Declaration.Offset
	}
	detail := strings.TrimSpace(src.text[lineStart:lineEnd])
	if before, _, ok := strings.Cut(detail, "{"); ok {
		detail = strings.TrimSpace(before)
	}
	return detail
}

func completionKeywords(list []object) []object {
	for _, word := range strings.Fields("fn pub let var if else for return throws catch throw struct enum match interface go select case defer test assert") {
		list = append(list, object{"label": word, "kind": 14})
	}
	return list
}

func (s *server) bindingCompletion(file string, src *source, all map[string]*source, overlay map[string][]byte, offset, last int, qualified bool) ([]object, bool) {
	uses, err := s.checker.Bindings(file, overlay)
	if err != nil {
		return nil, false
	}
	list := []object{}
	if qualified {
		if last <= 0 || last >= len(src.words) {
			return nil, false
		}
		alias := src.words[last-1].text
		if goPath := src.goImports[alias]; goPath != "" {
			for name, detail := range s.checker.GoMembers(file, goPath) {
				kind := 6
				if strings.HasPrefix(detail, "func ") {
					kind = 3
				}
				list = append(list, object{"label": name, "detail": detail, "kind": kind})
			}
			sort.Slice(list, func(i, j int) bool { return list[i]["label"].(string) < list[j]["label"].(string) })
			return list, true
		}
		if pkg := src.stdImports[alias]; pkg != "" {
			for name, detail := range s.checker.StdlibMembers(file, pkg) {
				kind := 6
				if strings.HasPrefix(detail, "fn ") {
					kind = 3
				}
				list = append(list, object{"label": name, "detail": detail, "kind": kind})
			}
			sort.Slice(list, func(i, j int) bool { return list[i]["label"].(string) < list[j]["label"].(string) })
			return list, true
		}
		dir := src.imports[alias]
		if dir == "" {
			return nil, false
		}
		target := ""
		for path := range all {
			if filepath.Dir(path) == dir && (target == "" || path < target) {
				target = path
			}
		}
		if target == "" {
			return nil, false
		}
		depUses, err := s.checker.Bindings(target, overlay)
		if err != nil {
			return nil, false
		}
		seen := map[string]bool{}
		for _, u := range depUses {
			if u.Site != u.Declaration || !u.Public || seen[u.Name] {
				continue
			}
			if u.Kind != compiler.FunctionSymbol && u.Kind != compiler.TypeSymbol {
				continue
			}
			seen[u.Name] = true
			list = append(list, object{"label": u.Name, "detail": symbolDetail(all, u), "kind": 3})
		}
		sort.Slice(list, func(i, j int) bool { return list[i]["label"].(string) < list[j]["label"].(string) })
		return list, true
	}

	candidates := map[string]object{}
	local := map[string]bool{}
	for _, u := range uses {
		if u.Site != u.Declaration || u.Kind == compiler.TypeParameterSymbol {
			continue
		}
		switch u.Kind {
		case compiler.LocalSymbol:
			if u.Declaration.File != file || u.Declaration.Offset >= offset {
				continue
			}
			if u.ScopeStart == 0 && u.ScopeEnd == 0 {
				continue
			}
			if offset < u.ScopeStart || offset >= u.ScopeEnd {
				continue
			}
			candidates[u.Name] = object{"label": u.Name, "detail": symbolDetail(all, u), "kind": 6}
			local[u.Name] = true
		case compiler.FunctionSymbol, compiler.TypeSymbol, compiler.ImportSymbol:
			if _, exists := candidates[u.Name]; exists && local[u.Name] {
				continue
			}
			candidates[u.Name] = object{"label": u.Name, "detail": symbolDetail(all, u), "kind": 3}
		}
	}
	for _, item := range candidates {
		list = append(list, item)
	}
	list = completionKeywords(list)
	sort.Slice(list, func(i, j int) bool { return list[i]["label"].(string) < list[j]["label"].(string) })
	return list, true
}

func (s *server) symbolRequest(method, file string, p params) (any, error) {
	workspace := method == "textDocument/rename" || method == "textDocument/prepareRename" || method == "textDocument/references" || method == "workspace/symbol"
	all, indexErr := s.index(file, workspace)
	if indexErr != nil && (method == "textDocument/rename" || method == "textDocument/prepareRename" || method == "textDocument/references") {
		return nil, fmt.Errorf("incomplete symbol index: %w", indexErr)
	}
	src := all[file]
	if src == nil {
		return nil, nil
	}
	var list []object
	list = []object{}
	if method == "textDocument/documentSymbol" {
		if symbols, ok := s.compilerDocumentSymbols(file, all); ok {
			return symbols, nil
		}
		return lexicalDocumentSymbols(all[file], ""), nil
	}
	if method == "workspace/symbol" {
		return s.compilerWorkspaceSymbols(all, p.Query), nil
	}
	switch method {
	case "textDocument/rename", "textDocument/prepareRename", "textDocument/definition", "textDocument/references":
		result, err := s.bindingRequest(method, src, all, p)
		if result != nil || err != nil || method == "textDocument/rename" || method == "textDocument/prepareRename" {
			return result, err
		}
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
		overlay := s.overlay()
		if _, ok := overlay[file]; !ok {
			overlay[file] = []byte(src.text)
		}
		offset := offsetAt(src.text, p.Position)
		if members := s.checker.CompleteAt(file, overlay, offset); len(members) > 0 {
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
		if idx > 0 && src.words[idx-1].text == "." {
			last = idx - 1
		}
		qualified := last > 0 && last < len(src.words) && src.words[last].text == "."
		if list, ok := s.bindingCompletion(file, src, all, overlay, offset, last, qualified); ok {
			return list, nil
		}
		dir := filepath.Dir(file)
		if qualified {
			alias := src.words[last-1].text
			dir = src.imports[alias]
			if pkg := src.stdImports[alias]; pkg != "" {
				for name, detail := range s.checker.StdlibMembers(file, pkg) {
					kind := 6
					if strings.HasPrefix(detail, "fn ") {
						kind = 3
					}
					list = append(list, object{"label": name, "detail": detail, "kind": kind})
				}
			} else if path := src.goImports[alias]; path != "" {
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
			list = completionKeywords(list)
		}
		sort.Slice(list, func(i, j int) bool { return list[i]["label"].(string) < list[j]["label"].(string) })
		return list, nil
	}
	if method == "textDocument/hover" && idx > 1 && src.words[idx-1].text == "." {
		alias := src.words[idx-2].text
		if pkg := src.stdImports[alias]; pkg != "" {
			if detail := s.checker.StdlibMembers(file, pkg)[src.words[idx].text]; detail != "" {
				return object{"range": src.words[idx].loc, "contents": object{"kind": "plaintext", "value": detail}}, nil
			}
		}
		if path := src.goImports[alias]; path != "" {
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
	case "textDocument/references":
		if d.kind == 10 || d.kind == 11 || d.kind == 23 {
			for path, f := range all {
				for i, w := range f.words {
					if w.ident && w.text == d.text && resolve(all, f, i) == d && (p.Context.IncludeDeclaration || path != d.path || w.offset != d.offset) {
						list = append(list, object{"uri": uriOf(path), "range": w.loc})
					}
				}
			}
		}
		return list, nil
	}
	return nil, unknown
}
