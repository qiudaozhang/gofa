package version

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestVersionsMatchCorrespondenceTable(t *testing.T) {
	if Compiler != StandardLibrary || Compiler != LSP || Compiler != VSCodeExtension {
		t.Fatalf("preview component versions must match: %+v", Current())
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
