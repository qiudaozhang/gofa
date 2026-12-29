package compiler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// workspaceReplace mirrors a replace directive in a go.work file. NewPath is
// kept exactly as written so temporary workspaces can preserve relative
// replacement paths required by vendor/modules.txt consistency checks.
type workspaceReplace struct {
	OldPath, OldVersion string
	NewPath, NewVersion string
}

type workspaceUse struct {
	Raw string
	Abs string
}

type workspaceInfo struct {
	Path      string
	Root      string
	GoVersion string
	Uses      []workspaceUse
	Replaces  []workspaceReplace
}

type goEnvironment struct {
	ModuleRoot string
	Workspace  *workspaceInfo
	VendorDir  string
	ModFlag    string
}

func isLocalReplacePath(p string) bool {
	return p == "." || strings.HasPrefix(p, "./") || strings.HasPrefix(p, "../") ||
		strings.HasPrefix(p, `.\`) || strings.HasPrefix(p, `..\`) || filepath.IsAbs(p)
}

func (r workspaceReplace) localTarget(root string) string {
	if r.NewVersion != "" || !isLocalReplacePath(r.NewPath) {
		return ""
	}
	if filepath.IsAbs(r.NewPath) {
		return canonicalPath(r.NewPath)
	}
	return canonicalPath(filepath.Join(root, filepath.FromSlash(r.NewPath)))
}

// isSimpleRelativeWorkPath reports whether p can be mirrored below a
// temporary module directory without escaping it. Workspace vendor
// consistency compares replace paths verbatim, so they are preserved when
// possible.
func isSimpleRelativeWorkPath(p string) bool {
	if p == "" || p == "." || filepath.IsAbs(p) || strings.HasPrefix(p, "/") {
		return false
	}
	clean := path.Clean(strings.ReplaceAll(p, `\`, "/"))
	if clean == "." || clean == ".." || strings.HasPrefix(clean, "../") || strings.HasPrefix(clean, "/") {
		return false
	}
	return true
}

func canonicalPath(p string) string {
	if p == "" {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(p); err == nil {
		return filepath.Clean(resolved)
	}
	if abs, err := filepath.Abs(p); err == nil {
		return filepath.Clean(abs)
	}
	return filepath.Clean(p)
}

func samePath(a, b string) bool {
	return canonicalPath(a) == canonicalPath(b)
}

// withEnv replaces or appends environment entries by key. Keeping one entry
// per key avoids behavior differences across platforms for duplicate
// variables.
func withEnv(env []string, updates ...string) []string {
	keys := make(map[string]bool, len(updates))
	for _, kv := range updates {
		k, _, _ := strings.Cut(kv, "=")
		keys[strings.ToLower(k)] = true
	}
	out := make([]string, 0, len(env)+len(updates))
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		if keys[strings.ToLower(k)] {
			continue
		}
		out = append(out, kv)
	}
	return append(out, updates...)
}

func findModuleRoot(dir string) (string, bool) {
	cur := canonicalPath(dir)
	for {
		if _, err := os.Stat(filepath.Join(cur, "go.mod")); err == nil {
			return cur, true
		}
		next := filepath.Dir(cur)
		if next == cur {
			return canonicalPath(dir), false
		}
		cur = next
	}
}

func findGoWorkUp(dir string) string {
	cur := canonicalPath(dir)
	for {
		p := filepath.Join(cur, "go.work")
		if info, err := os.Stat(p); err == nil && !info.IsDir() {
			return p
		}
		next := filepath.Dir(cur)
		if next == cur {
			return ""
		}
		cur = next
	}
}

type goWorkCacheEntry struct {
	content string
	info    *workspaceInfo
}

var goWorkCache = struct {
	sync.Mutex
	entries map[string]goWorkCacheEntry
}{entries: map[string]goWorkCacheEntry{}}

func loadWorkspaceFile(ctx context.Context, workPath string) (*workspaceInfo, error) {
	data, err := os.ReadFile(workPath)
	if err != nil {
		return nil, fmt.Errorf("gofa.import-unresolved: read go.work: %w", err)
	}
	content := string(data)
	goWorkCache.Lock()
	if entry, ok := goWorkCache.entries[workPath]; ok && entry.content == content {
		goWorkCache.Unlock()
		return entry.info, nil
	}
	goWorkCache.Unlock()

	info, err := parseWorkspaceFile(ctx, workPath, content)
	if err != nil {
		return nil, err
	}
	goWorkCache.Lock()
	if len(goWorkCache.entries) >= 64 {
		clear(goWorkCache.entries)
	}
	goWorkCache.entries[workPath] = goWorkCacheEntry{content: content, info: info}
	goWorkCache.Unlock()
	return info, err
}

func parseWorkspaceFile(ctx context.Context, workPath, content string) (*workspaceInfo, error) {
	// Parsing through go work edit keeps us aligned with the exact workspace
	// syntax accepted by the installed Go toolchain, including comments and
	// quoted paths.
	ctx, cancel := queryContext(ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", "work", "edit", "-json")
	cmd.WaitDelay = queryWaitDelay
	cmd.Dir = canonicalPath(filepath.Dir(workPath))
	cmd.Env = withEnv(os.Environ(), "GOWORK="+canonicalPath(workPath), "GOFLAGS=")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return nil, fmt.Errorf("gofa.import-unresolved: go work edit: %w", ctx.Err())
	}
	if err != nil {
		return nil, fmt.Errorf("gofa.import-unresolved: go work edit -json: %s (%w)", strings.TrimSpace(stderr.String()), err)
	}
	var meta struct {
		Go  string
		Use []struct {
			DiskPath string
		}
		Replace []struct {
			Old, New struct {
				Path, Version string
			}
		}
	}
	if err := json.Unmarshal(out, &meta); err != nil {
		return nil, fmt.Errorf("gofa.import-unresolved: decode go.work: %w", err)
	}
	if meta.Go == "" {
		meta.Go = "1.23"
	}
	info := &workspaceInfo{
		Path:      canonicalPath(workPath),
		Root:      canonicalPath(filepath.Dir(workPath)),
		GoVersion: meta.Go,
	}
	for _, use := range meta.Use {
		raw := use.DiskPath
		abs := raw
		if !filepath.IsAbs(abs) {
			abs = filepath.Join(info.Root, filepath.FromSlash(raw))
		}
		info.Uses = append(info.Uses, workspaceUse{Raw: raw, Abs: canonicalPath(abs)})
	}
	for _, rep := range meta.Replace {
		info.Replaces = append(info.Replaces, workspaceReplace{
			OldPath: rep.Old.Path, OldVersion: rep.Old.Version,
			NewPath: rep.New.Path, NewVersion: rep.New.Version,
		})
	}
	return info, nil
}

func (w *workspaceInfo) containsModule(root string) bool {
	for _, use := range w.Uses {
		if samePath(use.Abs, root) {
			return true
		}
	}
	return false
}

// detectGoEnvironment resolves the active module root, go.work workspace and
// vendor mode for a directory. It follows Go's GOWORK=off and explicit
// GOWORK path rules; without an explicit setting it searches parent
// directories for go.work.
func detectGoEnvironment(ctx context.Context, dir string) (goEnvironment, error) {
	env := goEnvironment{ModFlag: "readonly"}
	moduleRoot, hasModule := findModuleRoot(dir)
	env.ModuleRoot = moduleRoot

	workPath := ""
	explicitWork := os.Getenv("GOWORK")
	switch explicitWork {
	case "off":
	case "":
		workPath = findGoWorkUp(dir)
	default:
		if filepath.IsAbs(explicitWork) {
			workPath = filepath.Clean(explicitWork)
		} else {
			workPath = filepath.Clean(filepath.Join(canonicalPath(dir), filepath.FromSlash(explicitWork)))
		}
	}
	if workPath != "" && hasModule {
		if _, err := os.Stat(workPath); err != nil {
			if explicitWork != "" {
				return env, fmt.Errorf("gofa.import-unresolved: GOWORK %s: %w", workPath, err)
			}
		} else {
			ws, err := loadWorkspaceFile(ctx, workPath)
			if err != nil {
				return env, err
			}
			if !ws.containsModule(moduleRoot) {
				return env, fmt.Errorf("gofa.import-unresolved: module %s is not listed in workspace %s; run 'go work use %s'", moduleRoot, ws.Path, moduleRoot)
			}
			env.Workspace = ws
		}
	}

	vendorRoot := moduleRoot
	if env.Workspace != nil {
		vendorRoot = env.Workspace.Root
	}
	vendorDir := filepath.Join(vendorRoot, "vendor")
	if info, err := os.Stat(filepath.Join(vendorDir, "modules.txt")); err == nil && !info.IsDir() {
		env.VendorDir = vendorDir
		env.ModFlag = "vendor"
	}
	return env, nil
}

func (r *resolver) goEnv() []string {
	if r.workspace != nil {
		return withEnv(os.Environ(), "GOWORK="+r.workspace.Path)
	}
	return withEnv(os.Environ(), "GOWORK=off")
}

func (r *resolver) modFlag() string {
	if r.modFlagValue == "" {
		return "readonly"
	}
	return r.modFlagValue
}

func workPath(p string) string {
	if p == "" || strings.ContainsAny(p, " \t\r\n\"`\\") {
		return strconv.Quote(p)
	}
	return p
}

