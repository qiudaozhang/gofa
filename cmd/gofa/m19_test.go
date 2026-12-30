package main

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"gofa/internal/version"
)

func buildCLI(t *testing.T) string {
	t.Helper()
	bin := testExe(filepath.Join(t.TempDir(), "gofa"))
	cmd := exec.Command("go", "build", "-o", bin, ".")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build cli: %v: %s", err, out)
	}
	return bin
}

func runCLI(t *testing.T, bin, dir string, env []string, args ...string) (string, error) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = withEnv(os.Environ(), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func mustWrite(t *testing.T, path, src string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(src), 0644); err != nil {
		t.Fatal(err)
	}
}

func TestProjectInitTidyVendorOffline(t *testing.T) {
	root := t.TempDir()
	bin := buildCLI(t)
	t.Setenv("GOWORK", "off")
	t.Setenv("GOFA_CACHE_DIR", filepath.Join(root, "gofa-cache"))
	app := filepath.Join(root, "app")
	out, err := runCLI(t, bin, root, nil, "init", "--module", "example.org/demo", "app")
	if err != nil || !strings.Contains(out, "created") {
		t.Fatalf("init: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(app, "go.mod")); err != nil {
		t.Fatal(err)
	}
	if out, err = runCLI(t, bin, app, nil, "test", "."); err != nil {
		t.Fatalf("init test: %v: %s", err, out)
	}
	// Non-empty directories must never be overwritten.
	if _, err = runCLI(t, bin, root, nil, "init", "app"); err == nil {
		t.Fatal("init should refuse non-empty directory")
	}
	// Two-package application with a local Gofa package.
	mustWrite(t, filepath.Join(app, "lib", "lib.gofa"), `package lib
pub fn Greeting() -> string => "local"
`)
	// A Go dependency and a Gofa dependency used only from Gofa, plus a stale
	// requirement that tidy should remove.
	dep := filepath.Join(root, "dep")
	stale := filepath.Join(root, "stale")
	glib := filepath.Join(root, "glib")
	mustWrite(t, filepath.Join(dep, "go.mod"), "module example.org/dep\n\ngo 1.23\n")
	mustWrite(t, filepath.Join(dep, "dep.go"), "package dep\nfunc Answer() int { return 42 }\n")
	mustWrite(t, filepath.Join(stale, "go.mod"), "module example.org/stale\n\ngo 1.23\n")
	mustWrite(t, filepath.Join(stale, "stale.go"), "package stale\nfunc Old() int { return 1 }\n")
	mustWrite(t, filepath.Join(glib, "go.mod"), "module example.org/glib\n\ngo 1.23\n")
	mustWrite(t, filepath.Join(glib, "util", "util.gofa"), `package util
pub fn Label() -> string => "glib"
`)
	mustWrite(t, filepath.Join(app, "main.gofa"), `import "example.org/dep"
import gofa "example.org/glib/util"
import gofa "lib"

fn main() {
    println(lib.Greeting(), util.Label(), dep.Answer())
}
`)
	mustWrite(t, filepath.Join(app, "go.mod"), `module example.org/demo

go 1.23

require (
	example.org/dep v0.0.0
	example.org/glib v0.0.0
	example.org/stale v0.0.0
)

replace example.org/dep => ../dep
replace example.org/glib => ../glib
replace example.org/stale => ../stale
`)
	beforeMod, _ := os.ReadFile(filepath.Join(app, "go.mod"))
	out, err = runCLI(t, bin, app, nil, "tidy", "--dry-run")
	if err != nil || !strings.Contains(out, "--- a/go.mod") || !strings.Contains(out, "+") {
		t.Fatalf("tidy dry-run diff: %v: %s", err, out)
	}
	afterDry, _ := os.ReadFile(filepath.Join(app, "go.mod"))
	if string(beforeMod) != string(afterDry) {
		t.Fatal("tidy --dry-run changed go.mod")
	}
	out, err = runCLI(t, bin, app, nil, "tidy")
	if err != nil || !strings.Contains(out, "--- a/go.mod") {
		t.Fatalf("tidy: %v: %s", err, out)
	}
	mod, _ := os.ReadFile(filepath.Join(app, "go.mod"))
	if strings.Contains(string(mod), "example.org/stale") && strings.Contains(string(mod), "require example.org/stale") {
		t.Fatalf("tidy did not remove stale requirement:\n%s", mod)
	}
	if !strings.Contains(string(mod), "example.org/dep") || !strings.Contains(string(mod), "example.org/glib") {
		t.Fatalf("tidy dropped Gofa-only dependency:\n%s", mod)
	}
	out, err = runCLI(t, bin, app, nil, "run", ".")
	if err != nil || out != "local glib 42\n" {
		t.Fatalf("run after tidy: %v: %q", err, out)
	}
	out, err = runCLI(t, bin, app, nil, "vendor", "--dry-run")
	if err != nil || !strings.Contains(out, "vendor/modules.txt") || !strings.Contains(out, "vendor/gofa-modules.json") {
		t.Fatalf("vendor dry-run: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(app, "vendor")); !os.IsNotExist(err) {
		t.Fatalf("vendor --dry-run left vendor directory: %v", err)
	}
	out, err = runCLI(t, bin, app, nil, "vendor")
	if err != nil || !strings.Contains(out, "gofa-modules.json") {
		t.Fatalf("vendor: %v: %s", err, out)
	}
	for _, file := range []string{
		"vendor/__gofa_src/example.org/glib/util/util.gofa",
		"vendor/example.org/dep/dep.go",
		"vendor/gofa-modules.json",
		"vendor/modules.txt",
	} {
		if _, err := os.Stat(filepath.Join(app, file)); err != nil {
			t.Fatalf("missing vendored %s: %v", file, err)
		}
	}
	// Remove all replacement sources and rebuild offline using vendor. The
	// generated temp module keeps the go.mod replacement spellings, so this
	// proves both Go and Gofa sources came from vendor.
	for _, name := range []string{"dep", "glib", "stale"} {
		if err := os.Rename(filepath.Join(root, name), filepath.Join(root, name+".offline")); err != nil {
			t.Fatal(err)
		}
	}
	out, err = runCLI(t, bin, app, []string{"GOPROXY=off", "GOSUMDB=off"}, "run", "--no-cache", ".")
	if err != nil || out != "local glib 42\n" {
		t.Fatalf("offline vendor run: %v: %q", err, out)
	}
	// Removing the vendored Gofa module source must produce an actionable
	// vendor error rather than silently reading the original replacement.
	if err := os.RemoveAll(filepath.Join(app, "vendor", "__gofa_src")); err != nil {
		t.Fatal(err)
	}
	out, err = runCLI(t, bin, app, []string{"GOPROXY=off", "GOSUMDB=off"}, "check", ".")
	if err == nil || !strings.Contains(out, "no Gofa files") && !strings.Contains(out, "vendor") {
		t.Fatalf("expected vendored Gofa source error: %v: %s", err, out)
	}
}

func TestDependencyFailureRollsBackManifests(t *testing.T) {
	root := t.TempDir()
	bin := buildCLI(t)
	t.Setenv("GOWORK", "off")
	app := filepath.Join(root, "app")
	mustWrite(t, filepath.Join(app, "go.mod"), "module example.org/bad\n\ngo 1.23\n")
	mustWrite(t, filepath.Join(app, "main.gofa"), "import \"example.org/definitely-missing/pkg\"\nfn main() { println(pkg.Value()) }\n")
	before, _ := os.ReadFile(filepath.Join(app, "go.mod"))
	out, err := runCLI(t, bin, app, []string{"GOPROXY=off", "GOSUMDB=off"}, "tidy")
	if err == nil {
		t.Fatalf("tidy should fail for missing dependency: %s", out)
	}
	after, _ := os.ReadFile(filepath.Join(app, "go.mod"))
	if string(before) != string(after) {
		t.Fatalf("failed tidy changed go.mod:\n%s", after)
	}
	entries, _ := os.ReadDir(app)
	for _, entry := range entries {
		if strings.HasPrefix(entry.Name(), "gofa_tmp_imports_") {
			t.Fatalf("temporary import directory was not removed: %s", entry.Name())
		}
	}
}

func TestVersionCommandJSON(t *testing.T) {
	bin := buildCLI(t)
	out, err := runCLI(t, bin, t.TempDir(), nil, "version", "--json")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`"compiler": "0.0.12-beta"`, `"standardLibrary": "0.0.12-beta"`, `"standardLibraryPackages": {`, `"text": "0.0.10-beta"`, `"lsp": "0.0.12-beta"`, `"vscodeExtension": "0.0.12-beta"`, `"minGoVersion": "1.23"`, `"sqliteExampleGoVersion": "1.26"`} {
		if !strings.Contains(out, want) {
			t.Fatalf("version json missing %q: %s", want, out)
		}
	}
}

func TestLocalToolchainPackageInstallUpgradeRollbackUninstall(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is required for local toolchain packaging")
	}
	root := t.TempDir()
	bin := buildCLI(t)
	script := filepath.Join("..", "..", "scripts", "local_toolchain.py")
	// Build a synthetic next preview binary solely to exercise upgrade and
	// rollback; 0.0.13-beta is test input, not a fixed release decision.
	next := testExe(filepath.Join(root, "gofa-next"))
	buildNext := exec.Command("go", "build", "-ldflags",
		"-X gofa/internal/version.Compiler=0.0.13-beta -X gofa/internal/version.StandardLibrary=0.0.13-beta -X gofa/internal/version.LSP=0.0.13-beta -X gofa/internal/version.VSCodeExtension=0.0.13-beta",
		"-o", next, ".")
	if out, err := buildNext.CombinedOutput(); err != nil {
		t.Fatalf("build next version: %v: %s", err, out)
	}
	pkg1 := filepath.Join(root, "gofa-toolchain-0.0.12-beta.zip")
	pkg2 := filepath.Join(root, "gofa-toolchain-0.0.13-beta.zip")
	for _, cmd := range [][]string{
		{script, "package", "--compiler", bin, "--output", pkg1},
		{script, "package", "--compiler", next, "--output", pkg2},
	} {
		out, err := exec.Command("python3", cmd...).CombinedOutput()
		if err != nil {
			t.Fatalf("package: %v: %s", err, out)
		}
	}
	// Sidecar checksum must match the archive bytes.
	data, err := os.ReadFile(pkg1)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(data)
	sidecar, err := os.ReadFile(pkg1 + ".sha256")
	if err != nil || !strings.HasPrefix(string(sidecar), hex.EncodeToString(sum[:])+"  ") {
		t.Fatalf("sidecar checksum: %v %q", err, sidecar)
	}
	prefix := filepath.Join(root, "install")
	run := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("python3", append([]string{script}, args...)...)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("local toolchain %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	run("install", pkg1, "--prefix", prefix)
	installedBin := testExe(filepath.Join(prefix, "bin", "gofa"))
	versionAt := func() string {
		t.Helper()
		out, err := exec.Command(installedBin, "version", "--json").Output()
		if err != nil {
			t.Fatalf("installed gofa: %v", err)
		}
		var info struct {
			Compiler        string `json:"compiler"`
			VSCodeExtension string `json:"vscodeExtension"`
		}
		if err := json.Unmarshal(out, &info); err != nil {
			t.Fatal(err)
		}
		return info.Compiler + "/" + info.VSCodeExtension
	}
	if got := versionAt(); got != "0.0.12-beta/0.0.12-beta" {
		t.Fatalf("installed version = %s", got)
	}
	run("upgrade", pkg2, "--prefix", prefix)
	if got := versionAt(); got != "0.0.13-beta/0.0.13-beta" {
		t.Fatalf("upgraded version = %s", got)
	}
	if _, err := os.Stat(testExe(filepath.Join(prefix, "versions", "0.0.12-beta", "bin", "gofa"))); err != nil {
		t.Fatalf("upgrade did not keep previous version: %v", err)
	}
	// A missing rollback binary must leave both state and history retryable.
	previous := testExe(filepath.Join(prefix, "versions", "0.0.12-beta", "bin", "gofa"))
	if err := os.Rename(previous, filepath.Join(root, "saved-old")); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("python3", script, "rollback", "--prefix", prefix).CombinedOutput(); err == nil {
		t.Fatalf("rollback accepted missing binary: %s", out)
	}
	if got := versionAt(); got != "0.0.13-beta/0.0.13-beta" {
		t.Fatalf("failed rollback changed active version: %s", got)
	}
	writeTestFile(t, previous, "broken")
	if out, err := exec.Command("python3", script, "rollback", "--prefix", prefix).CombinedOutput(); err == nil || !strings.Contains(string(out), "checksum mismatch") {
		t.Fatalf("expected rollback checksum error: %v: %s", err, out)
	}
	if err := os.Remove(previous); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "saved-old"), previous); err != nil {
		t.Fatal(err)
	}
	run("rollback", "--prefix", prefix)
	if got := versionAt(); got != "0.0.12-beta/0.0.12-beta" {
		t.Fatalf("rolled back version = %s", got)
	}
	// Re-upgrade after rollback must reuse only intact, registered files.
	retained := testExe(filepath.Join(prefix, "versions", "0.0.13-beta", "bin", "gofa"))
	if err := os.Rename(retained, filepath.Join(root, "saved-next")); err != nil {
		t.Fatal(err)
	}
	writeTestFile(t, retained, "broken")
	if out, err := exec.Command("python3", script, "upgrade", pkg2, "--prefix", prefix).CombinedOutput(); err == nil || !strings.Contains(string(out), "checksum mismatch") {
		t.Fatalf("expected retained checksum error: %v: %s", err, out)
	}
	if err := os.Remove(retained); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(root, "saved-next"), retained); err != nil {
		t.Fatal(err)
	}
	run("upgrade", pkg2, "--prefix", prefix)
	if got := versionAt(); got != "0.0.13-beta/0.0.13-beta" {
		t.Fatalf("re-upgraded version = %s", got)
	}
	run("rollback", "--prefix", prefix)
	// A corrupted archive must be rejected before changing the installation.
	bad := filepath.Join(root, "bad.zip")
	makeCorruptPackage(t, pkg1, bad)
	if out, err := exec.Command("python3", script, "upgrade", bad, "--prefix", prefix).CombinedOutput(); err == nil || !strings.Contains(string(out), "checksum mismatch") {
		t.Fatalf("corrupt package: %v: %s", err, out)
	}
	if got := versionAt(); got != "0.0.12-beta/0.0.12-beta" {
		t.Fatalf("corrupt upgrade changed active version: %s", got)
	}
	run("uninstall", "--prefix", prefix)
	if _, err := os.Stat(installedBin); !os.IsNotExist(err) {
		t.Fatalf("uninstall left binary: %v", err)
	}
	if _, err := os.Stat(prefix); !os.IsNotExist(err) {
		t.Fatalf("uninstall left prefix: %v", err)
	}

	unrelated := filepath.Join(prefix, "versions", "other", "keep")
	writeTestFile(t, unrelated, "user data")
	writeTestFile(t, installedBin, "existing binary")
	if out, err := exec.Command("python3", script, "install", pkg1, "--prefix", prefix).CombinedOutput(); err == nil {
		t.Fatalf("overwrote existing binary: %s", out)
	}
	if data, err := os.ReadFile(installedBin); err != nil || string(data) != "existing binary" {
		t.Fatalf("changed existing binary: %v", err)
	}
	if err := os.Remove(installedBin); err != nil {
		t.Fatal(err)
	}
	run("install", pkg1, "--prefix", prefix)
	run("uninstall", "--prefix", prefix)
	if data, err := os.ReadFile(unrelated); err != nil || string(data) != "user data" {
		t.Fatalf("removed unrelated data: %v", err)
	}
}

