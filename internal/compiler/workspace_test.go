package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestGoWorkspaceRuntime(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOWORK", "")
	put(t, filepath.Join(root, "go.work"), "go 1.23\n\nuse (\n\t./lib\n\t./app\n)\n")
	put(t, filepath.Join(root, "lib", "go.mod"), "module example.org/wslib\n\ngo 1.23\n")
	put(t, filepath.Join(root, "lib", "util", "util.go"), `package util

func Answer() int { return 42 }
func Twice[T any](v T) []T { return []T{v, v} }
`)
	app := filepath.Join(root, "app")
	put(t, filepath.Join(app, "go.mod"), "module example.org/wsapp\n\ngo 1.23\n")
	put(t, filepath.Join(app, "local", "local.gofa"), `package local
pub fn Label() -> string => "local"
`)
	put(t, filepath.Join(app, "main.gofa"), `import "example.org/wslib/util"
import gofa "local"

fn main() {
    println(util.Answer(), len(util.Twice("x") ?? []), local.Label())
}
`)
	p := runProject(t, app, false)
	if p.imp.workspace == nil || !samePath(p.imp.workspace.Path, filepath.Join(root, "go.work")) {
		t.Fatalf("workspace was not detected: %+v", p.imp.workspace)
	}
	if p.imp.vendorDir != "" || p.imp.modFlag() != "readonly" {
		t.Fatalf("unexpected workspace mode: vendor=%q mod=%q", p.imp.vendorDir, p.imp.modFlag())
	}
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 42 2 local
}
`})
}

func TestGoWorkspaceReplaceAndDisabled(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOWORK", "")
	put(t, filepath.Join(root, "go.work"), "go 1.23\n\nuse ./app\n\nreplace example.org/wsext => ./ext\n")
	put(t, filepath.Join(root, "ext", "go.mod"), "module example.org/wsext\n\ngo 1.23\n")
	put(t, filepath.Join(root, "ext", "value", "value.go"), "package value\nfunc Value() int { return 9 }\n")
	app := filepath.Join(root, "app")
	put(t, filepath.Join(app, "go.mod"), "module example.org/wsreplace\n\ngo 1.23\n\nrequire example.org/wsext v0.0.0\n")
	put(t, filepath.Join(app, "main.gofa"), `import "example.org/wsext/value"
fn main() { println(value.Value()) }
`)
	p := runProject(t, app, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 9
}
`})
	mainSrc, err := os.ReadFile(filepath.Join(app, "main.gofa"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compile(filepath.Join(app, "main.gofa"), strings.NewReader(string(mainSrc))); err != nil {
		t.Fatalf("single-file compile in workspace: %v", err)
	}

	t.Setenv("GOWORK", "off")
	t.Setenv("GOPROXY", "off")
	src, err := os.ReadFile(filepath.Join(app, "main.gofa"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Compile(filepath.Join(app, "main.gofa"), strings.NewReader(string(src))); err == nil || !strings.Contains(err.Error(), "gofa.import-unresolved") {
		t.Fatalf("GOWORK=off should reject unresolved workspace import, got %v", err)
	}

	t.Setenv("GOWORK", "")
	other := filepath.Join(root, "other")
	put(t, filepath.Join(other, "go.mod"), "module example.org/other\n\ngo 1.23\n")
	put(t, filepath.Join(other, "main.gofa"), "fn main() {}\n")
	if _, err := NewProject(other, false); err == nil || !strings.Contains(err.Error(), "not listed in workspace") {
		t.Fatalf("expected workspace membership diagnostic, got %v", err)
	}
}

func TestGoVendorRuntime(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOWORK", "")
	app := filepath.Join(root, "app")
	lib := filepath.Join(root, "lib")
	put(t, filepath.Join(lib, "go.mod"), "module example.org/vlib\n\ngo 1.23\n")
	put(t, filepath.Join(lib, "u", "u.go"), "package u\nfunc Value() int { return 7 }\n")
	put(t, filepath.Join(app, "go.mod"), `module example.org/vapp

go 1.23

require example.org/vlib v0.0.0

replace example.org/vlib => ../lib
`)
	put(t, filepath.Join(app, "main.gofa"), `import "example.org/vlib/u"
fn main() { println(u.Value()) }
`)
	put(t, filepath.Join(app, "deps.go"), "package main\nimport _ \"example.org/vlib/u\"\n")
	vendor := exec.Command("go", "mod", "vendor")
	vendor.Dir = canonicalPath(app)
	vendor.Env = withEnv(os.Environ(), "GOWORK=off", "GOFLAGS=")
	if out, err := vendor.CombinedOutput(); err != nil {
		t.Fatalf("go mod vendor: %v %s", err, out)
	}
	if err := os.Remove(filepath.Join(app, "deps.go")); err != nil {
		t.Fatal(err)
	}
	p := runProject(t, app, false)
	if p.imp.vendorDir == "" || p.imp.modFlag() != "vendor" {
		t.Fatalf("vendor mode was not detected: vendor=%q mod=%q", p.imp.vendorDir, p.imp.modFlag())
	}
	// The vendored module wins over later edits to the replacement source.
	put(t, filepath.Join(lib, "u", "u.go"), "package u\nfunc Value() int { return 99 }\n")
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 7
}
`})
	// Editing the vendored source invalidates compilation and affects output.
	put(t, filepath.Join(app, "vendor", "example.org", "vlib", "u", "u.go"), "package u\nfunc Value() int { return 11 }\n")
	p = runProject(t, app, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 11
}
`})
}

