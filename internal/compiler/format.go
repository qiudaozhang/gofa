package compiler

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/scanner"
)

// Format normalizes indentation without moving tokens across newlines.
// Keep multiline comment interiors and literal contents intact.
func Format(file string, data []byte) ([]byte, error) {
	if _, err := parseUnit(file, bytes.NewReader(data)); err != nil {
		return nil, err
	}
	var s scanner.Scanner
	s.Init(bytes.NewReader(data))
	s.Mode &^= scanner.SkipComments
	levels := map[int]int{}
	protected := map[int]bool{}
	depth := 0
	for tok := s.Scan(); tok != scanner.EOF; tok = s.Scan() {
		line := s.Position.Line
		if tok == '}' || tok == ']' || tok == ')' {
			depth--
		}
		if _, ok := levels[line]; !ok {
			levels[line] = max(0, depth)
		}
		if tok == '{' || tok == '[' || tok == '(' {
			depth++
		}
		for n := strings.Count(s.TokenText(), "\n"); n > 0; n-- {
			protected[line+n] = true
		}
	}
	lines := strings.Split(string(data), "\n")
	for i, line := range lines {
		if protected[i+1] {
			continue
		}
		t := strings.TrimSpace(line)
		if t == "" {
			lines[i] = ""
			continue
		}
		d := levels[i+1]
		if strings.HasPrefix(t, ".") {
			d++
		}
		lines[i] = strings.Repeat("    ", d) + t
	}
	return []byte(strings.TrimRight(strings.Join(lines, "\n"), "\n") + "\n"), nil
}
func FormatPath(input string, recursive, check bool) error {
	changes := map[string][]byte{}
	err := filepath.WalkDir(input, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path != input && (!recursive || d.Name() == ".git" || d.Name() == "vendor") {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".gora") {
			return nil
		}
		src, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		formatted, err := Format(path, src)
		if err != nil {
			return err
		}
		if !bytes.Equal(src, formatted) {
			changes[path] = formatted
		}
		return nil
	})
	if err != nil {
		return err
	}
	for path, b := range changes {
		fmt.Println(path)
		if !check {
			if err := os.WriteFile(path, b, 0644); err != nil {
				return err
			}
		}
	}
	if check && len(changes) > 0 {
		return fmt.Errorf("%d file(s) need formatting", len(changes))
	}
	return nil
}
