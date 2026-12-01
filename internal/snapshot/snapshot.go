// Package snapshot compares normalized output to golden files and renders
// unified diffs.
package snapshot

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// MaxDiffLines is how many diff lines a failure shows unless verbose.
const MaxDiffLines = 80

// Seams for write errors that tests cannot provoke as root.
var (
	mkdirAll  = os.MkdirAll
	writeFile = os.WriteFile
)

// Result is the outcome of one snapshot comparison.
type Result struct {
	Path    string
	Updated bool   // the golden file was (re)written
	Missing bool   // the golden file does not exist
	Diff    string // unified diff, golden to actual; empty when equal
}

// OK reports whether the snapshot passed.
func (r Result) OK() bool { return !r.Missing && r.Diff == "" }

// Check compares actual to the golden file at path; name is how reports
// show the path. With update, it writes actual instead (only when the
// content changed) and passes.
func Check(path, name string, actual []byte, update bool) (Result, error) {
	r := Result{Path: name}
	golden, err := os.ReadFile(path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		r.Missing = true
	case err != nil:
		return r, fmt.Errorf("snapshot: %w", err)
	}
	if update {
		if r.Missing || !bytes.Equal(golden, actual) {
			if err := mkdirAll(filepath.Dir(path), 0o755); err != nil {
				return r, fmt.Errorf("snapshot: %w", err)
			}
			if err := writeFile(path, actual, 0o644); err != nil {
				return r, fmt.Errorf("snapshot: %w", err)
			}
			r.Updated = true
		}
		r.Missing = false
		return r, nil
	}
	if !r.Missing && !bytes.Equal(golden, actual) {
		r.Diff = Unified(name, "actual", string(golden), string(actual))
	}
	return r, nil
}

// Trim cuts a diff to max lines and says how to see the rest.
func Trim(diff string, maxLines int) string {
	lines := strings.SplitAfter(strings.TrimSuffix(diff, "\n"), "\n")
	if len(lines) <= maxLines {
		return diff
	}
	return strings.Join(lines[:maxLines], "") + fmt.Sprintf("... %d more lines (run with -v for the full diff)\n", len(lines)-maxLines)
}
