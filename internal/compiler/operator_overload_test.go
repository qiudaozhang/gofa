package compiler

import (
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestOperatorOverloading(t *testing.T) {
	bin := compileBinary(t, `struct Vec {
    x: int
    y: int

    fn show() -> string => "(${self.x},${self.y})"
    fn operator+(other: Vec) -> Vec => Vec { x: self.x + other.x, y: self.y + other.y }
    fn operator-(other: Vec) -> Vec => Vec { x: self.x - other.x, y: self.y - other.y }
    fn operator-() -> Vec => Vec { x: -self.x, y: -self.y }
    fn operator*(scale: int) -> Vec => Vec { x: self.x * scale, y: self.y * scale }
    fn operator==(other: Vec) -> bool => self.x == other.x && self.y == other.y
    fn operator<(other: Vec) -> bool => self.x + self.y < other.x + other.y
    fn operator<=(other: Vec) -> bool => self.x + self.y <= other.x + other.y
}
impl Vec {
    fn operator/(divisor: int) -> Vec throws {
        if divisor == 0 {
            throw error("divide by zero")
        }
        return Vec { x: self.x / divisor, y: self.y / divisor }
    }
    fn operator>(other: Vec) -> bool => other < self
    fn operator>=(other: Vec) -> bool => other <= self
    fn operator!=(other: Vec) -> bool => !(self == other)
}
fn mark(n: int) -> Vec {
    println("mark ${n}")
    return Vec { x: n, y: 0 }
}
fn reflect(n: int) -> Vec {
    println("reflect ${n}")
    return Vec { x: n, y: 1 }
}
fn number(n: int) -> int {
    println("number ${n}")
    return n
}
fn main() throws {
    let v = Vec { x: 1, y: 2 }
    let w = Vec { x: 3, y: 4 }
    println((v + w).show(), (w - v).show(), (-v).show())
    println((v * 3).show())
    let ordered = mark(2) + mark(1)
    println(ordered.show())
    let reflected = (number(3) * v).show()
    println(reflected)
    println((4 * v).show())
    println((reflect(4) + v).show())
    println(v < w, v > w, v == Vec { x: 1, y: 2 }, v != w, v <= w, v >= w)
    println((w / 2).show())
    let recovered = (w / 0) catch err {
        println(err)
        Vec { x: 0, y: 0 }
    }
    println(recovered.show())
}`)
	out, err := exec.Command(bin).CombinedOutput()
	want := strings.Join([]string{
		"(4,6) (2,2) (-1,-2)",
		"(3,6)",
		"mark 2",
		"mark 1",
		"(3,0)",
		"number 3",
		"(3,6)",
		"(4,8)",
		"reflect 4",
		"(5,3)",
		"true false true true true false",
		"(1,2)",
		"divide by zero",
		"(0,0)",
	}, "\n") + "\n"
	if err != nil || strings.ReplaceAll(string(out), "\r\n", "\n") != want {
		t.Fatalf("%v:\n%s\nwant:\n%s", err, out, want)
	}
}

func TestOperatorOverloadingCrossPackage(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/op\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib/lib.gofa"), `package lib
pub struct Box {
    pub n: int
    pub fn operator+(other: Box) -> Box => Box { n: self.n + other.n }
    pub fn operator==(other: Box) -> bool => self.n == other.n
    pub fn operator-() -> Box => Box { n: -self.n }
}
struct Hidden {
    n: int
    fn operator+(other: Hidden) -> Hidden => Hidden { n: self.n + other.n }
}
pub fn hiddenAdd(a: Hidden, b: Hidden) -> int => (a + b).n
`)
	put(t, filepath.Join(root, "main.gofa"), `import gofa "lib"
fn main() {
    let a = lib.Box { n: 2 }
    let b = lib.Box { n: 5 }
    println((a + b).n, (-a).n, a == lib.Box { n: 2 }, a == b)
}`)
	runGenerated(t, runProject(t, root, false), map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 7 -2 true false
}
`})
}

func TestOperatorOverloadingDiagnostics(t *testing.T) {
	for src, want := range map[string]string{
		`fn operator+(a: int) -> int => a + 1 fn main() {}`:                                                  "requires a struct receiver",
		`struct V { x: int fn operator+() -> V => self } fn main() {}`:                                       "requires exactly one operand",
		`struct V { x: int fn operator+(a: V, b: V) -> V => self } fn main() {}`:                             "requires exactly one operand",
		`struct V { x: int fn operator+(a: V) -> V => self fn operator+(b: V) -> V => self } fn main() {}`:   "duplicate function V.operator+",
		`struct V { x: int fn operator<(o: V) -> V => self } fn main() {}`:                                   "operator < must return bool",
		`import gofa "lib" fn main() { let a = lib.T { n: 1 } let b = lib.T { n: 2 } let c = a + b }`:        "cannot use lib.T as lib.T in +",
		`struct V<T> { x: T fn operator+(o: V<T>) -> V<T> => self } fn main() {}`:                            "not supported on generic types",
		`struct V { x: int fn operator&&(o: V) -> V => self } fn main() {}`:                                  "unsupported overloaded operator",
		`struct V { x: int fn operator+(o: V) -> V => self } fn main() { let v = V { x: 1 } let x = v + 1 }`: "cannot use int as V in +",
		`struct V { x: int fn operator+(mut o: V) -> V => self } fn main() {}`:                               "cannot take a mutable parameter",
		`struct V { x: int mut fn operator+(o: V) -> V => self } fn main() {}`:                               "cannot be mutable",
		`struct V { x: int fn operator+(o: V) -> V throws { } } fn main() {}`:                                "missing return",
		`struct V { x: int fn operator+(o: V) -> V => self } fn main() { let v = V { x: 1 } let x = 1 + v }`: "cannot use int as V in +",
		`fn main() { let x = (1 + 2) catch err { 0 } }`:                                                      "operator + does not throw",
	} {
		if strings.Contains(src, `import gofa "lib"`) {
			root := t.TempDir()
			put(t, filepath.Join(root, "go.mod"), "module example.org/opd\n\ngo 1.23\n")
			put(t, filepath.Join(root, "lib/lib.gofa"), "package lib\npub struct T { pub n: int }")
			put(t, filepath.Join(root, "main.gofa"), src)
			proj, err := NewProject(root, false)
			if err == nil {
				err = proj.Load(proj.Target)
			}
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s: want %s got %v", src, want, err)
			}
			continue
		}
		if _, err := CompileStandalone(filepath.Join(t.TempDir(), "main.gofa"), strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %s got %v", src, want, err)
		}
	}
}
