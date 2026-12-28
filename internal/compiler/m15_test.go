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
