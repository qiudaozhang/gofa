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

func TestResolvedRenameProtocol(t *testing.T) {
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
			if err != nil || json.Unmarshal(b, &reply) != nil || reply.ID != i || len(reply.Result) == 0 || reply.Error.Message != "" {
				t.Fatalf("%s: unexpected reply %s (%v)", body, b, err)
			}
			count := strings.Count(body, "value()")
			switch i {
			case 1:
				var loc span
				if json.Unmarshal(reply.Result, &loc) != nil || loc != (span{position{0, 3}, position{0, 8}}) {
					t.Fatal(string(b))
				}
			case 2:
				var edit struct {
					Changes map[string][]struct {
						Range   span
						NewText string
					}
				}
				if json.Unmarshal(reply.Result, &edit) != nil || len(edit.Changes[uriOf(path)]) != count+1 {
					t.Fatal(string(b))
				}
				for _, change := range edit.Changes[uriOf(path)] {
					start := offsetAt(code, change.Range.Start)
					if !strings.HasPrefix(code[start:], "value()") || offsetAt(code, change.Range.End) != start+5 || change.NewText != "other" {
						t.Fatal(string(b))
					}
				}
			case 3:
				var refs []struct{ Range span }
				if json.Unmarshal(reply.Result, &refs) != nil || len(refs) != count {
					t.Fatal(string(b))
				}
				for _, ref := range refs {
					if ref.Range.Start.Line != 1 || !strings.HasPrefix(code[offsetAt(code, ref.Range.Start):], "value()") {
						t.Fatal(string(b))
					}
				}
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

func TestLocalBindings(t *testing.T) {
	for _, tc := range []struct {
		name, code, needle string
		count              int
	}{
		{"parameter", `fn echo(value: int) { println("🍎中文\n\u0041${value}") } fn main(){echo(1)}`, "value}", 2},
		{"shadow", `fn main(){let value=1 if true{let value=2 println(value)} println(value)}`, "value=2", 2},
		{"destructure", `fn main(){let m: Map<string,int>={} let (value,ok)=m.getEntry("x") println(value,ok)}`, "value,", 2},
		{"lambda", `fn main(){let value=2 println([1].map(value => value*value),value)}`, "value =>", 3},
		{"pattern", `enum E{Some(n:int)} fn main(){println(match E.Some(1){ E.Some(value) if value>0 => "${value}", E.Some(value) => "${value}" })}`, "value>0", 3},
		{"record pattern", `struct Box{value:int} fn main(){let { value }=Box { value: 42 } println(value)}`, "value }", 2},
		{"shorthand", `struct Box{value:int} fn main(){let value=1 println(Box { value })}`, "value=1", 2},
		{"function value", `fn value(n:int)->int=>n fn main(){let f=value println(f(2))}`, "value(", 2},
		{"loop", `fn main(){for value in 1..<3 {println(value)}}`, "value in", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			file := filepath.Join(t.TempDir(), "main.gofa")
			s := server{docs: map[string]document{file: {Text: tc.code}}}
			p := params{Position: at(tc.code, strings.Index(tc.code, tc.needle)), NewName: "renamed"}
			reply, err := s.symbolRequest("textDocument/rename", file, p)
			if err != nil {
				t.Fatal(err)
			}
			edits := reply.(object)["changes"].(map[string][]object)[uriOf(file)]
			if len(edits) != tc.count {
				t.Fatal(edits)
			}
			shorthand := false
			for _, edit := range edits {
				loc := edit["range"].(span)
				start, end := offsetAt(tc.code, loc.Start), offsetAt(tc.code, loc.End)
				if tc.code[start:end] != "value" {
					t.Fatal(edit)
				}
				if tc.name == "shadow" && (start < strings.Index(tc.code, "value=2") || start >= strings.LastIndex(tc.code, "value")) {
					t.Fatal(edit)
				}
				shorthand = shorthand || edit["newText"] == "value: renamed"
			}
			if shorthand != (tc.name == "shorthand" || tc.name == "record pattern") {
				t.Fatal(edits)
			}
		})
	}
}

func TestRenameCallbackFunction(t *testing.T) {
	file := filepath.Join(t.TempDir(), "main.gofa")
	code := `import "fmt"
fn label() -> string => "v"
fn main() { let s: fmt.Stringer = label println(s.String()) }
`
	s := server{docs: map[string]document{file: {Text: code}}}
	p := params{Position: at(code, strings.Index(code, "label")), NewName: "tag"}
	reply, err := s.symbolRequest("textDocument/rename", file, p)
	if err != nil {
		t.Fatal(err)
	}
	edits := reply.(object)["changes"].(map[string][]object)[uriOf(file)]
	if len(edits) != 2 {
		t.Fatal(edits)
	}
	for _, edit := range edits {
		loc := edit["range"].(span)
		start, end := offsetAt(code, loc.Start), offsetAt(code, loc.End)
		if code[start:end] != "label" || edit["newText"] != "tag" {
			t.Fatal(edit)
		}
	}
}

func TestRenameCapture(t *testing.T) {
	for _, code := range []string{
		"fn main(){let x=1 let y=2 println(x,y)}",
		"fn main(){let y=1 if true{let x=2 println(x,y)} println(y)}",
		"fn main(){let x=1 if true{let y=2 println(x,y)} println(x)}",
	} {
		file := filepath.Join(t.TempDir(), "main.gofa")
		s := server{docs: map[string]document{file: {Text: code}}}
		result, err := s.symbolRequest("textDocument/rename", file, params{Position: at(code, strings.Index(code, "x=")), NewName: "y"})
		if err == nil || result != nil {
			t.Fatalf("unsafe rename %s: %v %v", code, result, err)
		}
	}
}

func TestAffectedPackages(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/app\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{"lib", "broken"} {
		if err := os.Mkdir(filepath.Join(root, dir), 0755); err != nil {
			t.Fatal(err)
		}
	}
	lib := filepath.Join(root, "lib", "lib.gofa")
	main := filepath.Join(root, "main.gofa")
	broken := filepath.Join(root, "broken", "unfinished.gofa")
	code := "import gofa \"lib\" as util\nfn main(){println(util.value())}"
	s := server{docs: map[string]document{lib: {Text: "package lib\npub fn value()->int=>1"}, main: {Text: code}, broken: {Text: "fn unfinished("}}}
	p := params{Position: position{1, 8}, NewName: "answer"}
	result, err := s.symbolRequest("textDocument/rename", lib, p)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.(object)["changes"].(map[string][]object)[uriOf(main)]) != 1 {
		t.Fatal(result)
	}
	for _, name := range []string{"util", "value"} {
		result, err = s.symbolRequest("textDocument/definition", main, params{Position: at(code, strings.LastIndex(code, name))})
		if err != nil || result == nil {
			t.Fatal(name, result, err)
		}
		want := uriOf(lib)
		if name == "util" {
			want = uriOf(main)
		}
		if result.(object)["uri"] != want {
			t.Fatal(result)
		}
	}
	s.docs[broken] = document{Text: "package broken\nimport gofa \"lib\" as other\nfn unfinished("}
	for _, method := range []string{"rename", "prepareRename", "references"} {
		result, err = s.symbolRequest("textDocument/"+method, lib, p)
		if err == nil || result != nil || !strings.Contains(err.Error(), "broken") {
			t.Fatal(result, err)
		}
	}
}