func makeCorruptPackage(t *testing.T, src, dst string) {
	t.Helper()
	in, err := zip.OpenReader(src)
	if err != nil {
		t.Fatal(err)
	}
	defer in.Close()
	out, err := os.Create(dst)
	if err != nil {
		t.Fatal(err)
	}
	defer out.Close()
	zw := zip.NewWriter(out)
	defer zw.Close()
	for _, f := range in.File {
		w, err := zw.Create(f.Name)
		if err != nil {
			t.Fatal(err)
		}
		rc, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		content, err := io.ReadAll(rc)
		rc.Close()
		if err != nil {
			t.Fatal(err)
		}
		if strings.HasSuffix(f.Name, "/bin/gofa") || strings.HasSuffix(f.Name, "/bin/gofa.exe") {
			content = append(content, []byte("corrupt")...)
		}
		if _, err := w.Write(content); err != nil {
			t.Fatal(err)
		}
	}
}

func TestCrossModuleGofaWorkspaceBuildCacheConsistency(t *testing.T) {
	root := t.TempDir()
	bin := buildCLI(t)
	t.Setenv("GOWORK", "")
	t.Setenv("GOFA_CACHE_DIR", filepath.Join(root, "cache"))
	app := filepath.Join(root, "app")
	lib := filepath.Join(root, "lib")
	mustWrite(t, filepath.Join(root, "go.work"), "go 1.23\n\nuse (\n\t./app\n\t./lib\n)\n")
	mustWrite(t, filepath.Join(app, "go.mod"), "module example.org/wsapp\n\ngo 1.23\n")
	mustWrite(t, filepath.Join(lib, "go.mod"), "module example.org/wsglib\n\ngo 1.23\n")
	putLib := func(value string) {
		mustWrite(t, filepath.Join(lib, "text", "text.gofa"), "package text\npub fn Value() -> string => \""+value+"\"\n")
	}
	putLib("v1")
	mustWrite(t, filepath.Join(app, "main.gofa"), `import gofa "example.org/wsglib/text"
fn main() { println(text.Value()) }
`)
	buildAndRun := func(name string, extra ...string) string {
		t.Helper()
		out := testExe(filepath.Join(root, name))
		args := append([]string{"build"}, extra...)
		args = append(args, "-o", out, ".")
		if output, err := runCLI(t, bin, app, nil, args...); err != nil {
			t.Fatalf("build %s: %v: %s", name, err, output)
		}
		got, err := exec.Command(out).CombinedOutput()
		if err != nil {
			t.Fatalf("run %s: %v: %s", name, err, got)
		}
		return string(got)
	}
	if got := buildAndRun("one"); got != "v1\n" {
		t.Fatalf("cold workspace build = %q", got)
	}
	if got := buildAndRun("two"); got != "v1\n" {
		t.Fatalf("cached workspace build = %q", got)
	}
	putLib("v2")
	if got := buildAndRun("three", "--no-cache"); got != "v2\n" {
		t.Fatalf("cold rebuild after companion change = %q", got)
	}
	if got := buildAndRun("four"); got != "v2\n" {
		t.Fatalf("cached rebuild after companion change = %q", got)
	}
}

