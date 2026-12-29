package compiler

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCrossModuleGofaImportRuntime(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "app")
	lib := filepath.Join(root, "lib")
	put(t, filepath.Join(lib, "go.mod"), "module example.org/lib\n\ngo 1.23\n")
	put(t, filepath.Join(lib, "model", "model.gofa"), `package model
pub struct Item {
    pub Name: string
}
pub fn make(name: string) -> Item => Item { Name: name }
pub fn maybe(name: string) -> string? {
    if name == "" { return nil }
    return name
}
`)
	put(t, filepath.Join(lib, "service", "service.gofa"), `package service
import gofa "model"
pub fn describe(item: model.Item) -> string => "item:" + item.Name
pub fn maybeOr(name: string, fallback: string) -> string {
    return match model.maybe(name) {
        nil => fallback,
        Some(value) => value,
    }
}
`)
	put(t, filepath.Join(app, "go.mod"), `module example.org/app

go 1.23

require example.org/lib v0.0.0

replace example.org/lib => ../lib
`)
	put(t, filepath.Join(app, "main.gofa"), `import gofa "example.org/lib/model" as m
import gofa "example.org/lib/service" as s

fn main() {
    let item = m.make("apple")
    println(s.describe(item), s.maybeOr("", "none"), s.maybeOr("ok", "none"), m.maybe("") ?? "missing", m.maybe("yes") ?? "missing")
}
`)
	p := runProject(t, app, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // item:apple none ok missing yes
}
`})
}

func TestCrossModuleGofaImportCycle(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "app")
	a := filepath.Join(root, "a")
	b := filepath.Join(root, "b")
	put(t, filepath.Join(a, "go.mod"), "module example.org/a\n\ngo 1.23\nrequire example.org/b v0.0.0\nreplace example.org/b => ../b\n")
	put(t, filepath.Join(a, "a.gofa"), `package a
import gofa "example.org/b"
pub fn Value() -> int => b.Value()
`)
	put(t, filepath.Join(b, "go.mod"), "module example.org/b\n\ngo 1.23\nrequire example.org/a v0.0.0\nreplace example.org/a => ../a\n")
	put(t, filepath.Join(b, "b.gofa"), `package b
import gofa "example.org/a"
pub fn Value() -> int => a.Value()
`)
	put(t, filepath.Join(app, "go.mod"), `module example.org/app

go 1.23

require (
    example.org/a v0.0.0
    example.org/b v0.0.0
)

replace example.org/a => ../a
replace example.org/b => ../b
`)
	put(t, filepath.Join(app, "main.gofa"), `import gofa "example.org/a"
fn main() { println(a.Value()) }
`)
	p, err := NewProject(app, false)
	if err != nil {
		t.Fatal(err)
	}
	if err = p.Load(p.Target); err == nil || !strings.Contains(err.Error(), "cycle") {
		t.Fatalf("expected cross-module cycle error, got %v", err)
	}
}

func TestCrossModuleGofaWorkspaceOverride(t *testing.T) {
	root := t.TempDir()
	t.Setenv("GOWORK", "")
	app := filepath.Join(root, "app")
	lib := filepath.Join(root, "lib")
	put(t, filepath.Join(root, "go.work"), "go 1.23\n\nuse (\n\t./app\n\t./lib\n)\n")
	put(t, filepath.Join(app, "go.mod"), "module example.org/wsapp\n\ngo 1.23\n")
	put(t, filepath.Join(lib, "go.mod"), "module example.org/wslib\n\ngo 1.23\n")
	put(t, filepath.Join(lib, "text", "text.gofa"), `package text
pub fn Value() -> string => "workspace"
`)
	put(t, filepath.Join(app, "main.gofa"), `import gofa "example.org/wslib/text"
fn main() { println(text.Value()) }
`)
	bin := compileProjectBinary(t, app)
	out, err := filepath.Abs(bin)
	if err != nil {
		t.Fatal(err)
	}
	stdout, stderr, code := runProgram(t, out, app, nil, nil, "")
	if code != 0 || stderr != "" || stdout != "workspace\n" {
		t.Fatalf("workspace output: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
	put(t, filepath.Join(lib, "text", "text.gofa"), `package text
pub fn Value() -> string => "overridden"
`)
	bin2 := compileProjectBinary(t, app)
	stdout, stderr, code = runProgram(t, bin2, app, nil, nil, "")
	if code != 0 || stderr != "" || stdout != "overridden\n" {
		t.Fatalf("workspace override output: code=%d stdout=%q stderr=%q", code, stdout, stderr)
	}
}

func TestCrossModuleGofaMVSSelectsOneModule(t *testing.T) {
	root := t.TempDir()
	app := filepath.Join(root, "app")
	lib := filepath.Join(root, "lib")
	mid := filepath.Join(root, "mid")
	put(t, filepath.Join(lib, "go.mod"), "module example.org/mvslib\n\ngo 1.23\n")
	put(t, filepath.Join(lib, "model", "model.gofa"), `package model
pub struct Box { pub Value: int }
`)
	put(t, filepath.Join(lib, "use", "use.gofa"), `package use
import gofa "example.org/mvslib/model"
pub fn Get(b: model.Box) -> int => b.Value
`)
	put(t, filepath.Join(mid, "go.mod"), "module example.org/mvsmid\n\ngo 1.23\n\nrequire example.org/mvslib v1.0.0\n")
	put(t, filepath.Join(mid, "mid.go"), "package mvsmid\nfunc Tag() string { return \"mid\" }\n")
	put(t, filepath.Join(app, "go.mod"), `module example.org/mvsapp

go 1.23

require (
    example.org/mvslib v1.2.0
    example.org/mvsmid v0.0.0
)

