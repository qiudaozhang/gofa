package compiler

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/importer"
	"go/token"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// Load all export files for an import group in one go list invocation. The
// same importer owns all package identities for a compilation, including
// types shared between standard library and third-party dependencies.
func newResolver(root string) *resolver {
	env, _ := detectGoEnvironment(context.Background(), root)
	return resolverFor(root, env)
}

func newResolverChecked(ctx context.Context, root string) (*resolver, error) {
	env, err := detectGoEnvironment(ctx, root)
	if err != nil {
		return nil, err
	}
	r := resolverFor(root, env)
	r.ctx = ctx
	return r, nil
}

func resolverFor(root string, env goEnvironment) *resolver {
	r := &resolver{
		root: canonicalPath(root), moduleRoot: env.ModuleRoot, workspace: env.Workspace,
		vendorDir: env.VendorDir, modFlagValue: env.ModFlag,
		compiled: map[string]*compiledPackage{}, cache: map[string]*cacheEntry{}, exports: map[string]string{},
	}
	r.Importer = importer.ForCompiler(token.NewFileSet(), "gc", func(path string) (io.ReadCloser, error) {
		file := r.exports[path]
		if file == "" {
			return nil, fmt.Errorf("no export data for %s", path)
		}
		return os.Open(file)
	})
	return r
}
func (r *resolver) prepare(specs []importSpec) error {
	var paths []string
	if len(specs) == 0 {
		return nil
	}

	for _, spec := range specs {
		if spec.local || spec.stdlib {
			continue
		}
		path, err := strconv.Unquote(spec.path)
		if err != nil {
			return err
		}
		if path == "" || strings.HasPrefix(path, "-") || strings.Contains(path, "...") || strings.ContainsAny(path, " \n\r\t@") {
			return fmt.Errorf("invalid Go import %q", path)
		}
		if r.exports[path] == "" {
			paths = append(paths, path)
		}
	}
	return r.loadExports(paths)
}
func (r *resolver) loadExports(paths []string) error {
	if len(paths) == 0 {
		return nil
	}
	args := []string{"list", "-mod=" + r.modFlag(), "-deps", "-export", "-f", "{{.ImportPath}}\t{{.Export}}"}
	ctx, cancel := queryContext(r.ctx)
	defer cancel()
	cmd := exec.CommandContext(ctx, "go", append(args, paths...)...)
	cmd.WaitDelay = queryWaitDelay
	cmd.Dir = r.root
	cmd.Env = r.goEnv()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if ctx.Err() != nil {
		return fmt.Errorf("gofa.import-unresolved: go list: %w", ctx.Err())
	}
	if err != nil {
		return fmt.Errorf("gofa.import-unresolved: go list: %s (%w)", strings.TrimSpace(stderr.String()), err)
	}
	for _, line := range strings.Split(string(out), "\n") {
		key, file, ok := strings.Cut(line, "\t")
		if ok && file != "" {
			r.exports[key] = file
		}
	}
	return nil
}

// Build from a disposable module. Preserve pinned versions and checksums
// and resolve local replacements relative to the original module. Workspace
// and vendor projects carry their workspace/replacement layout into the
// temporary module so the Go toolchain checks the same modules as the editor.
func (p *Project) writeModule(dir string) error {
	mod, err := os.ReadFile(filepath.Join(p.Root, "go.mod"))
	if os.IsNotExist(err) {
		mod = []byte("module " + p.Module + "\n\ngo 1.23\n")
	} else if err != nil {
		return err
	}
	if err = os.WriteFile(filepath.Join(dir, "go.mod"), mod, 0600); err != nil {
		return err
	}
	sum, err := os.ReadFile(filepath.Join(p.Root, "go.sum"))
	if err == nil {
		if err = os.WriteFile(filepath.Join(dir, "go.sum"), sum, 0600); err != nil {
			return err
		}
	} else if !os.IsNotExist(err) {
		return err
	}
	vendor := p.imp != nil && p.imp.vendorDir != ""
	// Rewriting replace paths would make go.mod disagree with
	// vendor/modules.txt, so keep the original spelling in vendor mode.
	if !vendor && bytes.Contains(mod, []byte("replace")) {
		if err := p.rewriteModuleReplaces(dir); err != nil {
			return err
		}
	}
	if p.imp != nil && p.imp.workspace != nil {
		if err := writeTempWorkspace(dir, p.imp.workspace, p.Root, vendor); err != nil {
			return err
		}
	}
	if vendor {
		if err := linkTempVendor(dir, p.imp.vendorDir); err != nil {
			return err
		}
	}
	return nil
}

func (p *Project) rewriteModuleReplaces(dir string) error {
	cmd := exec.Command("go", "mod", "edit", "-json")
	cmd.Dir = canonicalPath(p.Root)
	cmd.Env = withEnv(os.Environ(), "GOWORK=off")
	raw, err := cmd.Output()
	if err != nil {
		return err
	}
	type module struct{ Path, Version string }
	var meta struct{ Replace []struct{ Old, New module } }
	if err = json.Unmarshal(raw, &meta); err != nil {
		return err
	}
	args := []string{"mod", "edit"}
	for _, rep := range meta.Replace {
		if rep.New.Version != "" || filepath.IsAbs(rep.New.Path) {
			continue
		}
		key := rep.Old.Path
		if rep.Old.Version != "" {
			key += "@" + rep.Old.Version
		}
		args = append(args, "-replace="+key+"="+filepath.Join(p.Root, rep.New.Path))
	}
	if len(args) == 2 {
		return nil
	}
	cmd = exec.Command("go", args...)
	cmd.Dir = canonicalPath(dir)
	cmd.Env = withEnv(os.Environ(), "GOWORK=off")
	return cmd.Run()
}

const queryTimeout = 60 * time.Second
const queryWaitDelay = time.Second

func queryContext(parent context.Context) (context.Context, context.CancelFunc) {
	if parent == nil {
		parent = context.Background()
	}
	return context.WithTimeout(parent, queryTimeout)
}