func TestTypeParameterIdentity(t *testing.T) {
	file := filepath.Join(t.TempDir(), "main.gofa")
	code := `fn identity<T>(x:T)->T=>x
fn other<T>(x:T)->T=>identity<T>(x)
fn main(){println("🍎\n${identity<int>(2)}")}`
	s := server{docs: map[string]document{file: {Text: code}}}
	p := params{Position: at(code, strings.LastIndex(code, "T")), NewName: "U"}
	result, err := s.symbolRequest("textDocument/definition", file, p)
	if err != nil {
		t.Fatal(err)
	}
	if result.(object)["range"].(span).Start != (position{1, 9}) {
		t.Fatal(result)
	}
	result, err = s.symbolRequest("textDocument/references", file, p)
	if err != nil || len(result.([]object)) != 3 {
		t.Fatal(result, err)
	}
	if result, err = s.symbolRequest("textDocument/rename", file, p); err == nil || result != nil {
		t.Fatal(result, err)
	}
	p.Position = at(code, strings.LastIndex(code, "identity"))
	p.NewName = "keep"
	result, err = s.symbolRequest("textDocument/rename", file, p)
	if err != nil || len(result.(object)["changes"].(map[string][]object)[uriOf(file)]) != 3 {
		t.Fatal(result, err)
	}
}
