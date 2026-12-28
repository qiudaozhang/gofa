package compiler

import (
	"bytes"
	"go/format"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func readFixture(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}
func compileBinary(t *testing.T, src string) string {
	t.Helper()
	code, err := Compile("test.gofa", strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	file := filepath.Join(dir, "main.go")
	bin := filepath.Join(dir, "app")
	if err = os.WriteFile(file, code, 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("go", "build", "-o", bin, file).CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return bin
}

func compileStandaloneBinary(t *testing.T, src string) string {
	t.Helper()
	file := filepath.Join(t.TempDir(), "main.gofa")
	p, err := CompileStandalone(file, strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err = p.Write(dir); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), "app")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	return bin
}

// Compile exactly the text from section 2. Neither a hand-edited example
// nor a hand-written translation to Go can stand in for the acceptance test.
func TestTaskList(t *testing.T) {
	doc := readFixture(t, "../../docs/Gofa-Design-v0.1.md")
	_, section, ok := strings.Cut(doc, "## 2. ")
	if !ok {
		t.Fatal("missing section 2")
	}
	section, _, _ = strings.Cut(section, "\n## 3.")
	block := func(kind string) string {
		_, rest, ok := strings.Cut(section, "```"+kind+"\n")
		if !ok {
			t.Fatalf("missing %s block", kind)
		}
		content, tail, ok := strings.Cut(rest, "```")
		if !ok {
			t.Fatal("unterminated block")
		}
		section = tail
		return content
	}
	src, input, want := block("gofa"), block("text"), block("text")
	for name, content := range map[string]string{"tasks.gofa": src, "tasks.txt": input, "expected.txt": want} {
		if readFixture(t, "../../examples/"+name) != content {
			t.Fatalf("%s differs from section 2", name)
		}
	}
	bin := compileStandaloneBinary(t, src)
	cases := []struct{ name, input, output, problem, cause string }{
		{"document", input, want, "", ""},
		{"empty", "", "", "", ""},
		{"comments", "  # ignored\r\n\n \t\n", "", "", ""},
		{"stable", "1|last\n3|B\n3|A\n5|first\n3|C", "[5] first\n[3] B\n[3] A\n[3] C\n[1] last\n", "", ""},
		{"spaces", "  4 | a|b  \r\n", "[4] a|b\n", "", ""},
		{"missing", "", "", "tasks.txt", ""},
		{"invalid-number", strings.Replace(input, "5|", "x|", 1), "", "第 3 行优先级无效", "invalid syntax"},
		{"missing-separator", "2|valid\n# skip\nblank", "", "第 3 行缺少 |", ""},
		{"low", "0|bad", "", "第 1 行需要 1 到 5 的优先级和非空标题", ""},
		{"high", "6|bad", "", "第 1 行需要 1 到 5 的优先级和非空标题", ""},
		{"missing-title", "3|  ", "", "第 1 行需要 1 到 5 的优先级和非空标题", ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			cmd := exec.Command(bin)
			cmd.Dir = t.TempDir()
			if tc.name != "missing" {
				if err := os.WriteFile(filepath.Join(cmd.Dir, "tasks.txt"), []byte(tc.input), 0600); err != nil {
					t.Fatal(err)
				}
			}
			var out, stderr bytes.Buffer
			cmd.Stdout = &out
			cmd.Stderr = &stderr
			err := cmd.Run()
			status := 0
			if tc.problem != "" {
				status = 1
			}
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != status || out.String() != tc.output || status == 0 && stderr.Len() != 0 || !strings.Contains(stderr.String(), tc.problem) || !strings.Contains(stderr.String(), tc.cause) {
				t.Fatalf("err=%v out=%q stderr=%q", err, out.String(), stderr.String())
			}
		})
	}
}
func TestM2Language(t *testing.T) {
	src := `
struct Counter {
    value: int = 0
    mut fn bump() { self.value += 1 }
    fn current() => self.value
}
fn reset(mut x: Counter) { x.value = 0 }
fn key(n: int) { println("key=${n}") return -n }
fn maybe(n: int) -> Counter? {
    if n == 0 { return nil }
    return Counter { value: n }
}
fn main() {
    var c = Counter {}
    c.bump()
    println(c.current())
    reset(mut c)
    println(c.current())
    var counters = [c, Counter { value: 1 }]
    for mut counter in counters { counter.bump() }
    println(counters[0].current(), counters[1].current())
    let list = [2, 1, 3]
    let ordered = list.sortedBy(x => key(x))
    println(list, ordered)
    let squared = ordered.filter(x => x > 1).map(x => x*x).take(1)
    println(squared, squared.get(8) ?? 42)
    var m: Map<string, int> = {}
    for name in ["a", "b", "b"] { m[name] = (m[name] ?? 0) + 1 }
    println(m["b"] ?? 0)
    var flags: Map<string, int?>={}
    flags["empty"] = nil
    let (flag, found) = flags.getEntry("empty")
    println(flag ?? 3, found)
    let a = maybe(8)
    let b = maybe(0)
    println(a?.value ?? 1, b?.value ?? 4)
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	want := "1\n0\n1 2\nkey=2\nkey=1\nkey=3\n[2 1 3] [3 2 1]\n[9] 42\n2\n3 true\n8 4\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v got %q want %q", err, out, want)
	}
}
func TestM2Diagnostics(t *testing.T) {
	for src, want := range map[string]string{
		"let x = []":                               "empty list",
		"let x = nil":                              "optional type",
		"if let x = 1 { println(x) }":              "if let",
		"let x = [1] x.push(2)":                    "mutable target",
		"let x = C {}":                             "missing field",
		"let x = C { n: 1 } x.bump()":              "mutable target",
		"let x = C { n: 1 } x.n = 2":               "mutable target",
		"var x = [1] for mut a in x { x.push(a) }": "during mutable iteration",
		"let x = [1] println(x.map(1))":            "arrow lambda",
		"println(1 ?? 2)":                          "optional value",
	} {
		_, err := Compile("bad.gofa", strings.NewReader("struct C { n: int mut fn bump() { self.n += 1 } }\nfn main() { "+src+" }"))
		if err == nil || !strings.Contains(err.Error(), want) || !strings.Contains(err.Error(), "bad.gofa:2:") {
			t.Errorf("%s: expected %s, got %v", src, want, err)
		}
	}
}

func TestTaskGoSnapshot(t *testing.T) {
	src := readFixture(t, "../../examples/tasks-baseline.gofa")
	got, err := Compile("tasks.gofa", strings.NewReader(src))
	if err != nil {
		t.Fatal(err)
	}
	// Reformat the snapshot using the same Go toolchain as the compiler.
	want, err := format.Source([]byte(readFixture(t, "testdata/tasks.go.golden")))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("generated Go changed; review gofa emit examples/tasks.gofa against testdata/tasks.go.golden")
	}
}