func mirrorWorkspaceLink(root, link, target string) error {
	// A previous replacement may already be a link at a parent path.
	// Walk from the private root down, never creating directories through it.
	rel, err := filepath.Rel(root, link)
	if err != nil || !filepath.IsLocal(rel) {
		return fmt.Errorf("invalid workspace path %s", link)
	}
	parent := root
	for _, part := range strings.Split(filepath.Dir(rel), string(filepath.Separator)) {
		parent = filepath.Join(parent, part)
		if err := os.Mkdir(parent, 0755); err != nil && !os.IsExist(err) {
			return err
		}
		if info, err := os.Lstat(parent); err != nil || !info.IsDir() {
			return fmt.Errorf("workspace path conflicts with %s", parent)
		}
	}
	if existing, err := os.Lstat(link); err == nil {
		if existing.Mode()&os.ModeSymlink != 0 {
			if resolved, readErr := os.Readlink(link); readErr == nil && resolved == target {
				return nil
			}
		}
		return fmt.Errorf("cannot mirror workspace path %s: destination already exists", link)
	} else if !os.IsNotExist(err) {
		return err
	}
	return os.Symlink(target, link)
}

// writeTempWorkspace creates a go.work file for a generated temporary module.
// The current module is represented by ".", while the other workspace modules
// stay in place through absolute paths. Relative workspace replacements that
// are safe to mirror are linked into the temporary directory so vendor
// consistency retains their original spelling.
func writeTempWorkspace(dir string, ws *workspaceInfo, currentRoot string, preserveRelative bool) error {
	var b strings.Builder
	fmt.Fprintf(&b, "go %s\n\nuse (\n\t\".\"\n", ws.GoVersion)
	for _, use := range ws.Uses {
		if samePath(use.Abs, currentRoot) {
			continue
		}
		fmt.Fprintf(&b, "\t%s\n", workPath(use.Abs))
	}
	b.WriteString(")\n")
	if len(ws.Replaces) > 0 {
		b.WriteString("\nreplace (\n")
		for _, rep := range ws.Replaces {
			old := rep.OldPath
			if rep.OldVersion != "" {
				old += " " + rep.OldVersion
			}
			newPath, newVersion := rep.NewPath, rep.NewVersion
			if target := rep.localTarget(ws.Root); target != "" {
				if preserveRelative && isSimpleRelativeWorkPath(rep.NewPath) {
					rel := path.Clean(strings.ReplaceAll(rep.NewPath, `\`, "/"))
					link := filepath.Join(dir, filepath.FromSlash(rel))
					if err := mirrorWorkspaceLink(dir, link, target); err != nil {
						return err
					}
					newPath = rep.NewPath
				} else {
					newPath = target
				}
			}
			newSpec := workPath(newPath)
			if newVersion != "" {
				newSpec += " " + newVersion
			}
			fmt.Fprintf(&b, "\t%s => %s\n", old, newSpec)
		}
		b.WriteString(")\n")
	}
	f, err := os.OpenFile(filepath.Join(dir, "go.work"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	if _, err := f.WriteString(b.String()); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func copyTree(src, dst string) error {
	return filepath.WalkDir(src, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, p)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0755)
		}
		if !d.Type().IsRegular() {
			return nil
		}
		in, err := os.Open(p)
		if err != nil {
			return err
		}
		defer in.Close()
		info, err := d.Info()
		if err != nil {
			return err
		}
		if err = os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			return err
		}
		out, err := os.OpenFile(target, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, info.Mode().Perm())
		if err != nil {
			return err
		}
		if _, err = out.ReadFrom(in); err != nil {
			out.Close()
			return err
		}
		return out.Close()
	})
}

func linkTempVendor(dir, vendorDir string) error {
	link := filepath.Join(dir, "vendor")
	target := canonicalPath(vendorDir)
	if err := os.Symlink(target, link); err == nil {
		return nil
	} else if _, statErr := os.Lstat(link); statErr == nil && !os.IsNotExist(statErr) {
		return err
	}
	// Platforms without symlink permission fall back to a copy.
	return copyTree(target, link)
}
