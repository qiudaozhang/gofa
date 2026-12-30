package compiler

import (
	"os/exec"
	"strconv"
	"strings"
	"testing"
)

func TestListLoopPushPreallocation(t *testing.T) {
	src := `
fn build(n: int) -> List<int> {
    var items: List<int> = []
    for i in 0..<n {
        items.push(i * i)
    }
    return items
}
fn main() {
    let values = build(5)
    var total = 0
    for v in values {
        total += v
    }
    println(values.len(), total, build(-2).len())
}
`
	code, err := Compile("test.gofa", strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(code), "make([]int, 0, __gofa2-__gofa1)") {
		t.Fatalf("expected loop-bound preallocation:\n%s", code)
	}
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "5 30 0\n" {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestListPreallocationSkippedWhenUnsafe(t *testing.T) {
	cases := []struct {
		name, body, want string
	}{
		{"not_empty", `
    var items: List<int> = [1]
    for i in 0..<3 { items.push(i) }
    return items`, "[1012]"},
		{"conditional_push", `
    var items: List<int> = []
    for i in 0..<4 { if i % 2 == 0 { items.push(i) } }
    return items`, "[02]"},
		{"inclusive_range", `
    var items: List<int> = []
    for i in 0..=2 { items.push(i) }
    return items`, "[012]"},
		{"match_reference", `
    var items: List<int> = []
    for i in 0..<2 {
        match i {
            0 => { items.push(9) }
            _ => {}
        }
        items.push(i)
    }
    return items`, "[901]"},
		{"shadowed", `
    var items: List<int> = []
    for i in 0..<2 {
        var items: List<int> = []
        items.push(i)
    }
    return items`, "[]"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			src := `
fn build() -> List<int> {` + tc.body + `
}
fn show(items: List<int>) -> string {
    var out = ""
    for item in items { out = out + "${item}" }
    if out == "" { return "[]" }
    return "[" + out + "]"
}
fn main() { println(show(build())) }
`
			code, err := Compile("test.gofa", strings.NewReader(src))
			if err != nil {
				t.Fatal(err)
			}
			if strings.Contains(string(code), "make([]int, 0,") {
				t.Fatalf("unexpected preallocation:\n%s", code)
			}
			bin := compileBinary(t, src)
			out, err := exec.Command(bin).CombinedOutput()
			if err != nil || strings.TrimSpace(string(out)) != tc.want {
				t.Fatalf("%v: got %q want %q", err, out, tc.want)
			}
		})
	}
}

func TestRangePreallocationOverflow(t *testing.T) {
	runSnippet(t, `
fn build(n: int) -> List<int> {
    var items: List<int> = []
    for i in -2..<n {
        items.push(i)
        break
    }
    return items
}
fn main() { println(build(`+strconv.Itoa(int(^uint(0)>>1))+`).len(), build(2000000000).len()) }
`, "1 1\n")
}
