package compiler

import (
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

// testExe returns the executable filename used by tests on this platform.
func testExe(dir, name string) string {
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}

// containsSourceLocation matches a Gofa source path in compiler output.
// Windows stack traces normalize recorded file paths to forward slashes, so
// compare both sides with filepath.ToSlash (and case-insensitively on Windows).
func containsSourceLocation(text, file string, line int) bool {
	haystack, needle := filepath.ToSlash(text), filepath.ToSlash(file)
	if runtime.GOOS == "windows" {
		haystack, needle = strings.ToLower(haystack), strings.ToLower(needle)
	}
	return strings.Contains(haystack, needle+":"+strconv.Itoa(line))
}
