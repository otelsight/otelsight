// Package version holds the pipetest build version and the pinned Collector release.
package version

import "fmt"

// Version is set at build time with -ldflags "-X github.com/paulojmdias/pipetest/internal/version.Version=...".
var Version = "dev"

// Commit is the git commit of the build, set like Version.
var Commit = "none"

// Collector is the Collector core and contrib release pipetest is built
// against. A test checks it against go.mod; `pipetest upgrade` overrides it
// with -ldflags when it builds pipetest against another release.
var Collector = "v0.166.0"

// String renders the `pipetest version` output.
func String() string {
	return fmt.Sprintf("pipetest %s (commit %s)\ncollector %s (core and contrib)\n", Version, Commit, Collector)
}