func TestResolveNestedGofaModule(t *testing.T) {
	mods := []moduleMeta{{Path: "example.org/app", Dir: "app"}, {Path: "example.org/app/lib", Dir: "lib"}}
	root, module, external, err := resolveGofaModule("example.org/app/lib/util", "app", "example.org/app", mods)
	if err != nil || !external || root != "lib" || module != "example.org/app/lib" {
		t.Fatalf("nested module: %q %q %v %v", root, module, external, err)
	}
	for _, dep := range []string{"example.org/app/.", "example.org/app/lib/", "example.org/app/lib/../other"} {
		if _, _, _, err := resolveGofaModule(dep, "app", "example.org/app", mods); err == nil {
			t.Errorf("accepted %q", dep)
		}
	}
}

func TestRestoreVendorKeepsBackupOnFailure(t *testing.T) {
	root := t.TempDir()
	backup := filepath.Join(root, "backup")
	saved := filepath.Join(backup, "vendor", "original")
	writeTestFile(t, saved, "keep")
	// Missing destination parent makes restoration fail on every platform.
	if err := restoreVendor(filepath.Join(root, "missing", "vendor"), backup, true); err == nil {
		t.Fatal("expected restore failure")
	}
	if data, err := os.ReadFile(saved); err != nil || string(data) != "keep" {
		t.Fatalf("lost vendor backup: %v", err)
	}
}

