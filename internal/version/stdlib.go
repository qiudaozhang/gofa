package version

// StdlibVersions records the version of each embedded standard library
// package. Packages can advance independently of the compiler and of each
// other; releases should update only the entries whose public API or behavior
// changed. StandardLibrary remains the default/base identifier reported by
// older clients.
var StdlibVersions = map[string]string{
	"bytes":       "0.0.10-beta",
	"collections": "0.0.10-beta",
	"context":     "0.0.10-beta",
	"decimal":     "0.0.10-beta",
	"dynamic":     "0.0.10-beta",
	"env":         "0.0.10-beta",
	"errors":      "0.0.10-beta",
	"fs":          "0.0.10-beta",
	"io":          "0.0.10-beta",
	"json":        "0.0.10-beta",
	"money":       "0.0.10-beta",
	"os":          "0.0.10-beta",
	"path":        "0.0.10-beta",
	"row":         "0.0.10-beta",
	"sql":         "0.0.10-beta",
	"text":        "0.0.10-beta",
	"time":        "0.0.10-beta",
}

// StdlibVersion returns the embedded standard library package version or the
// fallback standard library identifier for unknown packages.
func StdlibVersion(name string) string {
	if v := StdlibVersions[name]; v != "" {
		return v
	}
	return StandardLibrary
}

// StdlibVersionMap returns a copy of the per-package version map so callers
// cannot mutate the process-wide metadata.
func StdlibVersionMap() map[string]string {
	out := make(map[string]string, len(StdlibVersions))
	for name, v := range StdlibVersions {
		out[name] = v
	}
	return out
}
