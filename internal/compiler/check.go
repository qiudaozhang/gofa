package compiler

import (
	"fmt"
	"go/types"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
)

// Checker is serialized by the language server. Only the imported Go
// metadata survives edits. Local Gora packages are rechecked from overlays.
type Checker struct {
	root, manifest string
	resolver       *resolver
}

func (c *Checker) Reset() { *c = Checker{} }
func (c *Checker) Check(file string, overlay map[string][]byte) error {
	dir := filepath.Dir(file)
	p, err := NewProject(dir, true)
	if err != nil {
		return err
	}
	mod, _ := os.ReadFile(filepath.Join(p.Root, "go.mod"))
	sum, _ := os.ReadFile(filepath.Join(p.Root, "go.sum"))
	key := string(mod) + "\x00" + string(sum)
	if c.root == p.Root && c.manifest == key && c.resolver != nil {
		p.imp = c.resolver
		p.imp.packages = map[string]*types.Package{}
		p.imp.functions = map[string]map[string]*function{}
	}
	c.root = p.Root
	c.manifest = key
	c.resolver = p.imp
	p.Overlay = overlay
	scripts, err := IndependentCommands(dir)
	if err == nil && len(scripts) > 0 {
		src := overlay[file]
		unit, err := parse(file, strings.NewReader(string(src)))
		if err != nil {
			return err
		}
		unit.name = "main"
		_, err = compileUnit(file, unit, "main", p.imp)
		return err
	}
	return p.Load(p.Target)
}

var atSource = regexp.MustCompile(`(?m)^(.+\.gora):(\d+):(\d+): (.+)$`)

type Problem struct {
	File, Message, Code string
	Line, Column        int
}

func Locate(err error) Problem {
	p := Problem{Message: err.Error(), Line: 1, Column: 1}
	if m := atSource.FindStringSubmatch(p.Message); m != nil {
		p.File = m[1]
		p.Line, _ = strconv.Atoi(m[2])
		p.Column, _ = strconv.Atoi(m[3])
		p.Message = m[4]
	}
	switch {
	case strings.HasPrefix(p.Message, "E0201:"):
		p.Code = "E0201"
	case strings.HasPrefix(p.Message, "E0301:"):
		p.Code = "E0301"
	case strings.Contains(p.Message, "non-exhaustive"):
		p.Code = "E0401"
	case strings.Contains(p.Message, "undefined:") || strings.Contains(p.Message, "unknown "):
		p.Code = "E0102"
	case strings.Contains(p.Message, "cannot use"):
		p.Code = "E0103"
	default:
		p.Code = "E0100"
	}
	return p
}
func Explain(err error) string {
	p := Locate(err)
	if p.File == "" {
		return err.Error()
	}
	b, readErr := os.ReadFile(p.File)
	if readErr != nil {
		return err.Error()
	}
	lines := strings.Split(string(b), "\n")
	if p.Line < 1 || p.Line > len(lines) {
		return err.Error()
	}
	line := lines[p.Line-1]
	indent := []rune(line)
	indent = indent[:min(max(p.Column-1, 0), len(indent))]
	for i, r := range indent {
		if r != '\t' {
			indent[i] = ' '
		}
	}
	msg := strings.TrimPrefix(p.Message, p.Code+": ")
	return fmt.Sprintf("%s:%d:%d: %s: %s\n  %s\n  %s^", p.File, p.Line, p.Column, p.Code, msg, line, string(indent))
}

// GoMembers shares the export cache with diagnostics. This also works when
// the line currently being edited ends in a dot and cannot yet parse.
func (c *Checker) GoMembers(file, path string) map[string]string {
	p, err := NewProject(filepath.Dir(file), false)
	if err != nil {
		return nil
	}
	r := p.imp
	if c.root == p.Root && c.resolver != nil {
		r = c.resolver
	}
	if r.prepare([]importSpec{{path: strconv.Quote(path)}}) != nil {
		return nil
	}
	pkg, err := r.Import(path)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for _, name := range pkg.Scope().Names() {
		obj := pkg.Scope().Lookup(name)
		if obj.Exported() {
			out[name] = types.ObjectString(obj, func(p *types.Package) string { return p.Name() })
		}
	}
	return out
}
