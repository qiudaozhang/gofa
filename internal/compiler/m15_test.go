package compiler

import (
	"os/exec"
	"strings"
	"testing"
)

func TestNumericConversionRuntime(t *testing.T) {
	src := `fn main() {
    let n: int = 70000
    let x: int32 = 12
    let wide = int64(x)
    let truncated = uint8(n)
    println(wide, truncated)
    println(int16(-7), uint16(65535), byte(65), rune(65), float64(3), float32(2))
    println(uint32(x) + 1)
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "12 112\n-7 65535 65 65 3 2\n13\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}

func TestNumericConversionDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`fn main() { let x = uint8(300) println(x) }`, "overflows uint8"},
		{`fn main() { let x = int8("x") println(x) }`, "cannot convert string to int8"},
		{`fn main() { let x = uint16() println(x) }`, "expected 1 argument for uint16"},
		{`fn main() { let x: int8 = 300 println(x) }`, "overflows"},
	} {
		_, err := Compile("number.gofa", strings.NewReader(tc.src))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: got %v, want %q", tc.src, err, tc.want)
		}
	}
}

func TestFloatLiteralsAndRanges(t *testing.T) {
	src := `fn kind(value: float64) -> string {
    return match value {
        1.5 => "one-half",
        _ => "other",
    }
}

fn main() {
    let a = 1.5
    let b: float32 = 2.0
    let c = a + 2.5
    let d = 1 + 2.5
    let e = -1.5
    println(a, b, c, d, e)
    println(kind(1.5), kind(2.5))
    var sum = 0
    for i in 0..<3 {
        sum += i
    }
    println(sum)
    for i in 1..=3 {
        println(i)
    }
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "1.5 2 4 3.5 -1.5\none-half other\n3\n1\n2\n3\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}

func TestFloatLiteralDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`fn main() { let x: int = 1.5 println(x) }`, "cannot use float64 as int"},
		{`fn main() { println(int8(true)) }`, "cannot convert bool to int8"},
		{`fn main() { println(1.5 + true) }`, "cannot use bool as float64"},
	} {
		_, err := Compile("float.gofa", strings.NewReader(tc.src))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Fatalf("%s: got %v, want %q", tc.src, err, tc.want)
		}
	}
}

func TestBasicTypeAliasesAndConstantCodes(t *testing.T) {
	src := `fn main() {
    let a: i32 = 12
    let b: u8 = 255
    let c: f64 = 1.5
    let d: f32 = 2.0
    println(i64(a), u16(b), f32(c), f64(d))
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "12 255 1.5 2\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
	msg := compileErrorMessage(t, `fn main() { let bad = u8(256) println(bad) }`)
	if !strings.Contains(msg, "E0103") || !strings.Contains(msg, "overflows") {
		t.Fatalf("overflow diagnostic = %v", msg)
	}
}

func compileErrorMessage(t *testing.T, src string) string {
	t.Helper()
	_, err := Compile("alias.gofa", strings.NewReader(src))
	if err == nil {
		t.Fatal("expected compile error")
	}
	return err.Error()
}
