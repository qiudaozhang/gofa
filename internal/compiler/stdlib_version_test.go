package compiler

import (
	"testing"

	"gofa/internal/version"
)

func TestStdlibVersionCoverage(t *testing.T) {
	entries, err := stdlibFiles.ReadDir("stdlibsrc")
	if err != nil {
		t.Fatal(err)
	}
	versions := version.StdlibVersionMap()
	seen := map[string]bool{}
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		seen[name] = true
		if versions[name] == "" {
			t.Errorf("standard library package %s has no version metadata", name)
		}
		if version.StdlibVersion(name) != versions[name] {
			t.Errorf("StdlibVersion(%q) does not use its package version", name)
		}
	}
	for name := range versions {
		if !seen[name] {
			t.Errorf("version metadata lists unknown standard library package %s", name)
		}
	}
}
