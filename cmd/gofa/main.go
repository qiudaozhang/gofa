package main

import (
	"bytes"
	"debug/buildinfo"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"

	"gofa/internal/compiler"
	"gofa/internal/dap"
	"gofa/internal/lsp"
)

// Only a launched user program owns its exit status. Compiler subprocesses
// may have captured stderr that still needs to be printed.
type programExit struct{ *exec.ExitError }

func main() {
	if err := execute(os.Args[1:]); err != nil {
		if e, ok := err.(*programExit); ok && e.ExitCode() > 0 {
			os.Exit(e.ExitCode())
		}
		fmt.Fprintln(os.Stderr, compiler.Explain(err))
		os.Exit(1)
	}
}
func printLints(items []compiler.Lint) {
	for _, l := range items {
		level := "hint"
		if l.Code == "gofa.ignored-go-error" {
			level = "warning"
		}
		fmt.Fprintf(os.Stderr, "%s: %s [%s] %s\n", l.Pos, level, l.Code, l.Message)
	}
}

func execute(args []string) error {
	usage := errors.New("usage: gofa <check|emit|run|build|test|fmt|lsp|dap|cache|init|tidy|vendor|version> [options] <file.gofa|directory|./...>")
	if len(args) == 0 {
		return usage
	}
	action := args[0]
	switch action {
	case "version":
		return runVersion(args[1:])
	case "init":
		return runInit(args[1:])
	case "tidy", "vendor":
		return runDependencyCommand(action, args[1:])
	}
	if action == "cache" {
		if len(args) != 2 || args[1] != "clean" {
			return errors.New("usage: gofa cache clean")
		}
		return cleanBinaryCache()
	}
	if action == "lsp" {
		return lsp.Serve(os.Stdin, os.Stdout)
	}
	if action == "dap" {
		fs := flag.NewFlagSet("dap", flag.ContinueOnError)
		dlv := fs.String("dlv", "", "Delve executable (default: GOFA_DLV or dlv on PATH)")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		if fs.NArg() != 0 {
			return errors.New("usage: gofa dap [--dlv path]")
		}
		return dap.Serve(os.Stdin, os.Stdout, dap.Options{Dlv: *dlv})
	}
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	var lint, cover, race, check, tests, noCache, lines, replace bool
	var output, runPattern string
	var failfast bool
	var filter *regexp.Regexp
	if action == "build" || action == "run" || action == "test" || action == "check" || action == "emit" {
		flags.BoolVar(&noCache, "no-cache", false, "bypass persistent Gofa caches")
	}
	switch action {
	case "build":
		flags.BoolVar(&replace, "replace", false, "replace an existing Go binary at -o after a successful build")
		flags.StringVar(&output, "o", "", "output path")
	case "test":
		flags.BoolVar(&cover, "cover", false, "report Gofa source line coverage (and Go statement coverage)")
		flags.StringVar(&runPattern, "run", "", "match Gofa test names with a regular expression")
		flags.BoolVar(&failfast, "failfast", false, "stop starting tests in a package after a failure")
		flags.BoolVar(&race, "race", false, "detect data races")
	case "fmt":
		flags.BoolVar(&check, "check", false, "report formatting differences")
	case "check":
		flags.BoolVar(&lint, "lint", false, "show optional diagnostics and migration hints")
		flags.BoolVar(&tests, "tests", false, "include test declarations without running them")
	case "emit":
		flags.BoolVar(&lines, "lines", false, "include //line directives mapping generated Go to Gofa source")
	case "run":
	default:
		return usage
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if runPattern != "" {
		re, err := regexp.Compile(runPattern)
		if err != nil {
			return fmt.Errorf("invalid -run: %w", err)
		}
		filter = re
	}
	if replace && output == "" {
		return errors.New("--replace requires an explicit -o path")
	}
	var programArgs []string
	if action == "run" && flags.NArg() > 1 && flags.Arg(1) == "--" {
		programArgs = flags.Args()[2:]
	} else if flags.NArg() > 1 {
		return usage
	}
	input := flags.Arg(0)
	if input == "" {
		input = "."
	}
	recursive := strings.HasSuffix(input, "/...") || input == "..."
	if recursive {
		if action != "test" && action != "fmt" && action != "check" {
			return usage
		}
		input = filepath.Clean(strings.TrimSuffix(input, "..."))
	}
	if action == "fmt" {
		if input == "-" {
			data, err := io.ReadAll(os.Stdin)
			if err != nil {
				return err
			}
			out, err := compiler.Format("stdin.gofa", data)
			if err != nil {
				return err
			}
			if check {
				if string(out) != string(data) {
					return errors.New("input needs formatting")
				}
				return nil
			}
			_, err = os.Stdout.Write(out)
			return err
		}
		return compiler.FormatPath(input, recursive, check)
	}
	var cacheDir string
	if !noCache {
		cacheDir = compiler.FunctionCacheRoot()
	}
	var tmp string
	var err error
	if action != "check" && action != "emit" {
		tmp, err = os.MkdirTemp("", "gofa-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(tmp)
	}
	name := strings.TrimSuffix(filepath.Base(input), ".gofa")
	target := "."
	var code []byte
	if strings.HasSuffix(input, ".gofa") {
		if action == "test" {
			return fmt.Errorf("test requires a package directory")
		}
		src, err := os.Open(input)
		if err != nil {
			return err
		}
		defer src.Close()
		var p *compiler.Project
		p, err = compiler.CompileStandaloneWithCache(input, src, cacheDir, action == "check")
		if err != nil {
			return err
		}
		code = p.Files["main.go"]
		if action == "emit" && lines {
			code = p.MappedFiles["main.go"]
		}
		if action == "check" {
			if lint {
				printLints(p.Lints("."))
			}
			return nil
		}
		if action != "emit" {
			if err = p.WriteMapped(tmp); err != nil {
				return err
			}
		}
	} else {
		p, err := compiler.NewProject(input, tests || action == "test")
		if err != nil {
			return err
		}
		p.TestFilter = filter
		p.CheckOnly = action == "check"
		p.FunctionCacheDir = cacheDir
		if recursive {
			visited := map[string]bool{}
			found := false
			root := filepath.Join(p.Root, p.Target)
			err = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
				if err != nil {
					return err
				}
				if d.IsDir() {
					if d.Name() == ".git" || d.Name() == "vendor" {
						return filepath.SkipDir
					}
					return nil
				}
				if !strings.HasSuffix(path, ".gofa") {
					return nil
				}
				dir := filepath.Dir(path)
				if visited[dir] {
					return nil
				}
				visited[dir] = true
				found = true
				child, err := compiler.NewProject(dir, action == "test")
				if err != nil {
					return err
				}
				if child.Root != p.Root {
					if visited["module:"+child.Root] {
						return nil
					}
					visited["module:"+child.Root] = true
					nested := []string{action}
					if noCache {
						nested = append(nested, "--no-cache")
					}
					if failfast {
						nested = append(nested, "-failfast")
					}
					if filter != nil {
						nested = append(nested, "-run", runPattern)
					}
					if lint {
						nested = append(nested, "--lint")
					}
					if tests {
						nested = append(nested, "--tests")
					}
					if cover {
						nested = append(nested, "-cover")
					}
					if race {
						nested = append(nested, "-race")
					}
					return execute(append(nested, filepath.Join(child.Root, "...")))
				}
				scripts, err := compiler.IndependentCommands(dir)
				if err != nil {
					return err
				}
				if len(scripts) > 0 {
					for _, file := range scripts {
						args := []string{"check"}
						if lint {
							args = append(args, "--lint")
						}
						if noCache {
							args = append(args, "--no-cache")
						}
						if err := execute(append(args, file)); err != nil {
							return err
						}
					}
					return nil
				}
				if err := p.Load(child.Target); err != nil {
					return err
				}
				if lint {
					printLints(p.Lints(child.Target))
				}
				return nil
			})
			if err != nil {
				return err
			}
			if !found {
				return errors.New("no Gofa packages found")
			}
			if len(p.Files) == 0 {
				return nil
			}
		} else {
			err = p.Load(p.Target)
			if lint && err == nil {
				printLints(p.Lints(p.Target))
			}
		}
		if err != nil {
			return err
		}
		if action == "check" {
			return nil
		}
		if action != "emit" {
			if err = p.WriteMapped(tmp); err != nil {
				return err
			}
		}
		name = filepath.Base(filepath.Join(p.Root, p.Target))
		if p.Target != "." {
			target = "./" + p.Target
		}
		code = p.Files[path.Join(p.Target, "gofa.go")]
		if action == "emit" && lines {
			code = p.MappedFiles[path.Join(p.Target, "gofa.go")]
		}
		if action == "test" {
			a := []string{"test", "-count=1", "-v"}
			if failfast {
				a = append(a, "-failfast")
			}
			if cover {
				a = append(a, "-cover")
			}
			if race {
				a = append(a, "-race")
			}
			if recursive {
				target += "/..."
			}
			profilePath := ""
			if cover {
				profilePath = filepath.Join(tmp, "gofa-cover.out")
				a = append(a, "-coverprofile="+profilePath)
			}
			cachePath := ""
			if !noCache && filter == nil && !failfast {
				if key, keyErr := testResultCacheKey(tmp, target, filepath.Join(p.Root, p.Target), cover, race); keyErr == nil {
					cachePath = cachedTestPath(key)
					if cachePath != "" {
						if data, readErr := os.ReadFile(cachePath); readErr == nil {
							testCacheHits.Add(1)
							_, _ = os.Stdout.Write(data)
							return nil
						}
					}
					testCacheMisses.Add(1)
				}
			}
			output, runErr := runGoCaptured(tmp, append(a, target)...)
			if cover {
				files, covErr := gofaSourceCoverage(profilePath, p.Root, p.Module, p.Files, p.MappedFiles)
				if covErr == nil {
					report := []byte(formatSourceCoverage(files))
					output = append(output, report...)
					_, _ = os.Stdout.Write(report)
				} else if runErr == nil {
					return covErr
				}
			}
			if runErr == nil && cachePath != "" {
				_ = storeTestCache(cachePath, output)
			}
			return runErr
		}
		if (action == "run" || action == "build") && !p.Executable() {
			return errors.New("expected executable package with fn main()")
		}
	}
	if action == "emit" {
		_, err = os.Stdout.Write(code)
		return err
	}
	var binary, destination string
	var original os.FileInfo
	if action == "run" {
		outDir, err := os.MkdirTemp("", "gofa-run-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(outDir)
		binary = executablePath(filepath.Join(outDir, "app"))
	}
	if action == "build" {
		if output == "" {
			output = name
		}
		binary, err = filepath.Abs(output)
		if err != nil {
			return err
		}
		binary = executablePath(binary)
		if original, err = os.Lstat(binary); err == nil {
			if !replace {
				return fmt.Errorf("output %s already exists; use --replace with an explicit -o path to rebuild a Go binary", output)
			}
			if !original.Mode().IsRegular() {
				return fmt.Errorf("refusing to replace non-regular output %s", output)
			}
			if _, err := buildinfo.ReadFile(binary); err != nil {
				return fmt.Errorf("refusing to replace %s: expected a Go binary", output)
			}
			// Keep the old program runnable until compilation or cache copy succeeds.
			stage, err := os.MkdirTemp(filepath.Dir(binary), ".gofa-build-*")
			if err != nil {
				return err
			}
			defer os.RemoveAll(stage)
			destination = binary
			binary = filepath.Join(stage, filepath.Base(binary))
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	finishBuild := func() error {
		if destination != "" {
			current, err := os.Lstat(destination)
			if err != nil || !os.SameFile(original, current) || original.Size() != current.Size() || original.ModTime() != current.ModTime() {
				return fmt.Errorf("output %s changed during build", output)
			}
			return os.Rename(binary, destination)
		}
		if action == "build" {
			return nil
		}
		cmd := exec.Command(binary, programArgs...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		err := cmd.Run()
		if exit, ok := err.(*exec.ExitError); ok {
			return &programExit{exit}
		}
		return err
	}
	if !noCache {
		if key, err := binaryCacheKey(tmp, target); err == nil {
			cachePath := cachedBinaryPath(key)
			if cachePath != "" {
				if _, statErr := os.Stat(cachePath); statErr == nil {
					if copyErr := copyFileAtomic(cachePath, binary); copyErr == nil {
						binaryCacheHits.Add(1)
						return finishBuild()
					}
				}
			}
			binaryCacheMisses.Add(1)
			if err = runGo(tmp, "build", "-o", binary, target); err != nil {
				return err
			}
			_ = storeBinaryCache(cachePath, binary)
			return finishBuild()
		}
	}
	if err = runGo(tmp, "build", "-o", binary, target); err != nil {
		return err
	}
	return finishBuild()
}
func executablePath(path string) string {
	if runtime.GOOS == "windows" && !strings.EqualFold(filepath.Ext(path), ".exe") {
		return path + ".exe"
	}
	return path
}

func goCommand(dir string, args ...string) *exec.Cmd {
	dir = resolvePath(dir)
	if len(args) > 0 && args[0] != "env" {
		mod := ""
		if info, err := os.Stat(filepath.Join(dir, "vendor", "modules.txt")); err == nil && !info.IsDir() {
			mod = "vendor"
		} else if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
			mod = "readonly"
		}
		if mod != "" {
			next := make([]string, 0, len(args)+1)
			next = append(next, args[0], "-mod="+mod)
			next = append(next, args[1:]...)
			args = next
		}
	}
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	if _, err := os.Stat(filepath.Join(dir, "go.work")); err == nil {
		cmd.Env = withEnv(os.Environ(), "GOWORK="+resolvePath(filepath.Join(dir, "go.work")))
	} else {
		cmd.Env = withEnv(os.Environ(), "GOWORK=off")
	}
	return cmd
}

func runGo(dir string, args ...string) error {
	cmd := goCommand(dir, args...)
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}

func runGoCaptured(dir string, args ...string) ([]byte, error) {
	var output bytes.Buffer
	cmd := goCommand(dir, args...)
	w := io.MultiWriter(os.Stdout, &output)
	cmd.Stdout, cmd.Stderr = w, w
	err := cmd.Run()
	return output.Bytes(), err
}
