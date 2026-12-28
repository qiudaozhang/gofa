package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gofa/internal/compiler"
	"gofa/internal/lsp"
)

func main() {
	if err := execute(os.Args[1:]); err != nil {
		var e *exec.ExitError
		if errors.As(err, &e) && e.ExitCode() > 0 {
			os.Exit(e.ExitCode())
		}
		fmt.Fprintln(os.Stderr, compiler.Explain(err))
		os.Exit(1)
	}
}
func execute(args []string) error {
	usage := errors.New("usage: gofa <check|emit|run|build|test|fmt|lsp> [options] <file.gofa|directory|./...>")
	if len(args) == 0 {
		return usage
	}
	action := args[0]
	if action == "lsp" {
		return lsp.Serve(os.Stdin, os.Stdout)
	}
	flags := flag.NewFlagSet(action, flag.ContinueOnError)
	var race, check, tests bool
	var output string
	switch action {
	case "build":
		flags.StringVar(&output, "o", "", "output path")
	case "test":
		flags.BoolVar(&race, "race", false, "detect data races")
	case "fmt":
		flags.BoolVar(&check, "check", false, "report formatting differences")
	case "check":
		flags.BoolVar(&tests, "tests", false, "include test declarations without running them")
	case "emit", "run":
	default:
		return usage
	}
	if err := flags.Parse(args[1:]); err != nil {
		return err
	}
	if flags.NArg() > 1 {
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
	tmp, err := os.MkdirTemp("", "gofa-")
	if err != nil {
		return err
	}
	defer os.RemoveAll(tmp)
	name := strings.TrimSuffix(filepath.Base(input), ".gofa")
	target := "."
	projectRoot := ""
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
		code, err = compiler.Compile(input, src)
		if err != nil {
			return err
		}
		if err = os.WriteFile(filepath.Join(tmp, "main.go"), code, 0600); err != nil {
			return err
		}
		p, err := compiler.NewProject(filepath.Dir(input), false)
		if err != nil {
			return err
		}
		projectRoot = p.Root
		if err = p.Write(tmp); err != nil {
			return err
		}
	} else {
		p, err := compiler.NewProject(input, tests || action == "test")
		if err != nil {
			return err
		}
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
					if tests {
						nested = append(nested, "--tests")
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
						if err := execute([]string{"check", file}); err != nil {
							return err
						}
					}
					return nil
				}
				return p.Load(child.Target)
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
		}
		if err != nil {
			return err
		}
		if action == "check" {
			return nil
		}
		projectRoot = p.Root
		if err = p.Write(tmp); err != nil {
			return err
		}
		name = filepath.Base(filepath.Join(p.Root, p.Target))
		if p.Target != "." {
			target = "./" + p.Target
		}
		code = p.Files[filepath.Join(p.Target, "gofa.go")]
		if action == "test" {
			a := []string{"test", "-count=1", "-v"}
			if race {
				a = append(a, "-race")
			}
			if recursive {
				target += "/..."
			}
			return runGo(tmp, append(a, target)...)
		}
		if (action == "run" || action == "build") && !p.Executable() {
			return errors.New("expected executable package with fn main()")
		}
	}
	if action == "check" {
		return nil
	}
	if action == "emit" {
		_, err = os.Stdout.Write(code)
		return err
	}
	binary := filepath.Join(tmp, "app")
	if action == "build" {
		if output == "" {
			output = name
		}
		binary, err = filepath.Abs(output)
		if err != nil {
			return err
		}
		if _, err = os.Lstat(binary); err == nil {
			return fmt.Errorf("output %s already exists", output)
		} else if !os.IsNotExist(err) {
			return err
		}
	}
	runBinary := func() error {
		if action == "build" {
			return nil
		}
		cmd := exec.Command(binary)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
		return cmd.Run()
	}
	if action == "build" || action == "run" {
		if key, err := binaryCacheKey(projectRoot, tmp); err == nil {
			cachePath := cachedBinaryPath(key)
			if cachePath != "" {
				if _, statErr := os.Stat(cachePath); statErr == nil {
					if copyErr := copyFileAtomic(cachePath, binary); copyErr == nil {
						binaryCacheHits.Add(1)
						return runBinary()
					}
				}
			}
			binaryCacheMisses.Add(1)
			if err = runGo(tmp, "build", "-o", binary, target); err != nil {
				return err
			}
			_ = storeBinaryCache(cachePath, binary)
			return runBinary()
		}
	}
	if err = runGo(tmp, "build", "-o", binary, target); err != nil || action == "build" {
		return err
	}
	return runBinary()
}
func runGo(dir string, args ...string) error {
	if len(args) > 0 {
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
	cmd.Stdout, cmd.Stderr = os.Stdout, os.Stderr
	return cmd.Run()
}
