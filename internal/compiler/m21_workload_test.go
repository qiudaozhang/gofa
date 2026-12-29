package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func copyTestTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, entry os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		if rel == ".git" {
			return filepath.SkipDir
		}
		target := filepath.Join(dst, rel)
		if entry.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestOrderExampleDetectsNewOutcomeBranch(t *testing.T) {
	root := filepath.Join(t.TempDir(), "orders")
	copyTestTree(t, "../../examples/orders", root)
	domainPath := filepath.Join(root, "domain", "domain.gofa")
	data, err := os.ReadFile(domainPath)
	if err != nil {
		t.Fatal(err)
	}
	updated := strings.Replace(string(data), "    OverLimit(customer: string, limit: int)\n", "    OverLimit(customer: string, limit: int)\n    Suspended(customer: string)\n", 1)
	if updated == string(data) {
		t.Fatal("expected OverLimit variant in order domain")
	}
	if err := os.WriteFile(domainPath, []byte(updated), 0o644); err != nil {
		t.Fatal(err)
	}
	p, err := NewProject(root, false)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Load(p.Target)
	if err == nil {
		t.Fatal("expected missing SubmitOutcome.Suspended diagnostic")
	}
	text := Explain(err)
	if !strings.Contains(text, "error: non-exhaustive match") || !strings.Contains(text, "SubmitOutcome.Suspended") || !strings.Contains(text, "handler.gofa") || strings.Contains(text, "gofa.") {
		t.Fatalf("unexpected missing-branch diagnostic:\n%s", text)
	}
}

func TestInventoryCLIWorkload(t *testing.T) {
	p := runProject(t, "../../examples/inventory", false)
	gen := t.TempDir()
	if err := p.Write(gen); err != nil {
		t.Fatal(err)
	}
	bin := testExe(t.TempDir(), "inventory")
	build := exec.Command("go", "build", "-o", bin, ".")
	build.Dir = gen
	build.Env = withEnv(os.Environ(), "GOWORK=off", "GOPROXY=off", "GOSUMDB=off")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("build inventory: %v: %s", err, out)
	}

	dir := t.TempDir()
	input := filepath.Join(dir, "items.txt")
	output := filepath.Join(dir, "report.txt")
	if err := os.WriteFile(input, []byte("b|Beta|2|15\na|Alpha|1|100\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, input, output)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
		t.Fatalf("inventory run: %v: %s", err, out)
	}
	got, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	want := "sku|name|quantity|total\na|Alpha|1|100\nb|Beta|2|30\nTOTAL||3|130\n"
	if string(got) != want {
		t.Fatalf("report = %q, want %q", got, want)
	}

	// A malformed line must fail without replacing the previous report.
	if err := os.WriteFile(output, []byte("previous\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(input, []byte("ok|Okay|1|2\nbroken\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd = exec.Command(bin, input, output)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "line 2") {
		t.Fatalf("bad input: err=%v out=%s", err, out)
	}
	got, err = os.ReadFile(output)
	if err != nil || string(got) != "previous\n" {
		t.Fatalf("output changed after failure: %q, %v", got, err)
	}

	// Empty stdin produces the stable empty report on stdout.
	cmd = exec.Command(bin, "-")
	cmd.Dir = dir
	out, err = cmd.CombinedOutput()
	if err != nil || string(out) != "sku|name|quantity|total\nTOTAL||0|0\n" {
		t.Fatalf("empty stdin: err=%v out=%q", err, out)
	}
}

func TestGetEntryRequiresDestructuringDiagnostic(t *testing.T) {
	_, err := Compile("map.gofa", strings.NewReader(`fn main() {
    let m: Map<string, int> = { "a": 1 }
    let entry = m.getEntry("a")
    println(entry)
}
`))
	if err == nil || !strings.Contains(err.Error(), "getEntry requires destructuring") {
		t.Fatalf("expected destructuring diagnostic, got %v", err)
	}
}

func TestMissingLocalGofaImportReportsCode(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/badimport\n\ngo 1.23\n")
	put(t, filepath.Join(root, "main.gofa"), "import gofa \"missing\"\nfn main() {}\n")
	p, err := NewProject(root, false)
	if err != nil {
		t.Fatal(err)
	}
	err = p.Load(p.Target)
	if err == nil {
		t.Fatal("expected missing import error")
	}
	text := Explain(err)
	for _, want := range []string{"error: cannot resolve local Gofa package", "main.gofa", "missing"} {
		if !strings.Contains(text, want) {
			t.Fatalf("missing %q in diagnostic:\n%s", want, text)
		}
	}
	if strings.Contains(text, "gofa.import-unresolved") {
		t.Fatalf("CLI explanation leaked machine code:\n%s", text)
	}
	if problems := Diagnostics(err); len(problems) != 1 || problems[0].Code != CodeImportUnresolved {
		t.Fatalf("machine diagnostic code = %+v", problems)
	}
}
