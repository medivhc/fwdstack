// Package version carries the build identity injected by the release script.
//
// Source builds report a neutral "dev" version. Release builds override the
// variables with -ldflags "-X .../internal/version.Version=...".
package version

import "fmt"

var (
	// Version is the semantic release version, for example "0.7.0".
	Version = "0.7.0-dev"
	// Commit is the short git commit the binary was built from.
	Commit = "none"
	// Date is the UTC build timestamp.
	Date = "unknown"
)

// Full returns a single-line build identity suitable for -version output and
// release smoke tests.
func Full() string {
	return fmt.Sprintf("%s (commit %s, built %s)", Version, Commit, Date)
}
