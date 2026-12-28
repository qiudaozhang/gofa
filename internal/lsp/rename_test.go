package lsp

import (
	"bufio"
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gofa/internal/compiler"
)

func TestAmbiguousRenameProtocol(t *testing.T) {
	for _, body := range []string{
		`fn echo(value: int) { println(value) } fn main() { echo(value()) }`,
		`fn echo() { let value = 1 println(value) } fn main() { println(value()) }`,
		`fn main() { println("${value()}") }`,
		`fn echo(value: int) { println(value) } fn main() { echo(value()) println("${value()}") }`,
	} {
		path := filepath.Join(t.TempDir(), "main.gofa")
		code := "fn value() -> int { return 1 }\n" + body
		if err := os.WriteFile(path, []byte(code), 0600); err != nil {
			t.Fatal(err)
		}
		var in, out bytes.Buffer
		sender := server{out: &in}
		for i, method := range []string{"prepareRename", "rename", "references"} {
			sender.send(object{"id": i + 1, "method": "textDocument/" + method, "params": object{"position": position{0, 4}, "newName": "other", "textDocument": object{"uri": uriOf(path)}}})
		}
		if err := Serve(&in, &out); err != nil {
			t.Fatal(err)
		}
		r := bufio.NewReader(&out)
		for i := 1; i <= 3; i++ {
			b, err := read(r)
			var reply struct {
				ID     int
				Result json.RawMessage
				Error  struct{ Message string }
			}
			if err != nil || json.Unmarshal(b, &reply) != nil || reply.ID != i || len(reply.Result) != 0 || !strings.Contains(reply.Error.Message, "ambiguous") {
				t.Errorf("%s: unsafe reply %s (%v)", body, b, err)
			}
		}
	}
}

func TestApplySafeRename(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "main.gofa")
	lib := filepath.Join(root, "lib.gofa")
	files := map[string]string{path: "fn main() { println(\"🍎\", value()) }", lib: "fn value() -> int => 42"}
	for f, src := range files {
		if err := os.WriteFile(f, []byte(src), 0600); err != nil {
			t.Fatal(err)
		}
	}
	s := server{}
	p := params{Position: position{0, 4}, NewName: "answer"}
	reply, err := s.symbolRequest("textDocument/rename", lib, p)
	if err != nil {
		t.Fatal(err)
	}
	changes := reply.(object)["changes"].(map[string][]object)
	if len(changes) != 2 {
		t.Fatalf("missing changes: %v", changes)
	}
	for f, src := range files {
		edits := changes[uriOf(f)]
		if len(edits) != 1 {
			t.Fatal(edits)
		}
		loc := edits[0]["range"].(span)
		start, end := offsetAt(src, loc.Start), offsetAt(src, loc.End)
		if src[start:end] != "value" {
			t.Fatal(loc)
		}
		if err := os.WriteFile(f, []byte(src[:start]+edits[0]["newText"].(string)+src[end:]), 0600); err != nil {
			t.Fatal(err)
		}
	}
	project, err := compiler.NewProject(root, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = project.Load("."); err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = project.Write(dir); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("go", "run", ".")
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off")
	if got, err := cmd.CombinedOutput(); err != nil || string(got) != "🍎 42\n" {
		t.Fatalf("%q %v", got, err)
	}
}
