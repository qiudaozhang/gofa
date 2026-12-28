package main

import (
	"runtime"
	"strings"
)

// testExe returns the executable path used by tests on this platform.
func testExe(path string) string {
	if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(path), ".exe") {
		return path + ".exe"
	}
	return path
}