func TestReleaseBuildsCrossPlatformPackagesAndChecksums(t *testing.T) {
	if testing.Short() {
		t.Skip("release packaging is covered by full regression")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 is required for release packaging")
	}
	out := t.TempDir()
	cmd := exec.Command("python3", filepath.Join("..", "..", "scripts", "release.py"),
		"--output-dir", out, "--targets", "linux/amd64,windows/amd64", "--expected-version", version.Compiler)
	if data, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("release build: %v: %s", err, data)
	}
	wantArchives := []string{
		"gofa-toolchain-" + version.Compiler + "-linux-amd64.zip",
		"gofa-toolchain-" + version.Compiler + "-windows-amd64.zip",
	}
	sumData, err := os.ReadFile(filepath.Join(out, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	sums := map[string]string{}
	for _, line := range strings.Split(strings.TrimSpace(string(sumData)), "\n") {
		digest, name, ok := strings.Cut(line, "  ")
		if !ok || len(digest) != 64 {
			t.Fatalf("invalid SHA256SUMS line: %q", line)
		}
		sums[name] = digest
	}
	if len(sums) != len(wantArchives) {
		t.Fatalf("checksum entries = %v, want %v", sums, wantArchives)
	}
	if entries, err := os.ReadDir(out); err != nil || len(entries) != len(wantArchives)+1 {
		t.Fatalf("release output entries = %v (%v)", entries, err)
	}
	for _, name := range wantArchives {
		data, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		digest := sha256.Sum256(data)
		if sums[name] != hex.EncodeToString(digest[:]) {
			t.Fatalf("checksum mismatch for %s", name)
		}
		zr, err := zip.OpenReader(filepath.Join(out, name))
		if err != nil {
			t.Fatal(err)
		}
		foundBinary, foundMetadata := false, false
		target := strings.TrimSuffix(strings.TrimPrefix(name, "gofa-toolchain-"+version.Compiler+"-"), ".zip")
		goos, goarch, _ := strings.Cut(target, "-")
		binary := "gofa"
		if goos == "windows" {
			binary = "gofa.exe"
		}
		for _, file := range zr.File {
			prefix := "gofa-toolchain-" + version.Compiler + "/"
			if file.Name == prefix+"bin/"+binary {
				foundBinary = true
			}
			if file.Name == prefix+"share/gofa/version.json" {
				rc, err := file.Open()
				if err != nil {
					t.Fatal(err)
				}
				raw, err := io.ReadAll(rc)
				_ = rc.Close()
				if err != nil {
					t.Fatal(err)
				}
				var info struct {
					Compiler     string `json:"compiler"`
					Platform     string `json:"platform"`
					Architecture string `json:"architecture"`
				}
				if err := json.Unmarshal(raw, &info); err != nil {
					t.Fatal(err)
				}
				if info.Compiler != version.Compiler || info.Platform != goos || info.Architecture != goarch {
					t.Fatalf("%s metadata = %+v", name, info)
				}
				foundMetadata = true
			}
		}
		_ = zr.Close()
		if !foundBinary || !foundMetadata {
			t.Fatalf("%s missing binary (%v) or metadata (%v)", name, foundBinary, foundMetadata)
		}
	}
}

func TestFailedReleasePreservesOutputs(t *testing.T) {
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	out := t.TempDir()
	files := []string{"gofa-toolchain-old-linux-amd64.zip", "gofa-toolchain-old-linux-amd64.zip.sha256", "SHA256SUMS"}
	for _, name := range files {
		writeTestFile(t, filepath.Join(out, name), "previous")
	}
	cmd := exec.Command("python3", "../../scripts/release.py", "--output-dir", out, "--expected-version", "invalid-version")
	cmd.Env = withEnv(os.Environ(), "GOFLAGS=-invalid-build-option")
	if data, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(data), "build host compiler") {
		t.Fatalf("unexpected build result: %s %v", data, err)
	}
	for _, name := range files {
		if data, err := os.ReadFile(filepath.Join(out, name)); err != nil || string(data) != "previous" {
			t.Fatalf("lost %s: %q %v", name, data, err)
		}
	}
}

func TestReleaseRollbackOnManifestFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("cross-compilation requires full tests")
	}
	if _, err := exec.LookPath("python3"); err != nil {
		t.Skip("python3 unavailable")
	}
	out := t.TempDir()
	archive := filepath.Join(out, "gofa-toolchain-"+version.Compiler+"-linux-amd64.zip")
	writeTestFile(t, archive, "previous")
	// Force the last replacement to fail after the new archive was installed.
	if err := os.Mkdir(filepath.Join(out, "SHA256SUMS"), 0755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("python3", "../../scripts/release.py", "--output-dir", out, "--targets", "linux/amd64")
	if data, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(data), "non-regular output") {
		t.Fatalf("unexpected publish result: %s %v", data, err)
	}
	if data, err := os.ReadFile(archive); err != nil || string(data) != "previous" {
		t.Fatalf("previous archive was not restored: %v", err)
	}
}
