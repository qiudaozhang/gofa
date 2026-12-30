package main

import (
	"bufio"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
)

type coverageBlock struct {
	file                string
	startLine, startCol int
	endLine, endCol     int
	count               int
}

type generatedLinePos struct {
	file string
	line int
	ok   bool
}

type sourceLineCoverage struct {
	covered bool
}

type sourceFileCoverage struct {
	path    string
	covered int
	total   int
}

func parseCoverProfile(file string) ([]coverageBlock, error) {
	f, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var blocks []coverageBlock
	scanner := bufio.NewScanner(f)
	scanner.Buffer(make([]byte, 0, 64*1024), 4*1024*1024)
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" || strings.HasPrefix(line, "mode:") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) != 3 {
			return nil, fmt.Errorf("invalid coverage profile line: %s", line)
		}
		colon := strings.LastIndex(fields[0], ":")
		if colon <= 0 || colon == len(fields[0])-1 {
			return nil, fmt.Errorf("invalid coverage profile position: %s", fields[0])
		}
		filePart := fields[0][:colon]
		start, end, ok := strings.Cut(fields[0][colon+1:], ",")
		if !ok {
			return nil, fmt.Errorf("invalid coverage profile range: %s", fields[0])
		}
		sl, sc, ok1 := parseCoverPosition(start)
		el, ec, ok2 := parseCoverPosition(end)
		count, err := strconv.Atoi(fields[2])
		if !ok1 || !ok2 || err != nil {
			return nil, fmt.Errorf("invalid coverage profile range: %s", line)
		}
		blocks = append(blocks, coverageBlock{file: filePart, startLine: sl, startCol: sc, endLine: el, endCol: ec, count: count})
	}
	if err := scanner.Err(); err != nil {
		return nil, err
	}
	return blocks, nil
}

func parseCoverPosition(value string) (int, int, bool) {
	lineText, colText, ok := strings.Cut(value, ".")
	if !ok {
		return 0, 0, false
	}
	line, err1 := strconv.Atoi(lineText)
	col, err2 := strconv.Atoi(colText)
	return line, col, err1 == nil && err2 == nil && line > 0 && col > 0
}

// generatedSourceMap applies Go //line directives in a generated file. The
// returned slice is indexed by 1-based generated line number.
func generatedSourceMap(generated []byte) []generatedLinePos {
	lines := strings.Split(string(generated), "\n")
	out := make([]generatedLinePos, len(lines)+1)
	file := ""
	line := 0
	active := false
	for i, text := range lines {
		if rest, ok := strings.CutPrefix(text, "//line "); ok {
			if name, next, _, ok := parseLineDirective(rest); ok {
				file, line, active = name, next, true
			}
			continue
		}
		if active {
			// Generated expansion lines (closures, collection helpers and
			// multi-line renders) inherit the last explicit Gofa mark instead
			// of advancing through unrelated or nonexistent source lines.
			out[i+1] = generatedLinePos{file: file, line: line, ok: true}
		}
	}
	return out
}

func parseLineDirective(rest string) (string, int, int, bool) {
	last := strings.LastIndexByte(rest, ':')
	if last <= 0 {
		return "", 0, 0, false
	}
	prev := strings.LastIndexByte(rest[:last], ':')
	if prev <= 0 {
		// Support //line file:line without a column.
		line, err := strconv.Atoi(rest[last+1:])
		return rest[:last], line, 1, err == nil && line > 0
	}
	name := rest[:prev]
	line, err1 := strconv.Atoi(rest[prev+1 : last])
	col, err2 := strconv.Atoi(rest[last+1:])
	return name, line, col, err1 == nil && err2 == nil && line > 0 && col > 0
}

