// Package version exposes the build metadata of ezpi.
package version

// The variables below are overridden at link time, for example:
//
//	go build -ldflags "-X github.com/geekjam/ezpi/internal/version.Version=v1.2.3"
var (
	// Version is the human readable release version.
	Version = "0.1.0-dev"
	// Commit is the git revision the binary was built from.
	Commit = ""
	// Date is the build date in RFC 3339 form.
	Date = ""
)
