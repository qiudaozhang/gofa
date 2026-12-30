package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"

	"gofa/internal/compiler"
)

type publishedDiagnostic struct {
	URI         string
	Version     int
	Diagnostics []struct {
		Code    string `json:"code"`
		Message string `json:"message"`
		Range   span   `json:"range"`
	} `json:"diagnostics"`
	Raw json.RawMessage
}

func readPublished(t *testing.T, r *bufio.Reader, out string) publishedDiagnostic {
	t.Helper()
	body, err := read(r)
	if err != nil {
		t.Fatalf("read diagnostic: %v (%s)", err, out)
	}
	var msg struct {
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
	}
	if err := json.Unmarshal(body, &msg); err != nil {
		t.Fatal(err)
	}
	if msg.Method != "textDocument/publishDiagnostics" {
		t.Fatalf("expected publishDiagnostics, got %s: %s", msg.Method, body)
	}
	var d publishedDiagnostic
	if err := json.Unmarshal(msg.Params, &d); err != nil {
		t.Fatal(err)
	}
	d.Raw = msg.Params
	return d
}

func TestDiagnosticRangeAndCodeAction(t *testing.T) {
	root := t.TempDir()
	file := filepath.Join(root, "main.gofa")
	code := "fn risky() throws {}\nfn main() {\n    risky()\n}\n"
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/actions\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(code), 0600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	s := server{out: &out, docs: map[string]document{}}
	doc := document{URI: uriOf(file), Text: code, Version: 1}
	if _, err := s.handle("textDocument/didOpen", params{TextDocument: doc}); err != nil {
		t.Fatal(err)
	}
	diag := readPublished(t, bufio.NewReader(&out), out.String())
	if len(diag.Diagnostics) != 1 {
		t.Fatalf("diagnostics = %s", diag.Raw)
	}
	d := diag.Diagnostics[0]
	if d.Code != "gofa.unhandled-error" || !strings.Contains(d.Message, "unhandled error") {
		t.Fatalf("diagnostic = %+v", d)
	}
	if d.Range != (span{position{2, 4}, position{2, 9}}) {
		t.Fatalf("range = %+v, want full risky token on line 2", d.Range)
	}
	result, err := s.handle("textDocument/codeAction", params{
		TextDocument: document{URI: uriOf(file)},
		Range:        d.Range,
		Context: struct {
			IncludeDeclaration bool
			Diagnostics        []diagnosticInfo
		}{Diagnostics: []diagnosticInfo{{Code: d.Code, Message: d.Message, Range: d.Range}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	actions := result.([]object)
	if len(actions) != 1 {
		t.Fatalf("code actions = %+v", actions)
	}
	first := actions[0]
	if first["title"] == "" || first["kind"] != "quickfix" {
		t.Fatalf("action = %+v", first)
	}
	edit := first["edit"].(object)["changes"].(object)[uriOf(file)].([]object)[0]
	if edit["newText"] != " catch err { println(err) }" {
		t.Fatalf("quick fix edit = %+v", edit)
	}
	rng := edit["range"].(span)
	// Apply the client edit and verify the fixed document is accepted.
	offset := offsetAt(code, rng.Start)
	fixed := code[:offset] + edit["newText"].(string) + code[offset:]
	out.Reset()
	doc.Text, doc.Version = fixed, 2
	if _, err := s.handle("textDocument/didChange", params{
		TextDocument:   document{URI: uriOf(file), Version: 2},
		ContentChanges: []struct{ Text string }{{Text: fixed}},
	}); err != nil {
		t.Fatal(err)
	}
	clear := readPublished(t, bufio.NewReader(&out), out.String())
	if clear.Version != 2 || len(clear.Diagnostics) != 0 {
		t.Fatalf("after quick fix: %s", clear.Raw)
	}
	stale := params{}
	stale.Context.Diagnostics = []diagnosticInfo{diagnosticInfo(d)}
	if got := s.codeActions(file, stale); len(got) != 0 {
		t.Fatalf("offered obsolete fix: %v", got)
	}
	// Catch is offered as an alternative for a throwing call used as a
	// statement, even when the enclosing function does not declare throws.
	code2 := "fn risky() throws {}\nfn main() {\n    discard risky()\n}\n"
	file2 := filepath.Join(root, "discard.gofa")
	if err := os.WriteFile(file2, []byte(code2), 0600); err != nil {
		t.Fatal(err)
	}
	out.Reset()
	doc2 := document{URI: uriOf(file2), Text: code2, Version: 1}
	if _, err := s.handle("textDocument/didOpen", params{TextDocument: doc2}); err != nil {
		t.Fatal(err)
	}
	readPublished(t, bufio.NewReader(&out), out.String())
	result, err = s.handle("textDocument/codeAction", params{
		TextDocument: document{URI: uriOf(file2)},
		Context: struct {
			IncludeDeclaration bool
			Diagnostics        []diagnosticInfo
		}{Diagnostics: []diagnosticInfo{{Code: "gofa.unhandled-error", Message: "unhandled error from risky; declare throws or use a catch block", Range: span{position{2, 12}, position{2, 17}}}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	actions = result.([]object)
	if len(actions) != 1 {
		t.Fatalf("non-throwing caller should offer catch: %v", actions)
	}
	second := actions[0]["edit"].(object)["changes"].(object)[uriOf(file2)].([]object)[0]
	if second["newText"] != " catch err { println(err) }" || second["range"] != (span{position{2, 19}, position{2, 19}}) {
		t.Fatalf("catch fix = %+v", second)
	}
}

func TestIndexRescansOnlyChangedFile(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/index\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "lib"), 0755); err != nil {
		t.Fatal(err)
	}
	mainFile := filepath.Join(root, "main.gofa")
	libFile := filepath.Join(root, "lib", "lib.gofa")
	otherFile := filepath.Join(root, "other.gofa")
	mainText := "import gofa \"lib\"\nfn main() { println(lib.value()) }\n"
	libText := "package lib\npub fn value() -> int => 1\n"
	otherText := "fn other() -> int => 2\n"
	for path, text := range map[string]string{mainFile: mainText, libFile: libText, otherFile: otherText} {
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := server{docs: map[string]document{mainFile: {URI: uriOf(mainFile), Text: mainText, Version: 1}}}
	if _, err := s.symbolRequest("textDocument/documentSymbol", mainFile, params{TextDocument: document{URI: uriOf(mainFile)}}); err != nil {
		t.Fatal(err)
	}
	first := s.indexScans
	if first != 3 {
		t.Fatalf("first index scanned %d files, want 3", first)
	}
	if _, err := s.symbolRequest("textDocument/documentSymbol", mainFile, params{TextDocument: document{URI: uriOf(mainFile)}}); err != nil {
		t.Fatal(err)
	}
	if s.indexScans != first {
		t.Fatalf("unchanged request rescanned: %d -> %d", first, s.indexScans)
	}
	// Changing an unsaved overlay rescans only that document.
	mainText = "import gofa \"lib\"\nfn main() { println(lib.value() + 1) }\n"
	s.docs[mainFile] = document{URI: uriOf(mainFile), Text: mainText, Version: 2}
	if _, err := s.symbolRequest("textDocument/documentSymbol", mainFile, params{TextDocument: document{URI: uriOf(mainFile)}}); err != nil {
		t.Fatal(err)
	}
	if s.indexScans != first+1 {
		t.Fatalf("changed overlay rescanned %d files, want 1", s.indexScans-first)
	}
	// A changed disk dependency is picked up while the unchanged overlay stays cached.
	libText = "package lib\npub fn value() -> int => 2\n"
	if err := os.WriteFile(libFile, []byte(libText), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.symbolRequest("textDocument/documentSymbol", mainFile, params{TextDocument: document{URI: uriOf(mainFile)}}); err != nil {
		t.Fatal(err)
	}
	if s.indexScans != first+2 {
		t.Fatalf("changed disk file rescanned %d files, want 1", s.indexScans-(first+1))
	}
}

func TestInterruptedRequestKeepsOverlayAndNewerDiagnostics(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("requires shell fixture")
	}
	root := t.TempDir()
	fixture := t.TempDir()
	realGo, err := exec.LookPath("go")
	if err != nil {
		t.Fatal(err)
	}
	binDir := filepath.Join(root, "fakebin")
	if err := os.MkdirAll(binDir, 0755); err != nil {
		t.Fatal(err)
	}
	block := filepath.Join(fixture, "block")
	started := filepath.Join(fixture, "started")
	script := "#!/bin/sh\nif [ -f \"$GOFA_TEST_BLOCK\" ]; then\n  : > \"$GOFA_TEST_STARTED\"\n  exec sleep 30\nfi\nexec \"$GOFA_TEST_REALGO\" \"$@\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "go"), []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GOFA_TEST_BLOCK", block)
	t.Setenv("GOFA_TEST_STARTED", started)
	t.Setenv("GOFA_TEST_REALGO", realGo)
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GOWORK", "off")

	file := filepath.Join(fixture, "main.gofa")
	if err := os.WriteFile(filepath.Join(fixture, "go.mod"), []byte("module example.org/recover\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	disk := "fn main() {\n    println(\"ok\")\n}\n"
	if err := os.WriteFile(file, []byte(disk), 0600); err != nil {
		t.Fatal(err)
	}
	// A second package on disk is never opened; hovering it triggers an
	// uncached Go metadata query without affecting main's diagnostics.
	if err := os.MkdirAll(filepath.Join(fixture, "slow"), 0755); err != nil {
		t.Fatal(err)
	}
	slowFile := filepath.Join(fixture, "slow", "slow.gofa")
	slowText := "import \"strings\"\nfn main() { println(strings.TrimSpace(\"x\")) }\n"
	if err := os.WriteFile(slowFile, []byte(slowText), 0600); err != nil {
		t.Fatal(err)
	}
	uri := uriOf(file)
	s := newProtocolSession(t)
	s.request("initialize", map[string]any{})
	s.notify("textDocument/didOpen", map[string]any{
		"textDocument": map[string]any{"uri": uri, "languageId": "gofa", "version": 1, "text": disk},
	})
	if d := s.waitDiagnostic(uri, 1); len(d.Diagnostics) != 0 {
		t.Fatalf("initial diagnostics: %s", d.Raw)
	}
	if err := os.WriteFile(block, []byte("1"), 0600); err != nil {
		t.Fatal(err)
	}
	// A Go metadata query stalls in the fake go command; cancel it while it is
	// in flight and immediately edit the unsaved overlay.
	hoverID, hover := s.sendRequest("textDocument/hover", map[string]any{
		"textDocument": map[string]any{"uri": uriOf(slowFile)}, "position": position{1, 29},
	})
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(started); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("slow Go query did not start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	s.notify("$/cancelRequest", map[string]any{"id": hoverID})
	broken := "fn main() {\n    println(missingValue)\n}\n"
	s.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 3},
		"contentChanges": []map[string]any{{"text": broken}},
	})
	resp := s.await(hover)
	if code := responseErrorCode(resp); code != -32800 {
		t.Fatalf("cancelled hover response = %v", resp)
	}
	brokenDiag := s.waitDiagnostic(uri, 3)
	if len(brokenDiag.Diagnostics) == 0 || !strings.Contains(string(brokenDiag.Raw), "missingValue") {
		t.Fatalf("version 3 diagnostics = %s", brokenDiag.Raw)
	}
	if err := os.Remove(block); err != nil {
		t.Fatal(err)
	}
	fixed := "fn main() {\n    let answer = 42\n    println(answer)\n}\n"
	s.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 4},
		"contentChanges": []map[string]any{{"text": fixed}},
	})
	clean := s.waitDiagnostic(uri, 4)
	if len(clean.Diagnostics) != 0 {
		t.Fatalf("version 4 diagnostics = %s", clean.Raw)
	}
	// Hover on a binding that exists only in the unsaved overlay proves the
	// overlay survived cancellation and recovery.
	hoverResp := s.request("textDocument/hover", map[string]any{
		"textDocument": map[string]any{"uri": uri}, "position": position{1, 10},
	})
	raw, _ := json.Marshal(hoverResp["result"])
	if !strings.Contains(string(raw), "int") {
		t.Fatalf("overlay hover after recovery = %s", raw)
	}
	// Late or out-of-order stale didChange versions are ignored.
	before := s.diagnosticCount()
	s.notify("textDocument/didChange", map[string]any{
		"textDocument":   map[string]any{"uri": uri, "version": 2},
		"contentChanges": []map[string]any{{"text": "this is stale"}},
	})
	// A synchronous no-op request flushes the queue so any stale publication
	// would already have been observed.
	s.request("initialize", map[string]any{})
	if s.diagnosticCount() != before {
		t.Fatalf("stale version published diagnostics: %s", summarizeDiagnostics(s.diagnostics()[before:]))
	}
	all := s.diagnostics()
	seen4 := false
	for _, d := range all {
		if d.URI != uri {
			continue
		}
		if d.Version == 4 {
			seen4 = true
			continue
		}
		if seen4 {
			t.Fatalf("older diagnostics published after version 4: %s", string(d.Raw))
		}
	}
}

func TestFiveStepProjectProtocol(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root := t.TempDir()
	app := filepath.Join(root, "app")
	libDir := filepath.Join(app, "lib")
	extDir := filepath.Join(root, "ext")
	mustWriteFile := func(path, text string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	mustWriteFile(filepath.Join(extDir, "go.mod"), "module example.org/ext\n\ngo 1.23\n")
	extFile := filepath.Join(extDir, "ext.go")
	mustWriteFile(extFile, "package ext\nfunc Value() int { return 40 }\n")
	mustWriteFile(filepath.Join(app, "go.mod"), "module example.org/app\n\ngo 1.23\n\nrequire example.org/ext v0.0.0\n\nreplace example.org/ext => ../ext\n")
	libFile := filepath.Join(libDir, "lib.gofa")
	libText := "package lib\npub fn value() -> int => 2\n"
	mustWriteFile(libFile, libText)
	mainFile := filepath.Join(app, "main.gofa")
	mainText := "import \"example.org/ext\"\nimport gofa \"lib\"\nfn main() {\n    println(lib.value() + ext.Value())\n}\n"
	mustWriteFile(mainFile, mainText)

	s := newProtocolSession(t)
	initResp := s.request("initialize", map[string]any{})
	initRaw, _ := json.Marshal(initResp["result"])
	if !strings.Contains(string(initRaw), `"codeActionProvider":true`) {
		t.Fatalf("initialize capabilities missing code actions: %s", initRaw)
	}
	s.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uriOf(libFile), "languageId": "gofa", "version": 1, "text": libText}})
	s.notify("textDocument/didOpen", map[string]any{"textDocument": map[string]any{"uri": uriOf(mainFile), "languageId": "gofa", "version": 1, "text": mainText}})
	if d := s.waitDiagnostic(uriOf(mainFile), 1); len(d.Diagnostics) != 0 {
		t.Fatalf("new project diagnostics: %s", d.Raw)
	}

	// Step 2: cross-package rename in unsaved overlays.
	renameResp := s.request("textDocument/rename", map[string]any{
		"textDocument": map[string]any{"uri": uriOf(libFile)},
		"position":     position{1, 9},
		"newName":      "total",
	})
	raw, _ := json.Marshal(renameResp["result"])
	var workspaceEdit struct {
		Changes map[string][]struct {
			Range   span   `json:"range"`
			NewText string `json:"newText"`
		} `json:"changes"`
	}
	if err := json.Unmarshal(raw, &workspaceEdit); err != nil {
		t.Fatalf("rename result %s: %v", raw, err)
	}
	apply := func(text string, edits []struct {
		Range   span   `json:"range"`
		NewText string `json:"newText"`
	}) string {
		type spanEdit struct {
			start, end int
			text       string
		}
		list := make([]spanEdit, len(edits))
		for i, e := range edits {
			list[i] = spanEdit{offsetAt(text, e.Range.Start), offsetAt(text, e.Range.End), e.NewText}
		}
		sort.Slice(list, func(i, j int) bool { return list[i].start > list[j].start })
		for _, e := range list {
			text = text[:e.start] + e.text + text[e.end:]
		}
		return text
	}
	libEdits := workspaceEdit.Changes[uriOf(libFile)]
	mainEdits := workspaceEdit.Changes[uriOf(mainFile)]
	if len(libEdits) != 1 || len(mainEdits) != 1 {
		t.Fatalf("cross-package rename edits: %s", raw)
	}
	libText = apply(libText, libEdits)
	mainText = apply(mainText, mainEdits)
	if !strings.Contains(libText, "pub fn total") || !strings.Contains(mainText, "lib.total()") {
		t.Fatalf("rename texts: lib=%q main=%q", libText, mainText)
	}
	s.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uriOf(libFile), "version": 2}, "contentChanges": []map[string]any{{"text": libText}}})
	s.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uriOf(mainFile), "version": 2}, "contentChanges": []map[string]any{{"text": mainText}}})
	if d := s.waitDiagnostic(uriOf(mainFile), 2); len(d.Diagnostics) != 0 {
		t.Fatalf("after rename: %s", d.Raw)
	}

	// Step 3: change the external Go dependency and notify the watched file.
	marker := s.diagnosticCount()
	mustWriteFile(extFile, "package ext\nfunc Value() string { return \"forty\" }\n")
	s.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []map[string]any{{"uri": uriOf(extFile), "type": 2}}})
	depDiag := s.waitNewDiagnostic(uriOf(mainFile), marker, func(d publishedDiagnostic) bool {
		return strings.Contains(string(d.Raw), "cannot use")
	})
	if len(depDiag.Diagnostics) == 0 || !strings.Contains(string(depDiag.Raw), "gofa.semantic-error") {
		t.Fatalf("external dependency diagnostic: %s", depDiag.Raw)
	}

	// Step 4: introduce a second type error in the unsaved overlay.
	mainV3 := "import \"example.org/ext\"\nimport gofa \"lib\"\nfn main() {\n    let broken: string = 1\n    println(lib.total() + ext.Value())\n}\n"
	s.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uriOf(mainFile), "version": 3}, "contentChanges": []map[string]any{{"text": mainV3}}})
	v3 := s.waitDiagnostic(uriOf(mainFile), 3)
	if len(v3.Diagnostics) < 2 || !strings.Contains(string(v3.Raw), "broken") && !strings.Contains(string(v3.Raw), "cannot use") {
		t.Fatalf("type error diagnostics: %s", v3.Raw)
	}
	if !strings.Contains(string(v3.Raw), "gofa.semantic-error") {
		t.Fatalf("missing gofa.semantic-error diagnostic: %s", v3.Raw)
	}

	// Step 5: fix the dependency and overlay, then compile and run the project.
	mustWriteFile(extFile, "package ext\nfunc Value() int { return 7 }\n")
	s.notify("workspace/didChangeWatchedFiles", map[string]any{"changes": []map[string]any{{"uri": uriOf(extFile), "type": 2}}})
	mainFixed := "import \"example.org/ext\"\nimport gofa \"lib\"\nfn main() {\n    println(lib.total() + ext.Value())\n}\n"
	s.notify("textDocument/didChange", map[string]any{"textDocument": map[string]any{"uri": uriOf(mainFile), "version": 4}, "contentChanges": []map[string]any{{"text": mainFixed}}})
	if d := s.waitDiagnostic(uriOf(mainFile), 4); len(d.Diagnostics) != 0 {
		t.Fatalf("after fix: %s", d.Raw)
	}
	// Simulate saving the renamed/fixed overlays and run the resulting project.
	mustWriteFile(libFile, libText)
	mustWriteFile(mainFile, mainFixed)
	p, err := compiler.NewProject(app, false)
	if err != nil {
		t.Fatal(err)
	}
	if err := p.Load("."); err != nil {
		t.Fatal(err)
	}
	gen := t.TempDir()
	if err := p.Write(gen); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = gen
	cmd.Env = os.Environ()
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "9\n" {
		t.Fatalf("final run: %v %q", err, out)
	}
}

