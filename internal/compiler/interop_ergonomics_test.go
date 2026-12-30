package compiler

import (
	"os/exec"
	"strings"
	"testing"
)

func TestGoNamedBasicTypeConversion(t *testing.T) {
	src := `
import "time"

fn timeout(seconds: int) -> time.Duration {
    return time.Duration(seconds) * time.Second
}

fn main() {
    let a = timeout(3)
    let b = time.Duration(2) * time.Minute
    println(a.String(), b.String())
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "3s 2m0s\n" {
		t.Fatalf("%v: %q", err, out)
	}
	if _, err := Compile("bad.gofa", strings.NewReader("import \"time\"\nfn main() { println(time.Duration(\"x\")) }\n")); err == nil || !strings.Contains(err.Error(), "cannot convert string to time.Duration") {
		t.Fatalf("expected conversion error, got %v", err)
	}
}

func TestNilInGoAnyArgumentExpression(t *testing.T) {
	src := `
import "fmt"

fn main() throws {
    discard fmt.Println(if true { nil } else { 3 })
    discard fmt.Println(if false { nil } else { 3 })
    discard fmt.Println(if true { nil } else { "x" })
    discard fmt.Println([1, 2])
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "<nil>\n3\n<nil>\n[1 2]\n" {
		t.Fatalf("%v: %q", err, out)
	}
}

func TestGoBlankImportSyntax(t *testing.T) {
	src := `
import _ "time"
import "fmt"

fn main() throws {
    discard fmt.Println("ok")
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	if err != nil || string(out) != "ok\n" {
		t.Fatalf("%v: %q", err, out)
	}
}
