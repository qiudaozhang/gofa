package compiler

import (
	"context"
	"go/format"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

func TestM4Examples(t *testing.T) {
	doc := readFixture(t, "../../docs/Gora-Design-v0.1.md")
	_, section, _ := strings.Cut(doc, "## 12. ")
	section, _, _ = strings.Cut(section, "## 13.")
	source := readFixture(t, "../../examples/pipeline/main.gora")
	for _, part := range strings.Split(section, "```gora\n")[1:] {
		code, _, _ := strings.Cut(part, "```")
		if !strings.Contains(source, code) {
			t.Fatal("section 12 changed")
		}
	}
	for _, name := range []string{"pipeline", "expressions"} {
		t.Run(name, func(t *testing.T) {
			p := runProject(t, "../../examples/"+name, true)
			dir := t.TempDir()
			if err := p.Write(dir); err != nil {
				t.Fatal(err)
			}
			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "go", "test", "-timeout=10s", "-count=20", "./...")
			cmd.Dir = dir
			cmd.Env = append(os.Environ(), "GOWORK=off")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v: %s", err, out)
			}
		})
	}
}
func TestM4Diagnostics(t *testing.T) {
	original := readFixture(t, "../../examples/expressions/main.gora")
	for _, tc := range []struct{ src, want string }{
		{strings.Replace(original, "    ListAll\n", "    ListAll\n    Archive\n", 1), "missing Command.Archive"},
		{strings.Replace(original, "Command.Done(id) =>", "Command.Done(id) if id > 0 =>", 1), "missing Command.Done"},
		{strings.Replace(original, "Command.Done(id) =>", "Command.Done =>", 1), "invalid pattern"},
		{strings.Replace(original, "labels([User { name: \"Ada\" }])", "labels([1])", 1), "does not satisfy"},
		{"fn main() { println(match 2 { 2 => 3 }) }", "missing _"},
		{"fn main() { let ch = channel<int>() let n = <-ch }", "receive requires"},
		{"fn bad(c: Send<int>) { let (n, ok) = <-c } fn main() {}", "readable channel"},
		{"fn bad(c: Recv<int>) { c <- 1 } fn main() {}", "writable channel"},
		{"fn f() throws {} fn main(){go f()}", "go requires"},
		{"fn f() => 1 fn main(){go f()}", "go requires"},
		{"fn main(){select {default => {} default => {}}}", "duplicate default"},
	} {
		_, err := Compile("check.gora", strings.NewReader(tc.src))
		if err == nil || !strings.Contains(err.Error(), tc.want) || !strings.Contains(err.Error(), "check.gora:") {
			t.Errorf("want %s, got %v", tc.want, err)
		}
	}
}
func TestM4Evaluation(t *testing.T) {
	src := `
enum Item { Value(n: int) Empty }
fn makeItem() -> Item { println("once") return Item.Value(7) }
fn choose<A, B>(a: A,b: B) -> B => b
fn main() {
    let result = match makeItem() {
        Item.Value(n) if n < 0 => "negative",
        Item.Value(n) => "n=${n}",
        Item.Empty => "empty",
    }
    println(choose(10,result))
    for i in 2..<4 { println(i) }
    for j in 3..=1 { println(j) }
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "once\nn=7\n2\n3\n" {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestM4Snapshots(t *testing.T) {
	for _, name := range []string{"expressions", "pipeline"} {
		p := runProject(t, "../../examples/"+name, false)
		want, err := format.Source([]byte(readFixture(t, "testdata/"+name+".go.golden")))
		if err != nil {
			t.Fatal(err)
		}
		if string(want) != string(p.Files[p.Target+"/gora.go"]) {
			t.Errorf("review generated Go snapshot for %s", name)
		}
	}
}
