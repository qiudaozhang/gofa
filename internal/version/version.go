// Package version is the single source of truth for the component version
// identifiers shown by the CLI, LSP and local package/installer metadata.
//
// Public beta previews use the 0.0.x-beta version line. Release versions for
// M22/M23 remain subject to the project owner's decision.
package version

import "runtime"

// These are variables so release builds and local lifecycle tests can inject
// distinct version identifiers with -ldflags -X without changing sources.
var (
	Compiler        = "0.0.12-beta"
	StandardLibrary = "0.0.12-beta"
	LSP             = "0.0.12-beta"
	VSCodeExtension = "0.0.12-beta"
)

const (
	MinGoVersion    = "1.23"
	SQLiteGoVersion = "1.26"
)

type Info struct {
	Compiler                string            `json:"compiler"`
	StandardLibrary         string            `json:"standardLibrary"`
	StandardLibraryPackages map[string]string `json:"standardLibraryPackages"`
	LSP                     string            `json:"lsp"`
	VSCodeExtension         string            `json:"vscodeExtension"`
	MinGoVersion            string            `json:"minGoVersion"`
	SQLiteGoVersion         string            `json:"sqliteExampleGoVersion"`
	Platform                string            `json:"platform"`
	Architecture            string            `json:"architecture"`
}

func Current() Info {
	return Info{
		Compiler: Compiler, StandardLibrary: StandardLibrary, StandardLibraryPackages: StdlibVersionMap(),
		LSP: LSP, VSCodeExtension: VSCodeExtension,
		MinGoVersion: MinGoVersion, SQLiteGoVersion: SQLiteGoVersion,
		Platform: runtime.GOOS, Architecture: runtime.GOARCH,
	}
}
