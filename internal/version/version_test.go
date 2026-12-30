package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestVersionsMatchCorrespondenceTable(t *testing.T) {
	if Compiler != LSP || Compiler != VSCodeExtension {
		t.Fatalf("toolchain component versions must match: %+v", Current())
	}
	for name, v := range StdlibVersions {
		if v == "" {
			t.Fatalf("stdlib package %s has no version", name)
		}
	}
	if got := Current().StandardLibraryPackages["text"]; got != StdlibVersions["text"] {
		t.Fatalf("Current().StandardLibraryPackages[text] = %q, want %q", got, StdlibVersions["text"])
	}
	copyMap := StdlibVersionMap()
	copyMap["text"] = "mutated"
	if StdlibVersions["text"] == "mutated" {
		t.Fatal("StdlibVersionMap must return a copy")
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "editors", "vscode", "package.json"))
	if err != nil {
		t.Fatal(err)
	}
	var meta struct{ Version string }
	if err := json.Unmarshal(data, &meta); err != nil {
		t.Fatal(err)
	}
	if meta.Version != VSCodeExtension {
		t.Fatalf("VSIX package.json version %q != %q", meta.Version, VSCodeExtension)
	}
}
