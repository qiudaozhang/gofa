package compiler

import (
	"strings"
	"testing"
)

func TestDeclarationTypeDiagnostics(t *testing.T) {
	cases := []struct {
		name, src, want, code string
	}{
		{
			"unknown struct field type",
			`struct S { value: Missing } fn main() {}`,
			"unknown type Missing", "gofa.unknown-name",
		},
		{
			"duplicate struct field",
			`struct S { value: int value: string } fn main() {}`,
			"duplicate field value", "gofa.duplicate-declaration",
		},
		{
			"unknown enum field type",
			`enum E { A(value: Missing) } fn main() {}`,
			"unknown type Missing", "gofa.unknown-name",
		},
		{
			"unknown interface method type",
			`interface I { fn run(value: Missing) -> Nope } fn main() {}`,
			"unknown type Missing", "gofa.unknown-name",
		},
		{
			"unknown function result type",
			`fn f() -> Missing { return 1 } fn main() {}`,
			"unknown type Missing", "gofa.unknown-name",
		},
		{
			"unknown generic constraint",
			`fn f<T: Missing>(x: T) -> T => x fn main() {}`,
			"unknown type Missing", "gofa.unknown-name",
		},
		{
			"invalid generic constraint",
			`fn f<T: int>(x: T) -> T => x fn main() {}`,
			"invalid constraint int for type parameter T", "gofa.semantic-error",
		},
		{
			"generic struct wrong arity",
			`struct Box<T> { value: T } fn use(x: Box) {} fn main() {}`,
			"wrong number of type arguments for Box: got 0, want 1", "gofa.semantic-error",
		},
		{
			"generic struct explicit arity",
			`struct Box<T> { value: T } fn use(x: Box<int, string>) {} fn main() {}`,
			"wrong number of type arguments for Box: got 2, want 1", "gofa.semantic-error",
		},
		{
			"builtin not generic",
			`fn use(x: int<string>) {} fn main() {}`,
			"int is not a generic type", "gofa.semantic-error",
		},
		{
			"type parameter not generic",
			`fn use<T>(x: T<int>) {} fn main() {}`,
			"type parameter T cannot take type arguments", "gofa.semantic-error",
		},
		{
			"unknown Go type",
			`import "strconv" fn use(x: strconv.NoSuch) {} fn main() {}`,
			"unknown type strconv.NoSuch", "gofa.unknown-name",
		},
		{
			"Go value used as type",
			`import "strconv" fn use(x: strconv.Atoi) {} fn main() {}`,
			"unknown type strconv.Atoi", "gofa.unknown-name",
		},
		{
			"unknown local type annotation",
			`fn main() { let x: Missing? = nil }`,
			"unknown type Missing", "gofa.unknown-name",
		},
		{
			"map key must be comparable",
			`fn use(m: Map<List<int>, string>) {} fn main() {}`,
			"map key type []int is not comparable", "gofa.semantic-error",
		},
		{
			"unconstrained type parameter map key",
			`fn use<T>(m: Map<T, string>) {} fn main() {}`,
			"map key type T is not comparable", "gofa.semantic-error",
		},
		{
			"comparable constraint map key is valid",
			`fn use<T: comparable>(m: Map<T, string>) {} fn main() {}`,
			"", "",
		},
		{
			"method field collision",
			`struct S { value: int fn value() -> int => self.value } fn main() {}`,
			"duplicate field or method name value on S", "gofa.duplicate-declaration",
		},
		{
			"public struct needs uppercase name",
			`pub struct item { value: int } fn main() {}`,
			"public struct item must start with an uppercase letter", "gofa.semantic-error",
		},
		{
			"public enum needs uppercase name",
			`pub enum mode { A } fn main() {}`,
			"public enum mode must start with an uppercase letter", "gofa.semantic-error",
		},
		{
			"public interface needs uppercase name",
			`pub interface named { fn name() -> string } fn main() {}`,
			"public interface named must start with an uppercase letter", "gofa.semantic-error",
		},
		{
			"interface constraint is valid",
			`interface Named { fn name() -> string } struct User { fn name() -> string => "Ada" } fn show<T: Named>(x: T) -> string => x.name() fn main() { println(show(User {})) }`,
			"", "",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := Compile("check.gofa", strings.NewReader(tc.src))
			if tc.want == "" {
				if err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				return
			}
			if err == nil {
				t.Fatalf("expected %q", tc.want)
			}
			found := false
			for _, p := range Diagnostics(err) {
				if strings.Contains(p.Message, tc.want) {
					found = true
					if p.Code != tc.code {
						t.Fatalf("diagnostic %q code = %q, want %q", p.Message, p.Code, tc.code)
					}
					if p.Line == 0 || p.Column == 0 {
						t.Fatalf("diagnostic %q has no position: %+v", p.Message, p)
					}
				}
			}
			if !found {
				t.Fatalf("got %v, want diagnostic containing %q", err, tc.want)
			}
		})
	}
}