func TestQuickFixInValueContext(t *testing.T) {
	file := filepath.Join(t.TempDir(), "main.gofa")
	code := "fn risky() -> int throws { return 1 }\nfn main() { let n = risky() println(n) }\n"
	var out bytes.Buffer
	s := server{out: &out, docs: map[string]document{file: {URI: uriOf(file), Text: code, Version: 1}}}
	s.diagnose()
	report := readPublished(t, bufio.NewReader(&out), out.String())
	if len(report.Diagnostics) != 1 {
		t.Fatal(string(report.Raw))
	}
	p := params{}
	p.Context.Diagnostics = []diagnosticInfo{diagnosticInfo(report.Diagnostics[0])}
	fixes := s.codeActions(file, p)
	if len(fixes) != 0 {
		t.Fatalf("unexpected value fixes: %v", fixes)
	}
	fixed := strings.Replace(code, "fn main()", "fn main() throws", 1)
	out.Reset()
	s.docs[file] = document{URI: uriOf(file), Text: fixed, Version: 2}
	s.diagnose()
	if result := readPublished(t, bufio.NewReader(&out), out.String()); len(result.Diagnostics) != 0 || result.Version != 2 {
		t.Fatalf("after value quick fix: %s", result.Raw)
	}
}

func TestDiagnosticsFollowUnopenedSource(t *testing.T) {
	root := t.TempDir()
	main := filepath.Join(root, "main.gofa")
	other := filepath.Join(root, "other.gofa")
	write := func(file, src string) {
		t.Helper()
		if err := os.WriteFile(file, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(root, "go.mod"), "module example.org/diagnostics\n\ngo 1.23\n")
	code := "import \"fmt\"\nfn main() throws { fmt.Println(value()) }\n"
	write(main, code)
	write(other, "fn value() -> int {\n return missing()\n}\n")
	var out bytes.Buffer
	s := server{out: &out, docs: map[string]document{main: {URI: uriOf(main), Text: code, Version: 1}}}
	s.diagnose()
	r := bufio.NewReader(&out)
	dep := readPublished(t, r, out.String())
	entry := readPublished(t, r, out.String())
	if dep.URI != uriOf(other) || len(dep.Diagnostics) == 0 || dep.Diagnostics[0].Range.Start.Line != 1 || entry.URI != uriOf(main) || len(entry.Diagnostics) != 0 {
		t.Fatalf("%s / %s", dep.Raw, entry.Raw)
	}
	write(other, "fn value() -> int => 1\n")
	s.diagnose()
	clear := readPublished(t, r, out.String())
	if clear.URI != uriOf(other) || len(clear.Diagnostics) != 0 {
		t.Fatal(string(clear.Raw))
	}
}

func TestTestCodeLens(t *testing.T) {
	file := filepath.Join(t.TempDir(), "suite_test.gofa")
	s := server{docs: map[string]document{file: {Text: "// test \"ignored\" {}\ntest \"费用 / A+B\" { assert true }"}}}
	reply, err := s.handle("textDocument/codeLens", params{TextDocument: document{URI: uriOf(file)}})
	if err != nil {
		t.Fatal(err)
	}
	items := reply.([]object)
	if len(items) != 2 || items[0]["range"].(span).Start.Line != 1 || items[1]["command"].(object)["arguments"].([]any)[1] != `^费用 / A\+B$` {
		t.Fatal(items)
	}
}
