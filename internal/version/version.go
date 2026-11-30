// Package version holds the otelsight build version and the pinned Collector release.
package version

import "fmt"

// Version is set at build time with -ldflags "-X github.com/otelsight/otelsight/internal/version.Version=...".
var Version = "dev"

// Commit is the git commit of the build, set like Version.
var Commit = "none"

// Collector is the Collector core and contrib release otelsight is built
// against. A test checks it against go.mod; `otelsight upgrade` overrides it
// with -ldflags when it builds otelsight against another release.
var Collector = "v0.166.0"

// String renders the `otelsight version` output.
func String() string {
	return fmt.Sprintf("otelsight %s (commit %s)\ncollector %s (core and contrib)\n", Version, Commit, Collector)
}
