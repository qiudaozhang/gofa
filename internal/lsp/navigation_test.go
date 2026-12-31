package lsp

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestMethodFieldAndTypeNavigation(t *testing.T) {
	code := `interface Show {
    fn show() -> string
}
struct Box {
    value: int
    fn show() -> string => "box"
    fn read() -> int => self.value
}
enum Color { Red Blue }
fn display(s: Show) {
    println(s.show())
}
fn main() {
    let b = Box { value: 1 }
    println(b.read())
    display(b)
    let c = Color.Red
    let label = match c { Color.Red => "red", _ => "other" }
    println(label)
}
`
	file := filepath.Join(t.TempDir(), "main.gofa")
	s := server{docs: map[string]document{file: {Text: code}}}
	def := func(offset int) span {
		t.Helper()
		reply, err := s.symbolRequest("textDocument/definition", file, params{Position: at(code, offset)})
		if err != nil || reply == nil {
			t.Fatalf("definition at %d: %v %v", offset, reply, err)
		}
		return reply.(object)["range"].(span)
	}
	refs := func(offset int) []span {
		t.Helper()
		reply, err := s.symbolRequest("textDocument/references", file, params{Position: at(code, offset)})
		if err != nil {
			t.Fatalf("references at %d: %v", offset, err)
		}
		var out []span
		for _, item := range reply.([]object) {
			out = append(out, item["range"].(span))
		}
		return out
	}
	hasRef := func(spans []span, lineNo int) bool {
		for _, s := range spans {
			if s.Start.Line == lineNo {
				return true
			}
		}
		return false
	}

	methodCall := strings.LastIndex(code, "read()")
	if got := def(methodCall); got.Start.Line != 6 {
		t.Fatalf("method definition = %+v", got)
	}
	fieldUse := strings.Index(code, "self.value") + len("self.")
	if got := def(fieldUse); got.Start.Line != 4 {
		t.Fatalf("field definition = %+v", got)
	}
	fieldRefs := refs(strings.Index(code, "value: int"))
	if len(fieldRefs) != 2 || !hasRef(fieldRefs, 6) || !hasRef(fieldRefs, 13) {
		t.Fatalf("field references = %+v", fieldRefs)
	}
	recordType := strings.Index(code, "Box { value")
	if got := def(recordType); got.Start.Line != 3 {
		t.Fatalf("type definition = %+v", got)
	}
	typeRefs := refs(strings.Index(code, "struct Box") + len("struct "))
	if len(typeRefs) != 1 || !hasRef(typeRefs, 13) {
		t.Fatalf("type references = %+v", typeRefs)
	}
	enumUse := strings.Index(code, "Color.Red")
	if got := def(enumUse); got.Start.Line != 8 {
		t.Fatalf("enum definition = %+v", got)
	}
	enumRefs := refs(strings.Index(code, "enum Color") + len("enum "))
	if len(enumRefs) != 2 || !hasRef(enumRefs, 16) || !hasRef(enumRefs, 17) {
		t.Fatalf("enum references = %+v", enumRefs)
	}
	interfaceCall := strings.Index(code, "s.show()")
	if got := def(interfaceCall + 2); got.Start.Line != 1 {
		t.Fatalf("interface method definition = %+v", got)
	}
	interfaceRefs := refs(strings.Index(code, "fn show") + len("fn "))
	if len(interfaceRefs) != 1 || !hasRef(interfaceRefs, 10) {
		t.Fatalf("interface method references = %+v", interfaceRefs)
	}

	// Methods, fields and types remain outside the rename scope.
	for _, offset := range []int{methodCall, fieldUse, recordType} {
		if reply, err := s.symbolRequest("textDocument/rename", file, params{Position: at(code, offset), NewName: "renamed"}); err == nil || reply != nil {
			t.Fatalf("unsupported rename at %d: %v %v", offset, reply, err)
		}
	}
}

func TestTypeAnnotationBindings(t *testing.T) {
	code := `struct Box {
    value: int
}
fn keep(b: Box) -> Box? => b
fn main() {
    let box: Box = Box { value: 1 }
    let kept: Box? = keep(box)
    println(kept?.value ?? 0)
}
`
	file := filepath.Join(t.TempDir(), "main.gofa")
	s := server{docs: map[string]document{file: {Text: code}}}
	defOffset := strings.Index(code, "b: Box") + len("b: ")
	reply, err := s.symbolRequest("textDocument/definition", file, params{Position: at(code, defOffset)})
	if err != nil || reply == nil {
		t.Fatalf("definition: %v %v", reply, err)
	}
	if line := reply.(object)["range"].(span).Start.Line; line != 0 {
		t.Fatalf("definition line = %d", line)
	}
	decl := strings.Index(code, "struct Box") + len("struct ")
	reply, err = s.symbolRequest("textDocument/references", file, params{Position: at(code, decl)})
	if err != nil {
		t.Fatal(err)
	}
	refs := reply.([]object)
	if len(refs) != 5 {
		t.Fatalf("references = %d: %v", len(refs), refs)
	}
}