// gofaSourceCoverage maps Go coverage blocks back through generated //line
// directives and aggregates line coverage for project Gofa sources. Generated
// helpers without a source mapping, standard library virtual files, vendored
// code and test declarations are excluded.
func gofaSourceCoverage(profilePath, root, module string, generated, mapped map[string][]byte) ([]sourceFileCoverage, error) {
	blocks, err := parseCoverProfile(profilePath)
	if err != nil {
		return nil, err
	}
	byImport := map[string]string{}
	for key := range generated {
		if path.Base(key) != "gofa.go" {
			continue
		}
		dir := path.Dir(key)
		importPath := module
		if dir != "." {
			importPath = module + "/" + dir
		}
		byImport[importPath] = key
	}
	lineMaps := map[string][]generatedLinePos{}
	lineMap := func(key string) []generatedLinePos {
		if m, ok := lineMaps[key]; ok {
			return m
		}
		src := mapped[key]
		if src == nil {
			src = generated[key]
		}
		m := generatedSourceMap(src)
		lineMaps[key] = m
		return m
	}
	absRoot, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	absRoot = resolvePath(absRoot)
	files := map[string]map[int]*sourceLineCoverage{}
	projectSource := func(name string) (string, bool) {
		if name == "" || !filepath.IsAbs(name) {
			return "", false
		}
		clean := resolvePath(filepath.Clean(name))
		rel, err := filepath.Rel(absRoot, clean)
		if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) || filepath.IsAbs(rel) {
			return "", false
		}
		relSlash := filepath.ToSlash(rel)
		if strings.HasSuffix(relSlash, "_test.gofa") {
			return "", false
		}
		for _, part := range strings.Split(relSlash, "/") {
			if part == "vendor" || part == "__gofa_std" || part == "__gofa_deps" || part == ".git" {
				return "", false
			}
		}
		return relSlash, true
	}
	for _, block := range blocks {
		pkg := block.file
		if slash := strings.LastIndexByte(pkg, '/'); slash >= 0 {
			pkg = pkg[:slash]
		}
		key, ok := byImport[pkg]
		if !ok {
			continue
		}
		m := lineMap(key)
		endLine := block.endLine
		if endLine > block.startLine && block.endCol == 1 {
			endLine--
		}
		if block.startLine <= 0 || endLine < block.startLine || endLine >= len(m) {
			continue
		}
		for line := block.startLine; line <= endLine; line++ {
			pos := m[line]
			if !pos.ok {
				continue
			}
			rel, ok := projectSource(pos.file)
			if !ok {
				continue
			}
			lines := files[rel]
			if lines == nil {
				lines = map[int]*sourceLineCoverage{}
				files[rel] = lines
			}
			state := lines[pos.line]
			if state == nil {
				state = &sourceLineCoverage{}
				lines[pos.line] = state
			}
			if block.count > 0 {
				state.covered = true
			}
		}
	}
	result := make([]sourceFileCoverage, 0, len(files))
	for file, lines := range files {
		entry := sourceFileCoverage{path: file, total: len(lines)}
		for _, line := range lines {
			if line.covered {
				entry.covered++
			}
		}
		result = append(result, entry)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].path < result[j].path })
	return result, nil
}

func formatSourceCoverage(files []sourceFileCoverage) string {
	var b strings.Builder
	b.WriteString("Gofa source coverage:\n")
	if len(files) == 0 {
		b.WriteString("  no executable Gofa source lines found\n")
		return b.String()
	}
	totalCovered, totalLines := 0, 0
	for _, file := range files {
		pct := 0.0
		if file.total > 0 {
			pct = float64(file.covered) * 100 / float64(file.total)
		}
		fmt.Fprintf(&b, "  %s: %.1f%% (%d/%d lines)\n", file.path, pct, file.covered, file.total)
		totalCovered += file.covered
		totalLines += file.total
	}
	pct := 0.0
	if totalLines > 0 {
		pct = float64(totalCovered) * 100 / float64(totalLines)
	}
	fmt.Fprintf(&b, "  total: %.1f%% (%d/%d lines)\n", pct, totalCovered, totalLines)
	return b.String()
}
