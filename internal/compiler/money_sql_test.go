package compiler

import (
	"os/exec"
	"strings"
	"testing"
)

func TestExactJSONMoneyAndSQLInterop(t *testing.T) {
	bin := compileStandaloneBinary(t, `import std "sql"
import std "money"
import std "json"
import std "dynamic"
import "context" as ctx
import "database/sql" as other
import "fmt"
import "slices"

fn transaction(db: *other.DB) throws {
    let tx = sql.begin(ctx.Background() ?? throw error("missing context"), db)
    defer discard tx.Rollback()
    tx.Commit()
}

fn main() throws {
    let parts: List<List<int>> = [[1], [2]]
    println(slices.Concat(...parts) ?? [])
    let values: List<any> = [1, "test"]
    println(fmt.Sprintf("%d %s", ...values))
    let fields = json.parseObject("{\"amount\":9007199254740993.10,\"note\":null,\"zero\":0,\"flag\":false}")
    for key in ["amount", "note", "other", "zero", "flag"] {
        let text = match json.lookup(fields, key) {
            json.Member.Present(v) => dynamic.text(v) ?? "present",
            json.Member.Null => "null",
            json.Member.Missing => "missing",
        }
        println(text)
    }
    let hi = money.parse("92233720368547758.07")
    let lo = money.parse("-92233720368547758.08")
    println(money.format(hi), money.format(lo))
    let a = money.add(hi, 1) catch err { 0 }
    let b = money.subtract(lo, 1) catch err { 0 }
    let c = money.multiply(hi, 2) catch err { 0 }
    println(a, b, c)
    for input in ["1.005", "1e2", "92233720368547758.08", ".", "-.5", "1.", "1x"] {
        let rejected = money.parse(input) catch err { -1 }
        println(rejected)
    }
    println(money.format(money.add(money.parse("0.1"), money.parse("0.20"))))
}`)
	out, err := exec.Command(bin).CombinedOutput()
	want := "[1 2]\n1 test\n9007199254740993.10\nnull\nmissing\n0\npresent\n92233720368547758.07 -92233720368547758.08\n0 0 0\n" + strings.Repeat("-1\n", 7) + "0.30\n"
	if err != nil || string(out) != want {
		t.Fatalf("%v: %s", err, out)
	}
}

func TestGoSpreadDiagnostics(t *testing.T) {
	for expr, want := range map[string]string{
		"fmt.Sprint(...args, 1)":      "spread argument must be last",
		"fmt.Sprint(1, ...args)":      "spread requires one list",
		"fmt.Print(...args, ...args)": "spread argument must be last",
		"println(...args)":            "spread requires a variadic Go",
	} {
		src := "import \"fmt\"\nfn main() { let args: List<any> = [1]\n" + expr + "\n}"
		if _, err := Compile("bad.gofa", strings.NewReader(src)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: want %q, got %v", expr, want, err)
		}
	}
}
