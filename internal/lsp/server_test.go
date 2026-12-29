package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestProtocol(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "model"), 0755); err != nil {
		t.Fatal(err)
	}
	write := func(path, text string) string {
		file := filepath.Join(root, path)
		if err := os.WriteFile(file, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return uriOf(file)
	}
	write("go.mod", "module demo.local/example\n\ngo 1.23\n")
	model := write("model/box.gofa", "package model\npub fn twice(n: int) -> int => n + n\n")
	prefix := "    println(\"🍎你好\", model."
	code := "import gofa \"model\"\nfn main() {\n" + prefix + "twice(3))\n}\n"
	uri := write("main.gofa", code)
	var input, output bytes.Buffer
	sender := &server{out: &input}
	send := func(id int, method string, p object) {
		m := object{"method": method, "params": p}
		if id > 0 {
			m["id"] = id
		}
		sender.send(m)
	}
	send(1, "initialize", object{})
	send(0, "textDocument/didOpen", object{"textDocument": document{uri, code, 1}})
	for i, method := range []string{"definition", "hover", "completion", "references", "prepareRename", "rename", "formatting", "documentSymbol"} {
		send(i+2, "textDocument/"+method, object{"textDocument": object{"uri": uri}, "position": position{2, units(prefix)}, "newName": "doubleIt", "context": object{"includeDeclaration": true}})
	}
	for i, text := range []string{strings.Replace(code, "twice", "missing", 1), code} {
		send(0, "textDocument/didChange", object{"textDocument": document{URI: uri, Version: i + 2}, "contentChanges": []object{{"text": text}}})
	}
	send(10, "shutdown", object{})
	send(0, "exit", object{})
	if err := Serve(&input, &output); err != nil {
		t.Fatal(err)
	}
	r := bufio.NewReader(&output)
	replies := map[int]string{}
	var diagnostics []string
	for i := 0; i < 13; i++ {
		b, err := read(r)
		if err != nil {
			t.Fatal(err)
		}
		var m struct {
			ID     int
			Result json.RawMessage
			Params json.RawMessage
			Error  any
		}
		if err = json.Unmarshal(b, &m); err != nil || m.Error != nil {
			t.Fatalf("%v %s", err, b)
		}
		if m.ID == 0 {
			diagnostics = append(diagnostics, string(m.Params))
		} else {
			replies[m.ID] = string(m.Result)
		}
	}
	for i, expected := range map[int]string{1: "utf-16", 2: model, 3: "pub fn twice", 4: "twice", 5: model, 6: fmt.Sprintf("\"character\":%d", units(prefix)), 7: "doubleIt", 8: "newText", 9: "main", 10: "null"} {
		if !strings.Contains(replies[i], expected) {
			t.Errorf("response %d: %s", i, replies[i])
		}
	}
	if len(diagnostics) != 3 || !strings.Contains(diagnostics[0], "\"diagnostics\":[]") || !strings.Contains(diagnostics[1], "missing") && !strings.Contains(diagnostics[1], "Missing") || !strings.Contains(diagnostics[2], "\"diagnostics\":[]") {
		t.Fatal(diagnostics)
	}
}

func TestHoverInferredTypeInfo(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo.local/hover\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "main.gofa")
	text := `struct Task {
    title: string
}
fn maybe() -> Task? => Task { title: "x" }
fn main() {
    let task = Task { title: "x" }
    if let t = maybe() {
        println(task.title, t.title)
    }
}
`
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := server{out: &out, docs: map[string]document{file: {URI: uriOf(file), Text: text, Version: 1}}}
	line := strings.Split(text, "\n")[7]
	col := strings.Index(line, "task.title") + len("task.")
	got, err := s.symbolRequest("textDocument/hover", file, params{
		TextDocument: document{URI: uriOf(file)},
		Position:     position{Line: 7, Character: col},
	})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(got)
	if !strings.Contains(string(data), "type: string") {
		t.Fatalf("hover = %s", data)
	}
}