func TestCrossPackageTypeAndMethodNavigation(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "go.mod"), []byte("module example.org/nav\n\ngo 1.23\n"), 0600); err != nil {
		t.Fatal(err)
	}
	lib := filepath.Join(root, "lib", "lib.gofa")
	main := filepath.Join(root, "main.gofa")
	libCode := `package lib

pub struct Item {
    pub name: string
    pub fn label() -> string => self.name
}
`
	mainCode := `import gofa "lib" as util

fn main() {
    let item = util.Item { name: "A" }
    println(item.label())
}
`
	if err := os.MkdirAll(filepath.Dir(lib), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(lib, []byte(libCode), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(main, []byte(mainCode), 0600); err != nil {
		t.Fatal(err)
	}
	s := server{docs: map[string]document{lib: {Text: libCode}, main: {Text: mainCode}}}
	for _, tc := range []struct {
		name, needle string
		line         int
	}{
		{"method", "label()", 4},
		{"field", `name: "A"`, 3},
		{"type", "util.Item", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			offset := strings.Index(mainCode, tc.needle)
			if tc.name == "method" {
				offset = strings.Index(mainCode[offset:], "label") + offset
			}
			if tc.name == "field" {
				offset = strings.Index(mainCode[offset:], "name") + offset
			}
			if tc.name == "type" {
				offset = strings.Index(mainCode[offset:], "Item") + offset
			}
			reply, err := s.symbolRequest("textDocument/definition", main, params{Position: at(mainCode, offset)})
			if err != nil || reply == nil {
				t.Fatalf("definition: %v %v", reply, err)
			}
			obj := reply.(object)
			if obj["uri"] != uriOf(lib) {
				t.Fatalf("uri = %v", obj["uri"])
			}
			if got := obj["range"].(span).Start.Line; got != tc.line {
				t.Fatalf("line = %d, want %d (%+v)", got, tc.line, obj["range"])
			}
		})
	}
}

func TestShortDeclarationNavigation(t *testing.T) {
	code := `fn main() {
    x := 1
    x, y := 2, x
    if true {
        x := x + 1
        println(x)
    }
    println(x, y)
}`
	file := filepath.Join(t.TempDir(), "main.gofa")
	s := server{docs: map[string]document{file: {Text: code}}}
	for _, tc := range []struct{ use, decl int }{
		{strings.Index(code, "x, y"), strings.Index(code, "x :=")},
		{strings.Index(code, "x +"), strings.Index(code, "x :=")},
		{strings.Index(code, "println(x)") + 8, strings.LastIndex(code, "x :=")},
		{strings.LastIndex(code, "y)"), strings.Index(code, "y :=")},
	} {
		reply, err := s.symbolRequest("textDocument/definition", file, params{Position: at(code, tc.use)})
		if err != nil || reply == nil || reply.(object)["range"].(span).Start != at(code, tc.decl) {
			t.Fatalf("definition at %d: %v %v", tc.use, reply, err)
		}
	}
}

func TestPrefixImportIndex(t *testing.T) {
	root := t.TempDir()
	src := scan(filepath.Join(root, "main.gofa"), `import f "fmt"
import gofa l "lib"
import std t "text"
import "strings" as old
import _ "image/png"
import gofa _
`, root)
	if len(src.goImports) != 2 || src.goImports["f"] != "fmt" || src.goImports["old"] != "strings" || src.stdImports["t"] != "text" || src.imports["l"] != filepath.Join(root, "lib") {
		t.Fatalf("wrong imports: %v %v %v", src.goImports, src.stdImports, src.imports)
	}
}

func TestRenameToTry(t *testing.T) {
	code := "fn main() { value := 1 println(value) }"
	file := filepath.Join(t.TempDir(), "main.gofa")
	s := server{docs: map[string]document{file: {Text: code}}}
	reply, err := s.symbolRequest("textDocument/rename", file, params{Position: at(code, strings.Index(code, "value")), NewName: "try"})
	if err != nil || reply == nil {
		t.Fatalf("rename to try: %v %v", reply, err)
	}
}
