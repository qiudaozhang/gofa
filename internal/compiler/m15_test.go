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
	if !strings.Contains(msg, "gofa.semantic-error") || !strings.Contains(msg, "overflows") {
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

func TestValueSemanticsAndSharingRuntime(t *testing.T) {
	src := `struct Counter {
    value: int = 0
    fn current() -> int => self.value
    mut fn bump() { self.value += 1 }
}

fn reset(mut c: Counter) {
    c.value = 0
}

fn main() {
    let source = [1, 2]
    var alias = source
    alias[0] = 9
    println(source[0], alias[0])
    var copy = source.clone()
    copy[0] = 7
    println(source[0], copy[0])

    var a = Counter {}
    var b = a
    b.bump()
    println(a.value, b.value)
    reset(mut b)
    println(b.value)

    var counters = [Counter {}, Counter {}]
    for mut c in counters {
        c.bump()
        c.bump()
    }
    println(counters[0].value, counters[1].value)

    let minI8: i8 = -128
    let maxI8: i8 = 127
    let maxU64: u64 = 18446744073709551615
    let minI64: i64 = -9223372036854775808
    println(minI8, maxI8, maxU64, minI64)
    let exact: i64 = 9007199254740993
    let rounded: f64 = f64(exact)
    println(exact, i64(rounded))

    let text = "🍎你好"
    let data = bytes(text)
    println(len(text), len(data), string(data) == text)
    let emptyList: List<int> = []
    let emptyMap: Map<string, int> = {}
    println(len(emptyList), len(emptyMap))
}
`
	bin := compileBinary(t, src)
	out, err := exec.Command(bin).CombinedOutput()
	const want = "9 9\n9 7\n0 1\n0\n2 2\n-128 127 18446744073709551615 -9223372036854775808\n9007199254740993 9007199254740992\n10 10 true\n0 0\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: got %q, want %q", err, out, want)
	}
}

func TestValueSemanticsAndInferenceDiagnostics(t *testing.T) {
	for _, tc := range []struct{ src, want string }{
		{`struct C { n: int mut fn bump() { self.n += 1 } } fn main() { let c = C { n: 1 } c.bump() }`, "expected mutable target"},
		{`fn main() { let xs = [1] xs.push(2) }`, "expected mutable target"},
		{`fn main() { let xs = [] println(xs) }`, "empty list needs a type"},
		{`fn main() { let m = {} println(m) }`, "empty map needs a type"},
		{`fn f() => f() fn main() {}`, "recursive inference requires an explicit return type"},
		{`pub fn f() { println("x") } fn main() {}`, "public function f requires an explicit return type"},
		{`fn f() { if true { return 1 } return "x" } fn main() {}`, "cannot use string as int"},
		{`fn main() { let x: i8 = 128 println(x) }`, "overflows"},
		{`fn main() { let x: u8 = -1 println(x) }`, "overflows"},
		{`fn main() { let x = i8(128) println(x) }`, "overflows"},
		{`fn main() { let x: u64 = 18446744073709551616 println(x) }`, "overflows"},
	} {
		msg := compileErrorMessage(t, tc.src)
		if !strings.Contains(msg, tc.want) {
			t.Fatalf("%s: got %v, want %q", tc.src, msg, tc.want)
		}
	}
}
