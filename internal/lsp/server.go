// Package lsp implements Gofa's stdio language server. All positions on the
// wire are UTF-16 code units. Source slices and the lexer use UTF-8 offsets.
package lsp

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf16"
	"unicode/utf8"

	"gofa/internal/compiler"
	"gofa/internal/version"
)

type object = map[string]any
type position struct {
	Line      int `json:"line"`
	Character int `json:"character"`
}
type span struct {
	Start position `json:"start"`
	End   position `json:"end"`
}
type document struct {
	URI     string `json:"uri"`
	Text    string `json:"text"`
	Version int    `json:"version"`
}
type params struct {
	ID             json.RawMessage
	TextDocument   document
	Position       position
	ContentChanges []struct{ Text string }
	NewName, Query string
	Range          span
	Context        struct {
		IncludeDeclaration bool
		Diagnostics        []diagnosticInfo
	}
}
type diagnosticInfo struct {
	Code    string `json:"code"`
	Message string `json:"message"`
	Range   span   `json:"range"`
}
type request struct {
	ID     json.RawMessage
	Method string
	Params params
}
type lintFix struct {
	version            int
	title, replacement string
}
type server struct {
	lintFixes map[string]map[diagnosticInfo]lintFix
	ctx       context.Context
	out       io.Writer
	docs      map[string]document
	checker   compiler.Checker
	shutdown  bool
	// Incremental lexical index: unchanged files reuse their scan result.
	external   map[string]bool
	indexCache map[string]indexedSource
	indexScans int
	fixes      map[string]map[diagnosticInfo]compiler.ErrorFixes
}
type indexedSource struct {
	root string
	hash string
	src  *source
}

const maxHeaderBytes = 16 << 10

func read(r *bufio.Reader) ([]byte, error) {
	size := -1
	remaining := maxHeaderBytes
	for {
		var header strings.Builder
		for {
			part, err := r.ReadSlice('\n')
			remaining -= len(part)
			if remaining < 0 {
				return nil, fmt.Errorf("LSP header exceeds %d bytes", maxHeaderBytes)
			}
			header.Write(part)
			if err == bufio.ErrBufferFull {
				continue
			}
			if err != nil {
				if err == io.EOF && remaining != maxHeaderBytes {
					return nil, io.ErrUnexpectedEOF
				}
				return nil, err
			}
			break
		}
		line := strings.TrimSpace(header.String())
		if line == "" {
			break
		}
		k, v, _ := strings.Cut(line, ":")
		if strings.EqualFold(k, "Content-Length") {
			if size != -1 {
				return nil, fmt.Errorf("duplicate Content-Length")
			}
			var err error
			size, err = strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return nil, err
			}
			if size < 0 {
				return nil, fmt.Errorf("invalid LSP message size")
			}
		}
	}
	if size < 0 || size > 32<<20 {
		return nil, fmt.Errorf("invalid LSP message size")
	}
	body, err := io.ReadAll(io.LimitReader(r, int64(size)))
	if err == nil && len(body) != size {
		err = io.ErrUnexpectedEOF
	}
	return body, err
}
func (s *server) send(msg object) {
	msg["jsonrpc"] = "2.0"
	b, _ := json.Marshal(msg)
	fmt.Fprintf(s.out, "Content-Length: %d\r\n\r\n%s", len(b), b)
}

// The reader can cancel an in-flight Go query while the worker retains
// exclusive access to the checker, document overlays and output stream.
func Serve(in io.Reader, out io.Writer) error {
	r := bufio.NewReader(in)
	s := server{out: out, docs: map[string]document{}}
	type job struct {
		req     request
		ctx     context.Context
		cancel  context.CancelFunc
		invalid bool
	}
	var pending sync.Map
	queue := make(chan job, 8)
	done := make(chan struct{})
	go func() {
		defer close(done)
		for j := range queue {
			if j.invalid {
				s.send(object{"id": nil, "error": object{"code": -32700, "message": "invalid JSON"}})
				continue
			}
			s.ctx = j.ctx
			s.checker.SetContext(j.ctx)
			s.dispatch(j.req)
			if j.cancel != nil {
				pending.Delete(string(j.req.ID))
				j.cancel()
			}
		}
	}()
	defer func() { close(queue); <-done }()
	for {
		body, err := read(r)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		j := job{ctx: context.Background()}
		if json.Unmarshal(body, &j.req) != nil {
			queue <- job{invalid: true}
			continue
		}
		switch j.req.Method {
		case "exit":
			return nil
		case "$/cancelRequest":
			if cancel, ok := pending.Load(string(j.req.Params.ID)); ok {
				cancel.(context.CancelFunc)()
			}
			continue
		}
		if j.req.ID != nil {
			j.ctx, j.cancel = context.WithCancel(j.ctx)
			pending.Store(string(j.req.ID), j.cancel)
		}
		queue <- j
	}
}

