package compiler

import (
	"strings"
	"testing"
)

func FuzzParseAndFormat(f *testing.F) {
	for _, seed := range []string{
		"fn main() {}",
		"fn main() {\n    println(\"hello ${1 + 2}\")\n}\n",
		"struct Box<T> {\n    value: T\n}\n",
		"enum Command {\n    Add(title: string)\n    ListAll\n}\n",
		"fn f() throws { try g() catch err { throw wrap(err, \"bad\") } }\n",
		"/* comment */ fn main() { let x = [1, 2] }",
		"\"unterminated",
		"",
	} {
		f.Add(seed)
	}
	f.Fuzz(func(t *testing.T, src string) {
		if len(src) > 64<<10 {
			t.Skip()
		}
		_, _ = parseUnit("fuzz.gofa", strings.NewReader(src))
		_, _ = Format("fuzz.gofa", []byte(src))
	})
}
