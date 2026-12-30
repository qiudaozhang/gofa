package compiler

import (
	"regexp"
	"strconv"
	"strings"
)

// EntryPoint describes a runnable declaration in an editor buffer.
type EntryPoint struct {
	Offset      int
	TestPattern string
}

func EntryPoints(file, text string) []EntryPoint {
	unit, err := parseUnit(file, strings.NewReader(text))
	if err != nil {
		return nil
	}
	var entries []EntryPoint
	for _, f := range unit.funcs {
		if f.test != "" && strings.HasSuffix(file, "_test.gofa") {
			name, err := strconv.Unquote(f.test)
			if err == nil {
				entries = append(entries, EntryPoint{f.pos.Offset, "^" + regexp.QuoteMeta(name) + "$"})
			}
		} else if f.name == "main" && f.owner == "" {
			entries = append(entries, EntryPoint{Offset: f.pos.Offset})
		}
	}
	return entries
}