replace example.org/mvslib => ../lib
replace example.org/mvsmid => ../mid
`)
	put(t, filepath.Join(app, "main.gofa"), `import gofa "example.org/mvslib/model"
import gofa "example.org/mvslib/use"
import "example.org/mvsmid"
fn main() {
    println(use.Get(model.Box { Value: 42 }), mvsmid.Tag())
}
`)
	p := runProject(t, app, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 42 mid
}
`})
}

func compileProjectBinary(t *testing.T, dir string) string {
	t.Helper()
	p := runProject(t, dir, false)
	gen := t.TempDir()
	if err := p.Write(gen); err != nil {
		t.Fatal(err)
	}
	bin := testExe(t.TempDir(), "app")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = canonicalPath(gen)
	cmd.Env = withEnv(os.Environ(), "GOWORK=off")
	if _, err := os.Stat(filepath.Join(gen, "go.work")); err == nil {
		cmd.Env = withEnv(os.Environ(), "GOWORK="+canonicalPath(filepath.Join(gen, "go.work")))
		cmd.Args = []string{"go", "build", "-mod=readonly", "-o", bin, "."}
	} else if _, err := os.Stat(filepath.Join(gen, "vendor", "modules.txt")); err == nil {
		cmd.Args = []string{"go", "build", "-mod=vendor", "-o", bin, "."}
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v: %s", err, out)
	}
	return bin
}

func TestM19PathsSpacesUnicodeSymlinkAndReplace(t *testing.T) {
	root := filepath.Join(t.TempDir(), "工作 区")
	t.Setenv("GOWORK", "")
	app := filepath.Join(root, "app")
	realExt := filepath.Join(root, "real extension")
	linkExt := filepath.Join(root, "linked extension")
	put(t, filepath.Join(realExt, "go.mod"), "module example.org/ext\n\ngo 1.23\n")
	put(t, filepath.Join(realExt, "util", "util.go"), "package util\nfunc Value() string { return \"42\" }\n")
	if err := os.Symlink(realExt, linkExt); err != nil {
		t.Skipf("symlink unavailable on this platform: %v", err)
	}
	put(t, filepath.Join(root, "go.work"), "go 1.23\n\nuse (\n\t\"./app\"\n)\n\nreplace example.org/ext => \"./linked extension\"\n")
	put(t, filepath.Join(app, "go.mod"), "module example.org/app\n\ngo 1.23\n\nrequire example.org/ext v0.0.0\n")
	put(t, filepath.Join(app, "models", "models.gofa"), "package models\npub fn Label() -> string => \"路径\"\n")
	put(t, filepath.Join(app, "main.gofa"), `import "example.org/ext/util"
import gofa "models"

fn main() {
    println(util.Value(), models.Label())
}
`)
	p := runProject(t, app, false)
	runGenerated(t, p, map[string]string{"main_test.go": `package main
func Example() {
 main()
 // Output:
 // 42 路径
}
`})
}

func TestLoadRetriesFailedPackage(t *testing.T) {
	root := t.TempDir()
	put(t, filepath.Join(root, "go.mod"), "module example.org/app\n\ngo 1.23\n")
	file := filepath.Join(root, "main.gofa")
	put(t, file, "fn main() { println(unknown) }\n")
	p, err := NewProject(root, false)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 2; i++ {
		if err := p.Load("."); err == nil {
			t.Fatalf("attempt %d accepted invalid source", i+1)
		}
	}
	put(t, file, "fn main() { println(1) }\n")
	if err := p.Load("."); err != nil || len(p.Files["gofa.go"]) == 0 {
		t.Fatalf("retry after correction: %v", err)
	}
}

func TestVendorManifestRetry(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, GofaVendorFile)
	put(t, file, `{"version":1,"modules":[{"path":"example.org/lib","dir":"lib"},{"path":"example.org/bad","dir":".."}]}`)
	p := &Project{Module: "example.org/app", Root: t.TempDir(), imp: &resolver{vendorDir: dir}}
	for i := 0; i < 2; i++ {
		if err := p.ensureGofaModules(); err == nil {
			t.Fatal("accepted partial module list")
		}
	}
	put(t, file, `{"version":1}`)
	if err := p.ensureGofaModules(); err != nil || p.matchGofaModule("example.org/lib") != nil {
		t.Fatalf("stale vendor entry after retry: %v", err)
	}
}

func TestNestedModuleOverlay(t *testing.T) {
	t.Setenv("GOWORK", "off")
	root := t.TempDir()
	app, lib := filepath.Join(root, "app"), filepath.Join(root, "lib")
	put(t, filepath.Join(app, "go.mod"), "module example.org/app\n\ngo 1.23\n\nrequire example.org/app/lib v0.0.0\nreplace example.org/app/lib => ../lib\n")
	put(t, filepath.Join(lib, "go.mod"), "module example.org/app/lib\n\ngo 1.23\n")
	file := filepath.Join(app, "main.gofa")
	put(t, file, `import gofa "example.org/app/lib"
fn main() { println(lib.answer()) }
`)
	target, err := ResolveGofaSourceDir(file, "example.org/app/lib")
	if err != nil || !samePath(target, lib) {
		t.Fatalf("nested module: %s, %v", target, err)
	}
	source := filepath.Join(target, "lib.gofa")
	overlay := map[string][]byte{source: []byte("package lib\npub fn answer() -> int => 42\n")}
	var checker Checker
	if err := checker.Check(file, overlay); err != nil {
		t.Fatal(err)
	}
	overlay[source] = []byte("package lib\npub fn answer() -> int => missing\n")
	if err := checker.Check(file, overlay); err == nil {
		t.Fatal("ignored updated dependency overlay")
	}
}
