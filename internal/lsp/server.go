// Package lsp implements Gofa's stdio language server. All positions on the
// wire are UTF-16 code units. Source slices and the lexer use UTF-8 offsets.
package lsp

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"unicode/utf16"
	"unicode/utf8"

	"gofa/internal/compiler"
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
	TextDocument   document
	Position       position
	ContentChanges []struct{ Text string }
	NewName, Query string
	Context        struct{ IncludeDeclaration bool }
}
type request struct {
	ID     json.RawMessage
	Method string
	Params params
}
type server struct {
	out      io.Writer
	docs     map[string]document
	checker  compiler.Checker
	shutdown bool
}

func read(r *bufio.Reader) ([]byte, error) {
	size := -1
	for {
		line, err := r.ReadString('\n')
		if err != nil {
			return nil, err
		}
		line = strings.TrimSpace(line)
		if line == "" {
			break
		}
		k, v, _ := strings.Cut(line, ":")
		if strings.EqualFold(k, "Content-Length") {
			size, err = strconv.Atoi(strings.TrimSpace(v))
			if err != nil {
				return nil, err
			}
		}
	}
	if size < 0 || size > 32<<20 {
		return nil, fmt.Errorf("invalid LSP message size")
	}
	body := make([]byte, size)
	_, err := io.ReadFull(r, body)
	return body, err
}
func (s *server) send(msg object) {
	msg["jsonrpc"] = "2.0"
	b, _ := json.Marshal(msg)
	fmt.Fprintf(s.out, "Content-Length: %d\r\n\r\n%s", len(b), b)
}
func Serve(in io.Reader, out io.Writer) error {
	r := bufio.NewReader(in)
	s := server{out: out, docs: map[string]document{}}
	for {
		body, err := read(r)
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return err
		}
		var req request
		if json.Unmarshal(body, &req) != nil {
			s.send(object{"id": nil, "error": object{"code": -32700, "message": "invalid JSON"}})
			continue
		}
		if req.Method == "exit" {
			return nil
		}
		result, err := s.handle(req.Method, req.Params)
		if req.ID == nil {
			continue
		}
		reply := object{"id": req.ID, "result": result}
		if err != nil {
			delete(reply, "result")
			code := -32602
			if err == unknown {
				code = -32601
			}
			reply["error"] = object{"code": code, "message": err.Error()}
		}
		s.send(reply)
	}
}

var unknown = fmt.Errorf("method not found")

func filePath(uri string) string {
	u, err := url.Parse(uri)
	if err != nil || u.Scheme != "file" || u.Host != "" || !filepath.IsAbs(u.Path) {
		return ""
	}
	return filepath.Clean(filepath.FromSlash(u.Path))
}
func uriOf(file string) string {
	return (&url.URL{Scheme: "file", Path: filepath.ToSlash(file)}).String()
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
	overlay := map[string][]byte{}
	for file, d := range s.docs {
		overlay[file] = []byte(d.Text)
	}
	reports := map[string][]object{}
	seen := map[string]bool{}
	for file := range s.docs {
		err := s.checker.Check(file, overlay)
		if err == nil {
			continue
		}
		for _, p := range compiler.Diagnostics(err) {
			target := file
			if _, ok := s.docs[p.File]; ok {
				target = p.File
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
			lines := strings.Split(s.docs[target].Text, "\n")
			l := min(len(lines)-1, max(0, p.Line-1))
			chars := []rune(lines[l])
			col := units(string(chars[:min(len(chars), max(0, p.Column-1))]))
			reports[target] = append(reports[target], object{"source": "gofa", "code": p.Code, "severity": 1, "message": p.Message, "range": span{position{l, col}, position{l, col + 1}}})
		}
	}
	for file, d := range s.docs {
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
		return object{"serverInfo": object{"name": "gofa", "version": "0.5.0"}, "capabilities": object{
			"textDocumentSync": object{"openClose": true, "change": 1, "save": true},
			"positionEncoding": "utf-16", "documentFormattingProvider": true,
			"completionProvider": object{"triggerCharacters": []string{"."}},
			"definitionProvider": true, "hoverProvider": true, "referencesProvider": true,
			"renameProvider": object{"prepareProvider": true}, "documentSymbolProvider": true, "workspaceSymbolProvider": true,
		}}, nil
	case "shutdown":
		s.shutdown = true
		return nil, nil
	case "initialized", "$/cancelRequest":
		return nil, nil
	case "workspace/didChangeWatchedFiles":
		s.checker.Reset()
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
	}
	return s.symbolRequest(method, file, p)
}
