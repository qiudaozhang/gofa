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
	source := string(data)
	s.Init(strings.NewReader(source))
	s.Mode &^= scanner.SkipComments
	levels := map[int]int{}
	protected := map[int]bool{}
	depth := 0
	for tok := s.Scan(); tok != scanner.EOF; tok = s.Scan() {
		line := s.Position.Line
		if tok == scanner.String && strings.HasPrefix(source[s.Position.Offset:], tripleQuote) {
			end, err := scanGofaString(source, s.Position.Offset, 0)
			if err != nil {
				return nil, err
			}
			for s.Pos().Offset < end {
				s.Next()
			}
			for i := line + 1; i <= s.Pos().Line; i++ {
				protected[i] = true
			}
			if _, ok := levels[line]; !ok {
				levels[line] = depth
			}
			continue
		}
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
	type change struct {
		original, formatted []byte
		info                os.FileInfo
	}
	changes := map[string]change{}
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
		if !d.Type().IsRegular() || !strings.HasSuffix(path, ".gofa") {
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
			info, err := d.Info()
			if err != nil {
				return err
			}
			changes[path] = change{src, formatted, info}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for path, b := range changes {
		fmt.Println(path)
		if !check {
			if err := replaceFormatted(path, b.original, b.formatted, b.info); err != nil {
				return err
			}
		}
	}
	if check && len(changes) > 0 {
		return fmt.Errorf("%d file(s) need formatting", len(changes))
	}
	return nil
}

// Stage in the same directory so a failed write cannot truncate the source.
// Recheck the snapshot before publishing to catch concurrent editor saves.
func replaceFormatted(path string, original, formatted []byte, info os.FileInfo) error {
	out, err := os.CreateTemp(filepath.Dir(path), ".gofa-fmt-*")
	if err != nil {
		return err
	}
	name := out.Name()
	defer os.Remove(name)
	if _, err = out.Write(formatted); err == nil {
		err = out.Chmod(info.Mode().Perm())
	}
	if err == nil {
		err = out.Sync()
	}
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	current, err := os.Lstat(path)
	if err != nil {
		return err
	}
	if !os.SameFile(info, current) || current.Mode() != info.Mode() {
		return fmt.Errorf("%s changed during formatting", path)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, original) {
		return fmt.Errorf("%s changed during formatting", path)
	}
	return os.Rename(name, path)
}
