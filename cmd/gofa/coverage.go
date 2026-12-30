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
//
// Go coverprofile positions use two conventions depending on the Go toolchain:
// older releases report adjusted Gofa line numbers, while newer releases keep
// generated Go line numbers with the mapped filename. Both are normalized back
// to the explicit //line marks emitted for Gofa statements.
func gofaSourceCoverage(profilePath, root, module string, generated, mapped map[string][]byte) ([]sourceFileCoverage, error) {
	blocks, err := parseCoverProfile(profilePath)
	if err != nil {
		return nil, err
	}
	byImport := map[string]string{}
	keyLines := map[string][]string{}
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
		src := mapped[key]
		if src == nil {
			src = generated[key]
		}
		keyLines[key] = strings.Split(string(src), "\n")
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
	excludedPart := func(part string) bool {
		return part == "vendor" || part == "__gofa_std" || part == "__gofa_deps" || part == ".git"
	}
	cleanRel := func(relSlash string) (string, bool) {
		if relSlash == "" || relSlash == "." || relSlash == ".." || strings.HasPrefix(relSlash, "../") || strings.HasPrefix(relSlash, "/") {
			return "", false
		}
		if strings.HasSuffix(relSlash, "_test.gofa") {
			return "", false
		}
		for _, part := range strings.Split(relSlash, "/") {
			if excludedPart(part) {
				return "", false
			}
		}
		return relSlash, true
	}
	projectSource := func(name string) (string, bool) {
		if name == "" || !filepath.IsAbs(name) {
			return "", false
		}
		clean := resolvePath(filepath.Clean(name))
		rel, err := filepath.Rel(absRoot, clean)
		if err != nil || filepath.IsAbs(rel) {
			return "", false
		}
		return cleanRel(filepath.ToSlash(rel))
	}
	projectProfileSource := func(name string) (string, bool) {
		if filepath.IsAbs(name) {
			return projectSource(name)
		}
		if name == module {
			return "", false
		}
		if strings.HasPrefix(name, module+"/") {
			return cleanRel(strings.TrimPrefix(name, module+"/"))
		}
		return "", false
	}
	// Decide whether profile positions for mapped .gofa files are generated Go
	// line numbers or already-adjusted Gofa line numbers.
	logicalPositions := false
	for _, block := range blocks {
		if !strings.HasSuffix(block.file, ".gofa") {
			continue
		}
		rel, ok := projectProfileSource(block.file)
		if !ok {
			continue
		}
		_ = rel
		pkg := block.file
		if slash := strings.LastIndexByte(pkg, '/'); slash >= 0 {
			pkg = pkg[:slash]
		}
		key, ok := byImport[pkg]
		if !ok {
			continue
		}
		lines := keyLines[key]
		if block.startLine < 1 || block.endLine > len(lines) ||
			block.startCol > len(lines[block.startLine-1])+1 ||
			block.endCol > len(lines[block.endLine-1])+1 {
			logicalPositions = true
			break
		}
	}
	logicalMaps := map[string]map[string]map[int]generatedLinePos{}
	logicalMap := func(key, rel string) map[int]generatedLinePos {
		if logicalMaps[key] == nil {
			src := mapped[key]
			if src == nil {
				src = generated[key]
			}
			logicalMaps[key] = buildLogicalSourceMap(src, projectSource)
		}
		return logicalMaps[key][rel]
	}
	sourceLines := map[string][]string{}
	isCoverable := func(rel string, line int) bool {
		lines, ok := sourceLines[rel]
		if !ok {
			data, err := os.ReadFile(filepath.Join(absRoot, filepath.FromSlash(rel)))
			if err == nil {
				lines = strings.Split(string(data), "\n")
			}
			sourceLines[rel] = lines
		}
		if line < 1 || line > len(lines) {
			return false
		}
		trimmed := strings.TrimSpace(lines[line-1])
		if trimmed == "" || strings.HasPrefix(trimmed, "//") || strings.HasPrefix(trimmed, "/*") || strings.HasPrefix(trimmed, "*") {
			return false
		}
		if trimmed == "{" || trimmed == "}" || strings.HasPrefix(trimmed, "} else") {
			return false
		}
		if strings.HasSuffix(trimmed, "{") {
			fields := strings.Fields(trimmed)
			if len(fields) > 0 && fields[0] == "pub" {
				fields = fields[1:]
			}
			if len(fields) > 0 {
				switch fields[0] {
				case "fn", "struct", "enum", "interface", "impl", "test":
					return false
				}
			}
		}
		return true
	}
	add := func(rel string, line int, covered bool) {
		if !isCoverable(rel, line) {
			return
		}
		lines := files[rel]
		if lines == nil {
			lines = map[int]*sourceLineCoverage{}
			files[rel] = lines
		}
		state := lines[line]
		if state == nil {
			state = &sourceLineCoverage{}
			lines[line] = state
		}
		if covered {
			state.covered = true
		}
	}
	for _, block := range blocks {
		if path.Base(block.file) == "gofa.go" {
			continue
		}
		rel, ok := projectProfileSource(block.file)
		if !ok {
			continue
		}
		pkg := block.file
		if slash := strings.LastIndexByte(pkg, '/'); slash >= 0 {
			pkg = pkg[:slash]
		}
		key, ok := byImport[pkg]
		if !ok {
			continue
		}
		endLine := block.endLine
		if endLine > block.startLine && block.endCol == 1 {
			endLine--
		}
		if block.startLine <= 0 || endLine < block.startLine {
			continue
		}
		if logicalPositions {
			m := logicalMap(key, rel)
			for line := block.startLine; line <= endLine; line++ {
				pos, ok := m[line]
				if !ok || !pos.ok {
					continue
				}
				add(rel, pos.line, block.count > 0)
			}
			continue
		}
		m := lineMap(key)
		if endLine >= len(m) {
			continue
		}
		for line := block.startLine; line <= endLine; line++ {
			pos := m[line]
			if !pos.ok {
				continue
			}
			srcRel, ok := projectSource(pos.file)
			if !ok {
				continue
			}
			add(srcRel, pos.line, block.count > 0)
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

// buildLogicalSourceMap follows Go //line line-incrementing semantics for
// coverprofile files written by older Go toolchains. Each logical source line
// maps back to the last explicit directive line emitted for its generated
// line, so compiler-generated expansion lines stay attached to their statement.
func buildLogicalSourceMap(src []byte, normalize func(string) (string, bool)) map[string]map[int]generatedLinePos {
	lines := strings.Split(string(src), "\n")
	out := map[string]map[int]generatedLinePos{}
	rel := ""
	explicit := 0
	logical := 0
	active := false
	for _, text := range lines {
		if rest, ok := strings.CutPrefix(text, "//line "); ok {
			if name, line, _, ok := parseLineDirective(rest); ok {
				if next, ok := normalize(name); ok {
					rel, explicit, logical, active = next, line, line, true
				} else {
					active = false
				}
			}
			continue
		}
		if !active {
			continue
		}
		m := out[rel]
		if m == nil {
			m = map[int]generatedLinePos{}
			out[rel] = m
		}
		m[logical] = generatedLinePos{file: rel, line: explicit, ok: true}
		logical++
	}
	return out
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
