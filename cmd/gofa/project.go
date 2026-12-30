package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"gofa/internal/compiler"
	"gofa/internal/version"
)

func runVersion(args []string) error {
	flags := flag.NewFlagSet("version", flag.ContinueOnError)
	jsonOutput := flags.Bool("json", false, "print version metadata as JSON")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() != 0 {
		return errors.New("usage: gofa version [--json]")
	}
	info := version.Current()
	if *jsonOutput {
		data, err := json.MarshalIndent(info, "", "  ")
		if err != nil {
			return err
		}
		_, err = os.Stdout.Write(append(data, '\n'))
		return err
	}
	fmt.Printf("gofa %s (stdlib %s, %d packages, lsp %s, vscode %s; min Go %s, SQLite examples Go %s)\n",
		info.Compiler, info.StandardLibrary, len(info.StandardLibraryPackages), info.LSP, info.VSCodeExtension, info.MinGoVersion, info.SQLiteGoVersion)
	return nil
}

func sanitizeModuleBase(name string) string {
	name = strings.ToLower(strings.TrimSpace(name))
	var b strings.Builder
	for _, r := range name {
		switch {
		case r >= 'a' && r <= 'z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := strings.Trim(b.String(), "-._")
	if out == "" {
		out = "app"
	}
	return out
}

func runInit(args []string) error {
	flags := flag.NewFlagSet("init", flag.ContinueOnError)
	module := flags.String("module", "", "Go module path for the new project")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 1 {
		return errors.New("usage: gofa init [--module path] [directory]")
	}
	dir := "."
	if flags.NArg() == 1 {
		dir = flags.Arg(0)
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	base := sanitizeModuleBase(filepath.Base(abs))
	mod := *module
	if mod == "" {
		mod = "gofa.local/" + base
	}
	if strings.ContainsAny(mod, " \t\r\n\"'`") || mod == "" {
		return fmt.Errorf("invalid module path %q", mod)
	}
	if info, err := os.Stat(abs); err == nil {
		if !info.IsDir() {
			return fmt.Errorf("%s is not a directory", dir)
		}
		entries, err := os.ReadDir(abs)
		if err != nil {
			return err
		}
		if len(entries) > 0 {
			return fmt.Errorf("%s is not empty; refusing to overwrite", dir)
		}
	} else if !os.IsNotExist(err) {
		return err
	} else if err := os.MkdirAll(abs, 0755); err != nil {
		return err
	}
	mainSrc := "fn main() {\n    println(\"hello from " + base + "!\")\n}\n"
	formatted, err := compiler.Format("main.gofa", []byte(mainSrc))
	if err != nil {
		return err
	}
	files := []struct {
		name string
		data []byte
	}{
		{"go.mod", []byte("module " + mod + "\n\ngo " + version.MinGoVersion + "\n")},
		{"main.gofa", formatted},
		{"main_test.gofa", []byte("test \"hello\" {\n    assert 1 + 1 == 2\n}\n")},
	}
	for _, f := range files {
		target := filepath.Join(abs, f.name)
		handle, err := os.OpenFile(target, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0644)
		if err != nil {
			return fmt.Errorf("create %s: %w", target, err)
		}
		_, writeErr := handle.Write(f.data)
		closeErr := handle.Close()
		if writeErr != nil {
			return writeErr
		}
		if closeErr != nil {
			return closeErr
		}
		fmt.Printf("created %s\n", filepath.ToSlash(filepath.Join(dir, f.name)))
	}
	return nil
}

// ----- manifest/tree snapshots and diffs -----

type fileSnapshot struct {
	path   string
	exists bool
	data   []byte
	mode   fs.FileMode
}

func snapshotFiles(paths ...string) ([]fileSnapshot, error) {
	out := make([]fileSnapshot, 0, len(paths))
	for _, p := range paths {
		s := fileSnapshot{path: p}
		info, err := os.Stat(p)
		if err == nil {
			s.exists = true
			s.mode = info.Mode().Perm()
			s.data, err = os.ReadFile(p)
			if err != nil {
				return nil, err
			}
		} else if !os.IsNotExist(err) {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}

func restoreFiles(snaps []fileSnapshot) error {
	for _, s := range snaps {
		if !s.exists {
			if err := os.Remove(s.path); err != nil && !os.IsNotExist(err) {
				return err
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(s.path), 0755); err != nil {
			return err
		}
		mode := s.mode
		if mode == 0 {
			mode = 0644
		}
		if err := os.WriteFile(s.path, s.data, mode); err != nil {
			return err
		}
	}
	return nil
}

func splitLines(s string) []string {
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if strings.HasSuffix(s, "\n") {
		lines = lines[:len(lines)-1]
	}
	return lines
}

// unifiedDiff renders a compact single-hunk unified diff. Manifests are small,
// and keeping the implementation local avoids depending on a system diff tool.
func unifiedDiff(name, before, after string) string {
	if before == after {
		return ""
	}
	a, b := splitLines(before), splitLines(after)
	// LCS table for line alignment.
	dp := make([][]int, len(a)+1)
	for i := range dp {
		dp[i] = make([]int, len(b)+1)
	}
	for i := len(a) - 1; i >= 0; i-- {
		for j := len(b) - 1; j >= 0; j-- {
			if a[i] == b[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else if dp[i+1][j] >= dp[i][j+1] {
				dp[i][j] = dp[i+1][j]
			} else {
				dp[i][j] = dp[i][j+1]
			}
		}
	}
	type op struct {
		kind byte
		line string
	}
	var ops []op
	for i, j := 0, 0; i < len(a) || j < len(b); {
		switch {
		case i < len(a) && j < len(b) && a[i] == b[j]:
			ops = append(ops, op{' ', a[i]})
			i++
			j++
		case j < len(b) && (i == len(a) || dp[i][j+1] >= dp[i+1][j]):
			ops = append(ops, op{'+', b[j]})
			j++
		default:
			ops = append(ops, op{'-', a[i]})
			i++
		}
	}
	// Line ranges for the hunk header: include 3 context lines around changes.
	first, last := -1, -1
	for i, o := range ops {
		if o.kind != ' ' {
			if first < 0 {
				first = i
			}
			last = i
		}
	}
	if first < 0 {
		return ""
	}
	first = max(0, first-3)
	last = min(len(ops)-1, last+3)
	oldStart, newStart := 1, 1
	for _, o := range ops[:first] {
		if o.kind != '+' {
			oldStart++
		}
		if o.kind != '-' {
			newStart++
		}
	}
	oldCount, newCount := 0, 0
	for _, o := range ops[first : last+1] {
		if o.kind != '+' {
			oldCount++
		}
		if o.kind != '-' {
			newCount++
		}
	}
	var bld strings.Builder
	fmt.Fprintf(&bld, "--- a/%s\n+++ b/%s\n@@ -%d,%d +%d,%d @@\n", name, name, oldStart, oldCount, newStart, newCount)
	for _, o := range ops[first : last+1] {
		fmt.Fprintf(&bld, "%c%s\n", o.kind, o.line)
	}
	return bld.String()
}

// Keep the backup intact if restoring it fails.
func restoreVendor(vendorDir, backupDir string, hadVendor bool) error {
	if err := os.RemoveAll(vendorDir); err != nil {
		return err
	}
	if hadVendor {
		if err := os.Rename(filepath.Join(backupDir, "vendor"), vendorDir); err != nil {
			return err
		}
	}
	return os.Remove(backupDir)
}

func copyTreeFiltered(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		if rel == "." {
			return os.MkdirAll(dst, 0755)
		}
		name := d.Name()
		if d.IsDir() {
			if name == ".git" || name == "vendor" || name == "node_modules" || strings.HasPrefix(name, ".") {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(dst, rel), 0755)
		}
		if d.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(p)
			if err != nil {
				return err
			}
			return os.Symlink(target, filepath.Join(dst, rel))
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		if err := os.MkdirAll(filepath.Dir(filepath.Join(dst, rel)), 0755); err != nil {
			return err
		}
		out, err := os.OpenFile(filepath.Join(dst, rel), os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
		if err != nil {
			return err
		}
		_, copyErr := io.Copy(out, in)
		closeErr := out.Close()
		if copyErr != nil {
			return copyErr
		}
		return closeErr
	})
}

// ----- module discovery -----

type moduleMeta struct {
	Path, Version, Dir string
	Main               bool
}

func findModuleRoot(dir string) (string, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return "", err
	}
	if info, err := os.Stat(abs); err == nil && !info.IsDir() {
		abs = filepath.Dir(abs)
	}
	cur := abs
	for {
		if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
			return cur, nil
		}
		next := filepath.Dir(cur)
		if next == cur {
			return "", fmt.Errorf("no go.mod found from %s", dir)
		}
		cur = next
	}
}

func detectGoWork(root string) string {
	explicit := os.Getenv("GOWORK")
	switch explicit {
	case "off":
		return "off"
	case "":
		cur := root
		for {
			if info, err := os.Stat(filepath.Join(cur, "go.work")); err == nil && !info.IsDir() {
				return filepath.Join(cur, "go.work")
			}
			next := filepath.Dir(cur)
			if next == cur {
				return "off"
			}
			cur = next
		}
	default:
		if filepath.IsAbs(explicit) {
			return explicit
		}
		return filepath.Join(root, explicit)
	}
}

func toolCommand(dir, work string, args ...string) *exec.Cmd {
	dir = resolvePath(dir)
	if work != "off" {
		work = resolvePath(work)
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = withEnv(os.Environ(), "GOWORK="+work, "GOFLAGS=")
	return cmd
}

func listModules(root, work string) ([]moduleMeta, error) {
	cmd := toolCommand(root, work, "list", "-mod=readonly", "-m", "-json", "all")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list -m: %s (%w)", strings.TrimSpace(stderr.String()), err)
	}
	dec := json.NewDecoder(bytes.NewReader(out))
	var mods []moduleMeta
	for {
		var raw struct {
			Path, Version, Dir string
			Main               bool
			Replace            *struct{ Path, Version, Dir string }
		}
		if err := dec.Decode(&raw); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			return nil, err
		}
		m := moduleMeta{Path: raw.Path, Version: raw.Version, Dir: raw.Dir, Main: raw.Main}
		if m.Dir == "" && raw.Replace != nil {
			m.Dir = raw.Replace.Dir
			if raw.Replace.Version != "" {
				m.Version = raw.Replace.Version
			}
		}
		if m.Path == "" {
			continue
		}
		if m.Dir != "" {
			if abs, err := filepath.Abs(m.Dir); err == nil {
				m.Dir = filepath.Clean(abs)
			}
		}
		mods = append(mods, m)
	}
	return mods, nil
}

func modulePathAt(root string) string {
	data, err := os.ReadFile(filepath.Join(root, "go.mod"))
	if err != nil {
		return ""
	}
	for _, line := range strings.Split(string(data), "\n") {
		fields := strings.Fields(line)
		if len(fields) >= 2 && fields[0] == "module" {
			return strings.Trim(fields[1], "\"")
		}
	}
	return ""
}

func cleanLocalPath(p string) (string, bool) {
	if p == "" || strings.ContainsAny(p, "\\:\x00\r\n") || strings.HasPrefix(p, "/") {
		return "", false
	}
	clean := path.Clean(p)
	if clean != p || clean == "." || clean == ".." || strings.HasPrefix(clean, "../") {
		return "", false
	}
	return clean, true
}

func localGofaDirExists(root, dep string) bool {
	if _, ok := cleanLocalPath(dep); !ok {
		return false
	}
	info, err := os.Stat(filepath.Join(root, filepath.FromSlash(dep)))
	return err == nil && info.IsDir()
}

func resolveGofaModule(dep, importerRoot, importerModule string, mods []moduleMeta) (root, module string, external bool, err error) {
	if _, ok := cleanLocalPath(dep); !ok || strings.ContainsAny(dep, "\x00\r\n\t ") {
		return "", "", false, fmt.Errorf("invalid Gofa import %q", dep)
	}
	var best *moduleMeta
	for i := range mods {
		m := &mods[i]
		if dep == m.Path || strings.HasPrefix(dep, m.Path+"/") {
			if best == nil || len(m.Path) > len(best.Path) {
				best = m
			}
		}
	}
	if best != nil && best.Path != importerModule {
		first := strings.SplitN(dep, "/", 2)[0]
		if strings.Contains(first, ".") || dep == best.Path || !localGofaDirExists(importerRoot, dep) {
			if best.Dir == "" {
				return "", "", false, fmt.Errorf("module %s has no local source directory", best.Path)
			}
			return best.Dir, best.Path, true, nil
		}
	}
	return importerRoot, importerModule, false, nil
}

type scannedProject struct {
	goImports       []string
	goImportSet     map[string]bool
	gofaModules     map[string]moduleMeta
	scannedRoots    map[string]bool
	filesScanned    int
	externalImports int
}

func scanGofaTree(root, module string, mods []moduleMeta) (*scannedProject, error) {
	result := &scannedProject{
		goImportSet:  map[string]bool{},
		gofaModules:  map[string]moduleMeta{},
		scannedRoots: map[string]bool{},
	}
	byDir := map[string]moduleMeta{}
	for _, m := range mods {
		byDir[filepath.Clean(m.Dir)] = m
		byDir[m.Path] = m
	}
	var scan func(root, module string) error
	scan = func(root, module string) error {
		root = filepath.Clean(root)
		if result.scannedRoots[root] {
			return nil
		}
		result.scannedRoots[root] = true
		imports, err := compiler.ScanSourceImports(root, true)
		if err != nil {
			return err
		}
		result.filesScanned++
		if len(imports) > 0 {
			result.filesScanned += 0 // keep count of packages/roots instead of files
		}
		for _, imp := range imports {
			if imp.Stdlib {
				continue
			}
			if !imp.Local {
				if !result.goImportSet[imp.Path] {
					result.goImportSet[imp.Path] = true
					result.goImports = append(result.goImports, imp.Path)
				}
				continue
			}
			depRoot, depModule, external, err := resolveGofaModule(imp.Path, root, module, mods)
			if err != nil {
				return fmt.Errorf("%s: %w", imp.File, err)
			}
			if external {
				result.externalImports++
				meta, ok := byDir[depRoot]
				if !ok {
					meta = moduleMeta{Path: depModule, Dir: depRoot}
				}
				if meta.Path == "" {
					meta.Path = depModule
				}
				result.gofaModules[meta.Path] = meta
				if err := scan(depRoot, depModule); err != nil {
					return err
				}
			} else if filepath.Clean(depRoot) != filepath.Clean(root) {
				// Local package in the same module is covered by the module walk.
				continue
			}
		}
		return nil
	}
	if err := scan(root, module); err != nil {
		return nil, err
	}
	slices.Sort(result.goImports)
	return result, nil
}

func externalGofaModules(scanned *scannedProject) []moduleMeta {
	list := make([]moduleMeta, 0, len(scanned.gofaModules))
	for _, m := range scanned.gofaModules {
		list = append(list, m)
	}
	sort.Slice(list, func(i, j int) bool { return list[i].Path < list[j].Path })
	return list
}

func tempImportDir(root string, imports []string) (string, error) {
	dir, err := os.MkdirTemp(root, "gofa_tmp_imports_")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("package gofatmpimports\n")
	if len(imports) > 0 {
		b.WriteString("\nimport (\n")
		for _, imp := range imports {
			fmt.Fprintf(&b, "\t_ %q\n", imp)
		}
		b.WriteString(")\n")
	}
	if err := os.WriteFile(filepath.Join(dir, "imports.go"), []byte(b.String()), 0600); err != nil {
		os.RemoveAll(dir)
		return "", err
	}
	return dir, nil
}

func parseRequires(root, work string) (map[string]string, error) {
	cmd := toolCommand(root, work, "mod", "edit", "-json")
	out, err := cmd.Output()
	if err != nil {
		return nil, err
	}
	var meta struct {
		Require []struct{ Path, Version string }
	}
	if err := json.Unmarshal(out, &meta); err != nil {
		return nil, err
	}
	req := map[string]string{}
	for _, r := range meta.Require {
		req[r.Path] = r.Version
	}
	return req, nil
}

func runGoTool(dir, work string, args ...string) error {
	cmd := toolCommand(dir, work, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func manifestDiff(root string, before map[string]string, names ...string) string {
	var b strings.Builder
	for _, name := range names {
		p := filepath.Join(root, filepath.FromSlash(name))
		after := ""
		if data, err := os.ReadFile(p); err == nil {
			after = string(data)
		}
		b.WriteString(unifiedDiff(name, before[name], after))
	}
	return b.String()
}

// prepareDependencies builds the temporary Go import projection and runs
// `go mod tidy` (and optionally `go mod vendor`). It returns the temp dir so
// vendor can keep the projection visible while invoking Go.
func prepareDependencies(root string, vendor bool) (scanned *scannedProject, tempDir string, err error) {
	work := detectGoWork(root)
	if vendor && work != "off" {
		return nil, "", errors.New("gofa vendor currently supports standalone modules; disable workspace mode with GOWORK=off or vendor using Go workspace tooling")
	}
	module := modulePathAt(root)
	if module == "" {
		return nil, "", fmt.Errorf("missing module directive in %s", filepath.Join(root, "go.mod"))
	}
	mods, err := listModules(root, work)
	if err != nil {
		return nil, "", err
	}
	scanned, err = scanGofaTree(root, module, mods)
	if err != nil {
		return nil, "", err
	}
	beforeReq, err := parseRequires(root, work)
	if err != nil {
		return nil, "", err
	}
	tempDir, err = tempImportDir(root, scanned.goImports)
	if err != nil {
		return nil, "", err
	}
	cleanupDir := tempDir
	cleanup := true
	defer func() {
		if cleanup && cleanupDir != "" {
			os.RemoveAll(cleanupDir)
		}
	}()
	if err := runGoTool(root, work, "mod", "tidy"); err != nil {
		return nil, "", err
	}
	// go mod tidy ignores .gofa imports, so restore requirements for Gofa-only
	// source modules that were present before tidy.
	afterReq, err := parseRequires(root, work)
	if err != nil {
		return nil, "", err
	}
	for _, m := range externalGofaModules(scanned) {
		if _, ok := afterReq[m.Path]; ok {
			continue
		}
		if v, ok := beforeReq[m.Path]; ok && v != "" {
			if err := runGoTool(root, work, "mod", "edit", "-require="+m.Path+"@"+v); err != nil {
				return nil, "", err
			}
		}
	}
	if vendor {
		if err := runGoTool(root, work, "mod", "vendor"); err != nil {
			return nil, "", err
		}
	}
	cleanup = false
	return scanned, tempDir, nil
}

func runDependencyCommand(action string, args []string) (result error) {
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	dryRun := flags.Bool("dry-run", false, "show manifest changes without applying them")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if flags.NArg() > 1 {
		return fmt.Errorf("usage: gofa %s [--dry-run] [directory]", action)
	}
	dir := "."
	if flags.NArg() == 1 {
		dir = flags.Arg(0)
	}
	root, err := findModuleRoot(dir)
	if err != nil {
		return err
	}
	manifestPaths := []string{
		filepath.Join(root, "go.mod"),
		filepath.Join(root, "go.sum"),
	}
	before := map[string]string{}
	beforeSnaps, err := snapshotFiles(manifestPaths...)
	if err != nil {
		return err
	}
	for _, s := range beforeSnaps {
		if s.exists {
			rel, _ := filepath.Rel(root, s.path)
			before[filepath.ToSlash(rel)] = string(s.data)
		}
	}

	vendorDir := filepath.Join(root, "vendor")
	backupDir := ""
	hadVendor := false
	if action == "vendor" {
		backupDir, err = os.MkdirTemp(root, ".gofa-vendor-backup-")
		if err != nil {
			return err
		}
		if err := os.Rename(vendorDir, filepath.Join(backupDir, "vendor")); err == nil {
			hadVendor = true
		} else if !os.IsNotExist(err) {
			os.Remove(backupDir)
			return err
		}
		before["vendor/modules.txt"] = readFileString(filepath.Join(backupDir, "vendor", "modules.txt"))
		before["vendor/gofa-modules.json"] = readFileString(filepath.Join(backupDir, "vendor", "gofa-modules.json"))
	}
	committed := false
	defer func() {
		if committed {
			if backupDir != "" {
				result = os.RemoveAll(backupDir)
			}
			return
		}
		if err := restoreFiles(beforeSnaps); err != nil {
			result = errors.Join(result, fmt.Errorf("restore module files: %w", err))
		}
		if backupDir != "" {
			if err := restoreVendor(vendorDir, backupDir, hadVendor); err != nil {
				result = errors.Join(result, fmt.Errorf("restore vendor (backup at %s): %w", backupDir, err))
			}
		}
	}()

	scanned, tempDir, err := prepareDependencies(root, action == "vendor")
	if tempDir != "" {
		defer os.RemoveAll(tempDir)
	}
	if err != nil {
		return err
	}
	if action == "vendor" {
		manifest := compiler.GofaVendorManifest{Version: 1, Modules: []compiler.GofaVendorModule{}}
		srcDir := filepath.Join(vendorDir, compiler.GofaVendorSrc)
		for _, m := range externalGofaModules(scanned) {
			if m.Dir == "" {
				return fmt.Errorf("module %s has no source directory to vendor", m.Path)
			}
			dst := filepath.Join(srcDir, filepath.FromSlash(m.Path))
			if err := os.RemoveAll(dst); err != nil {
				return err
			}
			if err := copyTreeFiltered(m.Dir, dst); err != nil {
				return err
			}
			manifest.Modules = append(manifest.Modules, compiler.GofaVendorModule{
				Path: m.Path, Version: m.Version, Dir: path.Join(compiler.GofaVendorSrc, m.Path),
			})
		}
		if err := os.MkdirAll(vendorDir, 0755); err != nil {
			return err
		}
		data, err := json.MarshalIndent(manifest, "", "  ")
		if err != nil {
			return err
		}
		if err := os.WriteFile(filepath.Join(vendorDir, compiler.GofaVendorFile), append(data, '\n'), 0600); err != nil {
			return err
		}
	}
	diffNames := []string{"go.mod", "go.sum"}
	if action == "vendor" {
		diffNames = append(diffNames, "vendor/modules.txt", "vendor/gofa-modules.json")
	}
	diff := manifestDiff(root, before, diffNames...)
	if diff != "" {
		fmt.Print(diff)
	}
	committed = !*dryRun
	return nil
}

func readFileString(p string) string {
	data, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(data)
}
