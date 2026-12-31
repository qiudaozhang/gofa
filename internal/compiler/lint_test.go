package compiler

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestLintSignaturesAndBindings(t *testing.T) {
	src := `import "strconv" as conv
import "strings"
fn bump(mut n: int) { n += 1 }
fn main() {
 let f = conv.Atoi
 n, _ := f("bad")
 let (x, e) = conv.Atoi("7")
 y, _ := raw conv.Atoi("3")
 a, b, _ := strings.Cut("a:b",":")
 var stable: int = 42
 fixed := 7
 z := 1
 bump(mut z)
 w := 1
 w, v := 2, 3
 var changed = 2
 if true { changed += 1 }
 loop { break }
 for { break }
 discard conv.Atoi("bad") catch err { println(err) }
 defer discard conv.Atoi("bad")
 println(n,x,e==nil,y,a,b,stable,fixed,z,w,v,changed)
}`
	p, err := CompileStandaloneWithCache("main.gofa", strings.NewReader(src), "", true)
	if err != nil {
		t.Fatal(err)
	}
	want := "gofa.migrate-as gofa.ignored-go-error gofa.implicit-raw gofa.prefer-let gofa.prefer-let gofa.migrate-loop gofa.migrate-discard"
	var got []string
	for _, l := range p.Lints(".") {
		got = append(got, l.Code)
	}
	if strings.Join(got, " ") != want {
		t.Fatalf("%+v", p.Lints("."))
	}
}

func TestAssertThrowsOnce(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/lint\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `fn main() {}
fn fail(mut n: int) throws { n += 1 throw error("failed") }`)
	src := `test "once" {
 var n = 0
 assert throws fail(mut n) catch err { assert n == 1 }
 assert throws fail(mut n)
 expectThrow fail(mut n)
 assert n == 3
}`
	file := filepath.Join(root, "main_test.gofa")
	formatted, err := Format(file, []byte(src))
	if err != nil || !strings.Contains(string(formatted), "assert throws") || !strings.Contains(string(formatted), "expectThrow") {
		t.Fatalf("%s %v", formatted, err)
	}
	put(t, file, string(formatted))
	p := runProject(t, root, true)
	if ls := p.Lints("."); len(ls) != 1 || ls[0].Replacement != "assert throws" {
		t.Fatalf("%+v", ls)
	}
	runGenerated(t, p, nil)
}

func TestAssertThrowsInvalid(t *testing.T) {
	for src, msg := range map[string]string{
		"fn main() { assert throws println(1) }":        "outside test",
		"test \"invalid\" { assert throws true }":       "requires a call",
		"test \"invalid\" { assert throws println(1) }": "requires a throwing call",
	} {
		if strings.HasPrefix(src, "test") {
			src = "fn main() {} " + src
		}
		if _, err := Compile("main_test.gofa", strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), msg) {
			t.Errorf("%s: %v", src, err)
		}
	}
}

func TestAliasMigrationBoundaries(t *testing.T) {
	for src, want := range map[string]string{
		`import "fmt" as f`:            `f "fmt"`,
		`import "fmt" as _`:            `_ "fmt"`,
		`import gofa "app" as a`:       `a "app"`,
		`import std "text" as t`:       `t "text"`,
		`import "fmt" /* keep */ as f`: "",
		`import "fmt" as std`:          "",
		`import "fmt" as gofa`:         "",
	} {
		unit, err := parseSource("a.gofa", src)
		if err != nil || len(unit.migrations) != 1 {
			t.Fatalf("%s %v", src, err)
		}
		l := unit.migrations[0]
		if l.Replacement != want || (l.Title == "") != (want == "") {
			t.Fatalf("%s: %+v", src, l)
		}
		if want != "" {
			fixed := src[:l.Pos.Offset] + want + src[l.Pos.Offset+l.Width:]
			after, err := parseSource("a.gofa", fixed)
			if err != nil || len(after.migrations) != 0 || after.imports[0].alias != unit.imports[0].alias {
				t.Fatalf("%s: %v", fixed, err)
			}
		}
	}
}
