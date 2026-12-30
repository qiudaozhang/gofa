package compiler

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestGoInterfaceConstraintsOperatorsAndDiagnostics(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "helper", "go.mod"), "module example.org/helper\n\ngo 1.23\n")
	put(t, filepath.Join(root, "helper", "helper.go"), `package helper

type Integer interface {
	~int | ~int64 | ~uint
}
type Signed interface {
	Integer
	~int | ~int64
}
func Max[T Integer](a, b T) T { if a > b { return a }; return b }
func Print[T Signed](v T) T { return v }
`)
	put(t, filepath.Join(root, "go.mod"), `module example.org/goconstraint

go 1.23

require example.org/helper v0.0.0

replace example.org/helper => ./helper
`)
	put(t, filepath.Join(root, "main.gofa"), `import "cmp"
import "example.org/helper"
fn max<T: cmp.Ordered>(a: T, b: T) -> T {
    if a > b { return a }
    return b
}
fn sum<T: helper.Integer>(a: T, b: T) -> T => a + b
fn main() {
    println(max(2, 3), max("a", "b"))
    println(sum(2, 3))
    println(helper.Max(7, 9))
    println(helper.Print(11))
}
`)
	p := runProject(t, root, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 3 b
 // 5
 // 9
 // 11
}
`})

	failures := []struct {
		name, src, want string
		line, lookFor   int
		marker          string
	}{
		{
			"ordered generic", `import "cmp"
fn max<T: cmp.Ordered>(a: T, b: T) -> T {
    if a > b { return a }
    return b
}
fn main() { println(max(true, false)) }
`, "bool does not satisfy cmp.Ordered (requires ~int", 6, 0, "true",
		},
		{
			"inferred Go union", `import "example.org/helper"
fn main() { println(helper.Max("a", "b")) }
`, "string does not satisfy example.org/helper.Integer", 2, 0, `"a"`,
		},
		{
			"inferred Go intersection", `import "example.org/helper"
fn main() { println(helper.Print(true)) }
`, "bool does not satisfy example.org/helper.Signed", 2, 0, "true",
		},
		{
			"explicit type argument position", `import "slices"
fn main() { let xs = [true] slices.Sort<List<bool>, bool>(xs) }
`, "does not satisfy cmp.Ordered", 2, 0, "bool>(xs)",
		},
	}
	for _, tc := range failures {
		t.Run(tc.name, func(t *testing.T) {
			put(t, filepath.Join(root, "main.gofa"), tc.src)
			p, err := NewProject(root, false)
			if err != nil {
				t.Fatal(err)
			}
			if err = p.Load(p.Target); err == nil {
				t.Fatal("expected constraint diagnostic")
			}
			lineText := strings.Split(tc.src, "\n")[tc.line-1]
			wantCol := strings.Index(lineText, tc.marker) + 1
			if wantCol <= 0 {
				t.Fatalf("marker %q not found in %q", tc.marker, lineText)
			}
			found := false
			for _, problem := range Diagnostics(err) {
				if !strings.Contains(problem.Message, tc.want) {
					continue
				}
				found = true
				if problem.Line != tc.line || problem.Column != wantCol {
					t.Fatalf("diagnostic position = %d:%d, want %d:%d (%s)", problem.Line, problem.Column, tc.line, wantCol, problem.Message)
				}
				if problem.Code != "gofa.semantic-error" {
					t.Fatalf("code = %q", problem.Code)
				}
			}
			if !found {
				t.Fatalf("got %v, want diagnostic containing %q", err, tc.want)
			}
		})
	}
}
