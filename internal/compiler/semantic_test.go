package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestSemanticCollectsMultipleErrors(t *testing.T) {
	src := `fn main() {
    let a = missingOne()
    let b = missingTwo() + unknownVar
}
`
	file := filepath.Join(t.TempDir(), "bad.gofa")
	if err := os.WriteFile(file, []byte(src), 0600); err != nil {
		t.Fatal(err)
	}
	_, err := Compile(file, strings.NewReader(src))
	if err == nil {
		t.Fatal("expected diagnostics")
	}
	problems := Diagnostics(err)
	if len(problems) != 3 {
		t.Fatalf("got %d problems: %v", len(problems), problems)
	}
	want := []string{"missingOne", "missingTwo", "unknownVar"}
	for i, p := range problems {
		if !strings.Contains(p.Message, want[i]) {
			t.Errorf("problem %d = %q, want %q", i, p.Message, want[i])
		}
		if p.Line == 0 || !strings.HasSuffix(p.File, "bad.gofa") {
			t.Errorf("problem %d has no source position: %+v", i, p)
		}
	}
	text := Explain(err)
	for _, name := range want {
		if !strings.Contains(text, name) || !strings.Contains(text, "^") {
			t.Errorf("Explain missing %s: %s", name, text)
		}
	}
}

func TestSemanticScopes(t *testing.T) {
	cases := []struct {
		name, src, want string
	}{
		{
			"duplicate let",
			"fn main() { let x = 1\nlet x = 2\n}",
			"duplicate declaration of x",
		},
		{
			"duplicate parameter",
			"fn f(x: int, x: int) {} fn main() {}",
			"duplicate declaration of x",
		},
		{
			"loop binding scope",
			"fn main() { for x in [1, 2] {} println(x) }",
			"unknown value x",
		},
		{
			"catch binding scope",
			"fn f() -> int throws { return 1 } fn main() { let x = try f() catch err { 0 }\nprintln(err) }",
			"unknown value err",
		},
		{
			"if let else scope",
			"fn f() -> int? { return nil } fn main() { if let x = f() { println(x) } else { println(x) } }",
			"unknown value x",
		},
		{
			"match arm scope",
			"fn main() { let x = match 1 { y => y + z } }",
			"unknown value z",
		},
		{
			"lambda parameter scope",
			"fn main() { let f = x => x + y }",
			"unknown value y",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile("bad.gofa", strings.NewReader(tc.src))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want %q", err, tc.want)
			}
		})
	}
}

func TestSemanticAllowsNestedShadowing(t *testing.T) {
	src := `
fn main() {
    let x = 1
    if true {
        let x = 2
        println(x)
    }
    for x in [3] {
        println(x)
    }
    let f: fn(int) -> int = x => x + 1
    println(f(x))
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "2\n3\n2\n" {
		t.Fatalf("%v: %s", err, out)
	}
}
