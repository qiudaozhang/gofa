package compiler

import (
	"path/filepath"
	"runtime"
	"strings"
)

// testExe returns the executable filename used by tests on this platform.
func testExe(dir, name string) string {
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(name), ".exe") {
		name += ".exe"
	}
	return filepath.Join(dir, name)
}
