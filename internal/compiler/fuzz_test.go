package compiler

import (
	"bytes"
	"strings"
	"testing"
)

func FuzzParseAndFormat(f *testing.F) {
	for _, seed := range []string{
		"fn main() {}",
		"fn main() {\n    println(\"hello ${1 + 2}\")\n}\n",
		"struct Box<T> {\n    value: T\n}\n",
		"enum Command {\n    Add(title: string)\n    ListAll\n}\n",
		"fn f() throws { g() catch err { throw wrap(err, \"bad\") } }\n",
		"/* comment */ fn main() { let x = [1, 2] }",
		"\"unterminated",
		"",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 64<<10 {
			t.Skip()
		}
		_, _ = parseUnit("fuzz.gofa", strings.NewReader(src))
		formatted, err := Format("fuzz.gofa", []byte(src))
		if err != nil {
			return
		}
		again, err := Format("fuzz.gofa", formatted)
		if err != nil || !bytes.Equal(formatted, again) {
			t.Fatalf("unstable format: %q -> %q: %v", formatted, again, err)
		}
	})
}

func TestParserDepthBudget(t *testing.T) {
	n := maxParseDepth + 1
	for _, src := range []string{
		"fn main() { println(" + strings.Repeat("(", n) + "1" + strings.Repeat(")", n) + ") }",
		"fn main() { " + strings.Repeat("match 1 { _ => ", n) + "println(1)" + strings.Repeat("}", n) + " }",
		"fn main() { " + strings.Repeat("if true {} else ", n) + "{} }",
		"fn main() { " + strings.Repeat("loop {", n) + strings.Repeat("}", n) + " }",
		"fn main() { let x: " + strings.Repeat("List<", n) + "int" + strings.Repeat(">", n) + " = [] }",
		"fn main() { let x = " + strings.Repeat("if true { 1 } else ", n) + "{ 0 } println(x) }",
		"fn main() { println(" + strings.Repeat(`"${`, n) + "1" + strings.Repeat(`}"`, n) + ") }",
		"fn main() { println(x" + strings.Repeat(".x", n) + ") }",
		"fn main() { println(1" + strings.Repeat("+1", n) + ") }",
	} {
		if _, err := parseUnit("depth.gofa", strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), "exceeds") {
			t.Fatalf("expected depth diagnostic: %v", err)
		}
	}
	if _, err := parseUnit("ok.gofa", strings.NewReader("fn main() {}")); err != nil {
		t.Fatal(err)
	}
}

// Exercise type checking and lowering without resolving arbitrary imports.
func FuzzCompileBody(f *testing.F) {
	for _, body := range []string{
		"discard check(1)", "discard check(0) catch err { println(err) }",
		"let xs = [1,2] println(xs.sum())", "discard missing(",
		"if true { return }", "println(1 + false)", "match nil {",
	} {
		f.Add(body)
	}
	f.Fuzz(func(t *testing.T, body string) {
		if len(body) > 4096 {
			t.Skip()
		}
		src := "fn check(n: int) -> int throws { if n > 0 { throw error(\"limit\") } return n }\nfn main() throws { " + body + "\n}"
		prog, err := parse("body.gofa", strings.NewReader(src))
		if err != nil || len(prog.imports) > 0 {
			return
		}
		prog.name = "main"
		_, _ = compileUnit("body.gofa", prog, "main", resolverFor(".", goEnvironment{}))
	})
}