func TestMultipleDiagnostics(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.gofa")
	code := "fn main() {\n    missingOne()\n    missingTwo()\n}\n"
	if err := os.WriteFile(path, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo.local/multi\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	s := server{out: &output, docs: map[string]document{path: {URI: uriOf(path), Text: code, Version: 1}}}
	s.diagnose()
	body, err := read(bufio.NewReader(&output))
	if err != nil {
		t.Fatal(err)
	}
	var message struct {
		Params struct {
			Diagnostics []struct {
				Message string
			}
		}
	}
	if err := json.Unmarshal(body, &message); err != nil {
		t.Fatal(err)
	}
	if len(message.Params.Diagnostics) != 2 {
		t.Fatalf("got %d diagnostics: %s", len(message.Params.Diagnostics), body)
	}
	if !strings.Contains(message.Params.Diagnostics[0].Message, "missingOne") ||
		!strings.Contains(message.Params.Diagnostics[1].Message, "missingTwo") {
		t.Fatalf("unexpected diagnostics: %s", body)
	}
}

func TestMultipleTypeDiagnostics(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.gofa")
	code := "fn main() {\n    println(1 + true)\n    let x: int = \"bad\"\n}\n"
	if err := os.WriteFile(path, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo.local/types\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	var output bytes.Buffer
	s := server{out: &output, docs: map[string]document{path: {URI: uriOf(path), Text: code, Version: 1}}}
	s.diagnose()
	body, err := read(bufio.NewReader(&output))
	if err != nil {
		t.Fatal(err)
	}
	var message struct {
		Params struct {
			Diagnostics []struct {
				Message string
				Code    string
			}
		}
	}
	if err := json.Unmarshal(body, &message); err != nil {
		t.Fatal(err)
	}
	if len(message.Params.Diagnostics) != 2 {
		t.Fatalf("got %d diagnostics: %s", len(message.Params.Diagnostics), body)
	}
	if !strings.Contains(message.Params.Diagnostics[0].Message, "cannot use bool as int") ||
		!strings.Contains(message.Params.Diagnostics[1].Message, "cannot use string as int") {
		t.Fatalf("unexpected diagnostics: %s", body)
	}
	for _, d := range message.Params.Diagnostics {
		if d.Code != "gofa.semantic-error" {
			t.Fatalf("diagnostic code = %q, want gofa.semantic-error: %s", d.Code, body)
		}
	}
}

func TestGofaMemberCompletionOnIncompleteBuffer(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo.local/member\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "main.gofa")
	text := `struct Task {
    title: string
    priority: int
    fn label() -> string => self.title
}
fn main() {
    let task = Task { title: "x", priority: 1 }
    task.
}
`
	if err := os.WriteFile(file, []byte(text), 0600); err != nil {
		t.Fatal(err)
	}
	s := server{docs: map[string]document{file: {URI: uriOf(file), Text: text, Version: 1}}}
	line := "    task."
	result, err := s.symbolRequest("textDocument/completion", file, params{Position: position{7, units(line)}})
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(result)
	for _, want := range []string{"title", "priority", "label", "fn label() -> string"} {
		if !strings.Contains(got, want) {
			t.Fatalf("completion missing %q: %s", want, got)
		}
	}
}

func TestGoCompletionOnIncompleteBuffer(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "main.gofa")
	doc := document{URI: uriOf(file), Text: "import \"strconv\" as conv\nfn main() {\nconv.\n}"}
	s := server{docs: map[string]document{file: doc}}
	result, err := s.symbolRequest("textDocument/completion", file, params{Position: position{2, 5}})
	if err != nil || !strings.Contains(fmt.Sprint(result), "Atoi") {
		t.Fatalf("%v %v", err, result)
	}
}

func TestStdCompletionOnIncompleteBuffer(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo.local/stdcomplete\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "main.gofa")
	code := "import std \"text\" as txt\nfn main() {\n    println(txt.trimSpace(\" x \"))\n    txt.\n}\n"
	if err := os.WriteFile(file, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	s := server{docs: map[string]document{file: {URI: uriOf(file), Text: code, Version: 1}}}
	result, err := s.symbolRequest("textDocument/completion", file, params{Position: position{3, 8}})
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(result)
	for _, want := range []string{"trimSpace", "splitLines", "CutResult", "fn trimSpace(value: string) -> string", "struct CutResult"} {
		if !strings.Contains(got, want) {
			t.Fatalf("std completion missing %q: %s", want, got)
		}
	}
	hover, err := s.symbolRequest("textDocument/hover", file, params{Position: position{2, 18}})
	if err != nil || !strings.Contains(fmt.Sprint(hover), "fn trimSpace(value: string) -> string") {
		t.Fatalf("std hover: %v %v", err, hover)
	}
}

func TestStdM18PackagesCompletionAndHover(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module demo.local/stdm18\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(root, "main.gofa")
	code := "import std \"json\" as j\nimport std \"context\" as ctx\nfn main() {\n    let data = try j.parse(\"{}\")\n    println(j.typeName(data))\n    let cancel = try ctx.withCancel(ctx.background())\n    ctx.stop(cancel)\n    j.\n}\n"
	if err := os.WriteFile(file, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	s := server{docs: map[string]document{file: {URI: uriOf(file), Text: code, Version: 1}}}
	result, err := s.symbolRequest("textDocument/completion", file, params{Position: position{7, 6}})
	if err != nil {
		t.Fatal(err)
	}
	got := fmt.Sprint(result)
	for _, want := range []string{"Value", "parse", "encode", "objectValue", "fn parse(text: string) -> Value throws", "enum Value"} {
		if !strings.Contains(got, want) {
			t.Fatalf("m18 std completion missing %q: %s", want, got)
		}
	}
	hover, err := s.symbolRequest("textDocument/hover", file, params{Position: position{4, 16}})
	if err != nil || !strings.Contains(fmt.Sprint(hover), "fn typeName(value: Value) -> string") {
		t.Fatalf("json hover: %v %v", err, hover)
	}
	hover, err = s.symbolRequest("textDocument/hover", file, params{Position: position{5, 27}})
	if err != nil || !strings.Contains(fmt.Sprint(hover), "fn withCancel(parent: Context) -> Cancel throws") {
		t.Fatalf("context hover: %v %v", err, hover)
	}
}