func (s *server) dispatch(req request) {
	var result any
	var err error
	if s.ctx.Err() == nil {
		result, err = s.handle(req.Method, req.Params)
	}
	if req.ID == nil {
		return
	}
	reply := object{"id": req.ID, "result": result}
	if s.ctx.Err() != nil {
		delete(reply, "result")
		reply["error"] = object{"code": -32800, "message": "request cancelled"}
	} else if err != nil {
		delete(reply, "result")
		code := -32602
		if err == unknown {
			code = -32601
		}
		reply["error"] = object{"code": code, "message": err.Error()}
	}
	s.send(reply)
}

var unknown = fmt.Errorf("method not found")

func filePath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Host != "" {
		return ""
	}
	p := u.Path
	if runtime.GOOS == "windows" && len(p) >= 3 && p[0] == '/' && p[2] == ':' &&
		(p[1] >= 'A' && p[1] <= 'Z' || p[1] >= 'a' && p[1] <= 'z') {
		p = p[1:]
	}
	p = filepath.FromSlash(p)
	if !filepath.IsAbs(p) {
		return ""
	}
	return filepath.Clean(p)
}
func uriOf(file string) string {
	p := filepath.ToSlash(file)
	if !strings.HasPrefix(p, "/") {
		p = "/" + p
	}
	return (&url.URL{Scheme: "file", Path: p}).String()
}
func units(s string) int { return len(utf16.Encode([]rune(s))) }
func at(text string, offset int) position {
	s := text[:min(len(text), max(0, offset))]
	return position{strings.Count(s, "\n"), units(s[strings.LastIndexByte(s, '\n')+1:])}
}

// offsetAt converts an LSP UTF-16 position into a byte offset in text.
func offsetAt(text string, p position) int {
	if p.Line < 0 || p.Character < 0 {
		return 0
	}
	lineStart := 0
	for line := 0; line < p.Line; line++ {
		i := strings.IndexByte(text[lineStart:], '\n')
		if i < 0 {
			return len(text)
		}
		lineStart += i + 1
	}
	idx, units := lineStart, 0
	for idx < len(text) && text[idx] != '\n' && units < p.Character {
		r, size := utf8.DecodeRuneInString(text[idx:])
		width := len(utf16.Encode([]rune{r}))
		if units+width > p.Character {
			break
		}
		units += width
		idx += size
	}
	return idx
}

