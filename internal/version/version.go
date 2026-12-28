// Package version is the single source of truth for the component version
// identifiers shown by the CLI, LSP and local package/installer metadata.
//
// The values below are development placeholders, not a release decision:
// roadmap M22/M23 decide release versions with the project owner.
package version

import "runtime"

// These are variables so release builds and local lifecycle tests can inject
// distinct version identifiers with -ldflags -X without changing sources.
var (
	Compiler        = "0.0.0-dev"
	StandardLibrary = "0.0.0-dev"
	LSP             = "0.0.0-dev"
	VSCodeExtension = "0.0.0-dev"
)

const (
	MinGoVersion    = "1.23"
	SQLiteGoVersion = "1.26"
)

type Info struct {
	Compiler        string `json:"compiler"`
	StandardLibrary string `json:"standardLibrary"`
	LSP             string `json:"lsp"`
	VSCodeExtension string `json:"vscodeExtension"`
	MinGoVersion    string `json:"minGoVersion"`
	SQLiteGoVersion string `json:"sqliteExampleGoVersion"`
	Platform        string `json:"platform"`
	Architecture    string `json:"architecture"`
}

func Current() Info {
	return Info{
		Compiler: Compiler, StandardLibrary: StandardLibrary, LSP: LSP, VSCodeExtension: VSCodeExtension,
		MinGoVersion: MinGoVersion, SQLiteGoVersion: SQLiteGoVersion,
		Platform: runtime.GOOS, Architecture: runtime.GOARCH,
	}
}
