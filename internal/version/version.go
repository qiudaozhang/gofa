// Package version is the single source of truth for the preview toolchain
// versions shown by the CLI, LSP and local package/installer metadata.
package version

import "runtime"

// These are variables so local release validation can build a distinct test
// version with -ldflags -X without changing repository sources.
var (
	Compiler        = "0.6.0"
	StandardLibrary = "0.6.0"
	LSP             = "0.6.0"
	VSCodeExtension = "0.6.0"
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