func (s *server) publish(doc document, issues []object) {
	s.send(object{"method": "textDocument/publishDiagnostics", "params": object{"uri": doc.URI, "version": doc.Version, "diagnostics": issues}})
}
func (s *server) diagnose() {
	if s.ctx != nil && s.ctx.Err() != nil {
		return
	}
	overlay := map[string][]byte{}
	for file, d := range s.docs {
		overlay[file] = []byte(d.Text)
	}
	reports := map[string][]object{}
	external := map[string]string{}
	linesByFile := map[string][]string{}
	s.lintFixes = make(map[string]map[diagnosticInfo]lintFix)
	s.fixes = make(map[string]map[diagnosticInfo]compiler.ErrorFixes)
	seen := map[string]bool{}
	checked := map[string]bool{}
	files := make([]string, 0, len(s.docs))
	for file := range s.docs {
		files = append(files, file)
	}
	slices.Sort(files)
	for _, file := range files {
		if s.ctx != nil && s.ctx.Err() != nil {
			return
		}
		dir := filepath.Dir(file)
		if checked[dir] {
			continue
		}
		covered, err := s.checker.CheckDocument(file, overlay)
		checked[dir] = covered
		if err == nil {
			if os.Getenv("GOFA_LINT") == "1" {
				s.reportLints(reports, s.checker.Lints)
			}
			continue
		}
		for _, p := range compiler.Diagnostics(err) {
			target := file
			if _, ok := s.docs[p.File]; ok {
				target = p.File
			} else if filepath.IsAbs(p.File) && strings.HasSuffix(p.File, ".gofa") {
				if _, ok := external[p.File]; !ok {
					if data, readErr := os.ReadFile(p.File); readErr == nil {
						external[p.File] = string(data)
					}
				}
				if _, ok := external[p.File]; ok {
					target = p.File
				} else {
					p.Message = err.Error()
					p.Line, p.Column = 1, 1
				}
			} else if p.File != "" && p.File != file {
				p.Message = err.Error()
				p.Line = 1
				p.Column = 1
			}
			key := fmt.Sprintf("%s:%d:%d:%s:%s", target, p.Line, p.Column, p.Code, p.Message)
			if seen[key] {
				continue
			}
			seen[key] = true
			lines := linesByFile[target]
			if lines == nil {
				text := s.docs[target].Text
				if src, ok := external[target]; ok {
					text = src
				}
				lines = strings.Split(text, "\n")
				linesByFile[target] = lines
			}
			l := min(len(lines)-1, max(0, p.Line-1))
			lineText := lines[l]
			chars := []rune(lineText)
			colRunes := min(len(chars), max(0, p.Column-1))
			col := units(string(chars[:colRunes]))
			width := compiler.Extent(lineText, p.Column)
			endRune := min(len(chars), colRunes+width)
			end := col + units(string(chars[colRunes:endRune]))
			if end <= col {
				end = col + 1
			}
			loc := span{position{l, col}, position{l, end}}
			diagnostic := object{"source": "gofa", "severity": 1, "message": p.Message, "range": loc}
			if p.Code != "" {
				diagnostic["code"] = p.Code
			}
			if target == p.File && p.Code == compiler.CodeUnhandledError {
				if s.fixes[target] == nil {
					s.fixes[target] = make(map[diagnosticInfo]compiler.ErrorFixes)
				}
				key := diagnosticInfo{Code: p.Code, Message: p.Message, Range: loc}
				s.fixes[target][key] = p.ErrorFixes
			}
			reports[target] = append(reports[target], diagnostic)
		}
	}
	// Disk diagnostics have no editor version. Clear old reports even when
	// the last importing document closes.
	for file := range s.external {
		if _, open := s.docs[file]; !open && reports[file] == nil {
			s.send(object{"method": "textDocument/publishDiagnostics", "params": object{"uri": uriOf(file), "diagnostics": []object{}}})
		}
	}
	s.external = map[string]bool{}
	for file := range external {
		s.external[file] = true
		s.send(object{"method": "textDocument/publishDiagnostics", "params": object{"uri": uriOf(file), "diagnostics": reports[file]}})
	}
	for file, d := range s.docs {
		// Drop results computed for a document that changed while checking.
		if current, ok := s.docs[file]; !ok || current.Version != d.Version {
			continue
		}
		issues := reports[file]
		if issues == nil {
			issues = []object{}
		}
		s.publish(d, issues)
	}
}
func (s *server) handle(method string, p params) (any, error) {
	if s.shutdown {
		return nil, fmt.Errorf("server shut down")
	}
	switch method {
	case "initialize":
		return object{"serverInfo": object{"name": "gofa", "version": version.LSP}, "capabilities": object{
			"textDocumentSync": object{"openClose": true, "change": 1, "save": true},
			"positionEncoding": "utf-16", "documentFormattingProvider": true,
			"completionProvider": object{"triggerCharacters": []string{"."}},
			"codeActionProvider": true, "codeLensProvider": object{"resolveProvider": false},
			"definitionProvider": true, "hoverProvider": true, "referencesProvider": true,
			"renameProvider": object{"prepareProvider": true}, "documentSymbolProvider": true, "workspaceSymbolProvider": true,
		}}, nil
	case "shutdown":
		s.shutdown = true
		return nil, nil
	case "initialized", "$/cancelRequest":
		return nil, nil
	case "gofa/watchRoots":
		files := make([]string, 0, len(s.docs))
		for path := range s.docs {
			files = append(files, path)
		}
		return compiler.GoWatchRoots(s.ctx, files), nil
	case "workspace/didChangeWatchedFiles":
		s.checker.Reset()
		s.indexCache = nil
		s.diagnose()
		return nil, nil
	}
	file := filePath(p.TextDocument.URI)
	if method == "workspace/symbol" {
		for path := range s.docs {
			file = path
			break
		}
		if file == "" {
			return []object{}, nil
		}
	}
	if file == "" {
		return nil, unknown
	}
	doc := s.docs[file]
	switch method {
	case "textDocument/didOpen":
		s.docs[file] = p.TextDocument
		s.diagnose()
		return nil, nil
	case "textDocument/didChange":
		if len(p.ContentChanges) > 0 && p.TextDocument.Version > doc.Version {
			doc.Text = p.ContentChanges[len(p.ContentChanges)-1].Text
			doc.Version = p.TextDocument.Version
			s.docs[file] = doc
			s.diagnose()
		}
		return nil, nil
	case "textDocument/didSave":
		s.checker.Reset()
		s.diagnose()
		return nil, nil
	case "textDocument/didClose":
		delete(s.docs, file)
		s.publish(doc, []object{})
		s.diagnose()
		return nil, nil
	case "textDocument/formatting":
		b, err := compiler.Format(file, []byte(doc.Text))
		if err != nil {
			return nil, err
		}
		return []object{{"range": span{position{}, at(doc.Text, len(doc.Text))}, "newText": string(b)}}, nil
	case "gofa/isStandalone":
		files, err := compiler.IndependentCommands(filepath.Dir(file))
		if err != nil {
			return false, nil
		}
		for _, script := range files {
			if script == file {
				return true, nil
			}
		}
		return false, nil
	case "textDocument/codeLens":
		items := []object{}
		for _, entry := range compiler.EntryPoints(file, doc.Text) {
			pos := at(doc.Text, entry.Offset)
			for _, action := range []string{"run", "debug"} {
				title := "Run"
				if action == "debug" {
					title = "Debug"
				}
				if entry.TestPattern != "" {
					title += " Test"
				}
				items = append(items, object{"range": span{pos, pos}, "command": object{"title": title, "command": "gofa." + action, "arguments": []any{doc.URI, entry.TestPattern}}})
			}
		}
		return items, nil
	case "textDocument/codeAction":
		return s.codeActions(file, p), nil
	}
	return s.symbolRequest(method, file, p)
}

