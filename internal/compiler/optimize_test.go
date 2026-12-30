package compiler

import (
	"strings"
	"testing"
)

func TestIndependentIROptimizations(t *testing.T) {
	for _, opts := range []irOptimizations{{}, {scalarFormatting: true}, {listPreallocation: true}, {scalarFormatting: true, listPreallocation: true}} {
		start, end, idx, items := irIdent("__gofa1"), irIdent("__gofa2"), irIdent("__gofa3"), irIdent("items")
		body := []irStmt{
			irVar{name: "items", typ: "[]string", init: irComposite{typ: "[]string"}},
			irOne(":=", start, irLit{"0"}), irOne(":=", end, irLit{"5"}),
			irFor{init: irOne(":=", idx, start), cond: irBinary{op: "<", x: idx, y: end}, postfix: "++", postExpr: idx,
				body: []irStmt{irOne("=", items, irCallNamed("append", items, irFormat{x: idx, typ: typeBasic("int")}))}},
		}
		imports := map[string]string{}
		var out strings.Builder
		renderIRBody(&out, opts.run(body, imports), "", nil)
		code := out.String()
		if strings.Contains(code, "make([]string") != opts.listPreallocation ||
			strings.Contains(code, "__gofaStrconv.Itoa") != opts.scalarFormatting ||
			strings.Contains(code, "__gofaFmt.Sprint") == opts.scalarFormatting ||
			(imports["strconv"] != "") != opts.scalarFormatting || (imports["fmt"] != "") == opts.scalarFormatting {
			t.Fatalf("options %+v, imports %v:\n%s", opts, imports, code)
		}
	}
}

func TestIRNestedFormatting(t *testing.T) {
	runSnippet(t, `
fn main() {
    let x = 3
    let m = {"key-${x}": true}
    let ys = [1, 2].map(n => "n=${n}")
    println(m["key-3"] ?? false, ys[1], "${true}", "${[4,5]}")
}
`, "true n=2 true [4 5]\n")
}
