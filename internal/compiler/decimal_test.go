package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestDecimalOperatorsAndRounding(t *testing.T) {
	bin := compileStandaloneBinary(t, `import std "decimal"

fn main() throws {
    let big = decimal.parse("123456789012345678901234567890.123456789")
    let tiny = decimal.parse("0.000000001")
    println((big + tiny).toString())
    println((big - tiny).toString())
    println((decimal.parse("1.20") * decimal.parse("3.0")).toString())
    println(decimal.parse("1.2300").toString(), decimal.parse("1.2300").scale())
    println(decimal.parse("1").divRound(decimal.parse("3"), 28).toString())
    println((decimal.parse("2") / decimal.parse("3")).toString())
    println((decimal.parse("1") / decimal.parse("8")).toString())
    println((-decimal.parse("2.50")).toString())
    println(decimal.parse("-2.5").abs().toString(), decimal.parse("2.5").negate().toString())
    println(decimal.parse("2.5").round(0).toString())
    println(decimal.parse("3.5").round(0).toString())
    println(decimal.parse("-2.5").round(0, decimal.Rounding.HalfEven).toString())
    println(decimal.parse("-2.5").round(0, decimal.Rounding.HalfUp).toString())
    println(decimal.parse("-1.1").round(0, decimal.Rounding.Floor).toString())
    println(decimal.parse("1.1").round(0, decimal.Rounding.Ceiling).toString())
    println(decimal.parse("-1.9").round(0, decimal.Rounding.Down).toString())
    println(decimal.parse("-1.1").round(0, decimal.Rounding.Up).toString())
    println(decimal.parse("1.005").toFixed(2), decimal.parse("1.005").toFixed(2, decimal.Rounding.HalfUp))
    println(decimal.parse("123456789012345678901234567890").toInt() catch err { -1 })
    println(decimal.parse("42.00").toInt())
    let a = decimal.parse("10.0")
    let b = decimal.parse("2.0")
    println(a.compare(b), a > b, a >= b, a == decimal.parse("10"), a != b, a < b, a <= b)
    let zero = (decimal.parse("1") / decimal.parse("0")) catch err {
        println(err)
        decimal.zero()
    }
    println(zero.toString(), zero.isZero())
    println(decimal.fromInt(-12).toString(), decimal.zero().toString(), decimal.one().toString())
}`)
	out, err := exec.Command(bin).CombinedOutput()
	want := strings.Join([]string{
		"123456789012345678901234567890.12345679",
		"123456789012345678901234567890.123456788",
		"3.6",
		"1.23 2",
		"0.3333333333333333333333333333",
		"0.6666666666666666666666666667",
		"0.125",
		"-2.5",
		"2.5 -2.5",
		"2",
		"4",
		"-2",
		"-3",
		"-2",
		"2",
		"-1",
		"-2",
		"1.00 1.01",
		"-1",
		"42",
		"1 true true true true false false",
		"decimal division by zero",
		"0 true",
		"-12 0 1",
	}, "\n") + "\n"
	if err != nil || strings.ReplaceAll(string(out), "\r\n", "\n") != want {
		t.Fatalf("%v:\n%s\nwant:\n%s", err, out, want)
	}
}

func TestDecimalProjectImport(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/decimalapp\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), `import std "decimal"
fn total(text: string, count: string) -> decimal.Decimal throws {
    return decimal.parse(text) * decimal.parse(count)
}
fn main() throws {
    println(total("0.10", "3").toString())
    println((total("1", "1") / decimal.parse("4")).toString())
}
fn badDivide() -> decimal.Decimal throws => decimal.parse("1") / decimal.parse("0")
`)
	put(t, filepath.Join(root, "main_test.gofa"), `import std "decimal"
test "exact decimal" {
    assert total("19.90", "3").toString() == "59.7"
    assert decimal.parse("2.5").round(0).toString() == "2"
    expectThrow badDivide()
}`)
	runGenerated(t, runProject(t, root, true), nil)
}

func TestDecimalParseErrors(t *testing.T) {
	for _, input := range []string{"", " ", "abc", "1.2.3", "1.", ".", "1e", "1e+", "--1", "1e1000001", "1e-1000001"} {
		src := `import std "decimal"
fn main() {
    let d = decimal.parse(` + "`" + input + "`" + `) catch err {
        println(err)
        return
    }
    println(d)
}`
		bin := compileStandaloneBinary(t, src)
		out, err := exec.Command(bin).CombinedOutput()
		if err != nil || strings.TrimSpace(string(out)) == "" || strings.HasPrefix(strings.TrimSpace(string(out)), "0") {
			t.Errorf("%q: %v %q", input, err, out)
		}
	}
}