// Only offer edits for diagnostics still present in the last checked snapshot.
func (s *server) reportLints(reports map[string][]object, items []compiler.Lint) {
	for _, l := range items {
		file := l.Pos.Filename
		doc, ok := s.docs[file]
		start, end := l.Pos.Offset, l.Pos.Offset+l.Width
		if !ok || start < 0 || end > len(doc.Text) || end <= start {
			continue
		}
		loc := span{at(doc.Text, start), at(doc.Text, end)}
		severity := 4
		if l.Code == "gofa.ignored-go-error" {
			severity = 2
		}
		reports[file] = append(reports[file], object{"source": "gofa", "severity": severity, "message": l.Message, "code": l.Code, "range": loc})
		if l.Title != "" {
			if s.lintFixes[file] == nil {
				s.lintFixes[file] = map[diagnosticInfo]lintFix{}
			}
			s.lintFixes[file][diagnosticInfo{l.Code, l.Message, loc}] = lintFix{doc.Version, l.Title, l.Replacement}
		}
	}
}

func (s *server) codeActions(file string, p params) []object {
	actions := []object{}
	for _, d := range p.Context.Diagnostics {
		if fix, ok := s.lintFixes[file][d]; ok && fix.version == s.docs[file].Version {
			actions = append(actions, object{"title": fix.title, "kind": "quickfix", "diagnostics": []diagnosticInfo{d}, "edit": object{"changes": object{uriOf(file): []object{{"range": d.Range, "newText": fix.replacement}}}}})
			continue
		}
		offset := s.fixes[file][d].CatchOffset
		text := s.docs[file].Text
		if offset <= 0 || offset > len(text) || text[offset-1] != ')' {
			continue
		}
		end := at(text, offset)
		actions = append(actions, object{
			"title": "添加 catch 并打印错误", "kind": "quickfix",
			"diagnostics": []object{{"source": "gofa", "code": d.Code, "message": d.Message, "range": d.Range}},
			"edit": object{"changes": object{uriOf(file): []object{
				{"range": span{end, end}, "newText": " catch err { println(err) }"},
			}}},
		})
	}
	return actions
}