func TestGoWorkspaceVendorRuntime(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOWORK", "")
	work := filepath.Join(root, "go.work")
	put(t, work, "go 1.23\n\nuse ./app\n\nreplace example.org/wsvendor => ./ext\n")
	ext := filepath.Join(root, "ext")
	put(t, filepath.Join(ext, "go.mod"), "module example.org/wsvendor\n\ngo 1.23\n")
	put(t, filepath.Join(ext, "p", "p.go"), "package p\nfunc Value() int { return 5 }\n")
	app := filepath.Join(root, "app")
	put(t, filepath.Join(app, "go.mod"), "module example.org/wsvendorapp\n\ngo 1.23\n\nrequire example.org/wsvendor v0.0.0\n")
	put(t, filepath.Join(app, "main.gofa"), "import \"example.org/wsvendor/p\"\nfn main() { println(p.Value()) }\n")
	put(t, filepath.Join(app, "deps.go"), "package main\nimport _ \"example.org/wsvendor/p\"\n")
	vendor := exec.Command("go", "work", "vendor")
	vendor.Dir = canonicalPath(root)
	vendor.Env = withEnv(os.Environ(), "GOWORK="+canonicalPath(work), "GOFLAGS=")
	if out, err := vendor.CombinedOutput(); err != nil {
		t.Fatalf("go work vendor: %v %s", err, out)
	}
	if err := os.Remove(filepath.Join(app, "deps.go")); err != nil {
		t.Fatal(err)
	}
	// Later edits to the replaced module must not override the vendored copy.
	put(t, filepath.Join(ext, "p", "p.go"), "package p\nfunc Value() int { return 6 }\n")
	p := runProject(t, app, false)
	if p.imp.vendorDir == "" || !samePath(p.imp.vendorDir, filepath.Join(root, "vendor")) || p.imp.modFlag() != "vendor" {
		t.Fatalf("workspace vendor mode not detected: vendor=%q mod=%q", p.imp.vendorDir, p.imp.modFlag())
	}
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 5
}
`})
}

func TestCheckerInvalidatesWorkspaceAndVendorManifests(t *testing.T) {
	t.Run("workspace", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("GOWORK", "")
		work := filepath.Join(root, "go.work")
		put(t, work, "go 1.23\n\nuse (\n\t./lib\n\t./app\n)\n")
		put(t, filepath.Join(root, "lib", "go.mod"), "module example.org/manifestlib\n\ngo 1.23\n")
		put(t, filepath.Join(root, "lib", "util", "util.go"), "package util\nfunc Value() int { return 3 }\n")
		app := filepath.Join(root, "app")
		put(t, filepath.Join(app, "go.mod"), "module example.org/manifestapp\n\ngo 1.23\n")
		mainFile := filepath.Join(app, "main.gofa")
		src := "import \"example.org/manifestlib/util\"\nfn main() { println(util.Value()) }\n"
		put(t, mainFile, src)
		c := &Checker{}
		overlay := map[string][]byte{mainFile: []byte(src)}
		if err := c.Check(mainFile, overlay); err != nil {
			t.Fatal(err)
		}
		first := c.resolver
		if err := c.Check(mainFile, overlay); err != nil {
			t.Fatal(err)
		}
		if c.resolver != first {
			t.Fatal("unchanged workspace manifest should reuse resolver")
		}
		put(t, work, "go 1.23\n\n// changed manifest\nuse (\n\t./lib\n\t./app\n)\n")
		if err := c.Check(mainFile, overlay); err != nil {
			t.Fatal(err)
		}
		if c.resolver == first {
			t.Fatal("go.work change should rebuild resolver")
		}
	})

	t.Run("vendor", func(t *testing.T) {
		root := t.TempDir()
		t.Setenv("GOWORK", "off")
		put(t, filepath.Join(root, "go.mod"), "module example.org/manifestvendor\n\ngo 1.23\n")
		modules := filepath.Join(root, "vendor", "modules.txt")
		put(t, modules, "## workspace\n")
		p, err := NewProject(root, false)
		if err != nil {
			t.Fatal(err)
		}
		first := projectManifest(p)
		put(t, modules, "## workspace\n# changed\n")
		p, err = NewProject(root, false)
		if err != nil {
			t.Fatal(err)
		}
		if projectManifest(p) == first {
			t.Fatal("vendor/modules.txt change should change project manifest")
		}
	})
}
