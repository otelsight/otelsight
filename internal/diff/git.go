package diff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Seams for filesystem errors that tests cannot provoke as root.
var (
	absPath      = filepath.Abs
	evalSymlinks = filepath.EvalSymlinks
	relPath      = filepath.Rel
	createTemp   = os.CreateTemp
	writeFile    = os.WriteFile
)

// ErrNotInBase means the ref exists but does not have the config: the
// config is new, so every pipeline counts as added.
var ErrNotInBase = errors.New("the config does not exist at the base ref")

// git runs a git command in dir and returns its stdout.
func git(ctx context.Context, dir string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, "git", args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// BaseConfig writes the version of path at git ref to a temporary file next
// to path (so relative includes still resolve) and returns its name and a
// cleanup func. It runs `git show <ref>:<path relative to the repo root>`.
func BaseConfig(ctx context.Context, ref, path string) (string, func(), error) {
	abs, err := absPath(path)
	if err != nil {
		return "", nil, err
	}
	dir := filepath.Dir(abs)
	top, err := git(ctx, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", nil, err
	}
	root, err := evalSymlinks(strings.TrimSpace(string(top)))
	if err != nil {
		return "", nil, err
	}
	real, err := evalSymlinks(abs)
	if err != nil {
		return "", nil, err
	}
	rel, err := relPath(root, real)
	if err != nil {
		return "", nil, err
	}
	content, err := git(ctx, root, "show", ref+":"+filepath.ToSlash(rel))
	if err != nil {
		if _, verr := git(ctx, root, "rev-parse", "--verify", "--quiet", ref+"^{commit}"); verr == nil {
			return "", nil, ErrNotInBase
		}
		return "", nil, err
	}
	f, err := createTemp(dir, ".otelsight-base-*.yaml")
	if err != nil {
		return "", nil, err
	}
	name := f.Name()
	_ = f.Close()
	cleanup := func() { _ = os.Remove(name) }
	if err := writeFile(name, content, 0o600); err != nil {
		cleanup()
		return "", nil, err
	}
	return name, cleanup, nil
}
