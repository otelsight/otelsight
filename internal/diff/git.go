package diff

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	pathpkg "path"
	"path/filepath"
	"regexp"
	"strings"
)

// Seams for filesystem errors that tests cannot provoke as root.
var (
	absPath      = filepath.Abs
	evalSymlinks = filepath.EvalSymlinks
	relPath      = filepath.Rel
	createTemp   = os.CreateTemp
	mkdirTemp    = os.MkdirTemp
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
	if errors.Is(err, exec.ErrNotFound) {
		return nil, errors.New("git is not installed: a base ref is read with git; compare with a base config file instead (--base-config)")
	}
	if err != nil {
		return nil, fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(stderr.String()))
	}
	return out, nil
}

// BaseConfig writes the version of path at git ref to a temporary directory
// next to path and returns the config's name and a cleanup func. Both the
// config and what it reads are taken at the ref: a symlink is followed as the
// ref had it, and repository files the config includes with ${file:...} are
// read at the ref too, so a change to an included file shows in the diff.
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
	// The directory as it is now; the file itself is followed at the ref.
	realDir, err := evalSymlinks(dir)
	if err != nil {
		return "", nil, err
	}
	rel, err := relPath(root, filepath.Join(realDir, filepath.Base(abs)))
	if err != nil {
		return "", nil, err
	}
	content, err := showAt(ctx, root, ref, filepath.ToSlash(rel))
	if errors.Is(err, errMissing) {
		return "", nil, ErrNotInBase
	}
	if err != nil {
		return "", nil, err
	}
	tmp, err := mkdirTemp(dir, ".otelsight-base-")
	if err != nil {
		return "", nil, err
	}
	cleanup := func() { _ = os.RemoveAll(tmp) }
	b := baseFiles{ctx: ctx, root: root, ref: ref, dir: tmp}
	if content, err = b.includes(content, 0); err != nil {
		cleanup()
		return "", nil, err
	}
	name := filepath.Join(tmp, filepath.Base(abs))
	if err := writeFile(name, content, 0o600); err != nil {
		cleanup()
		return "", nil, err
	}
	return name, cleanup, nil
}

// isUntracked reports whether the file at p, rel in the repository at root,
// exists in the working tree but not in the git index.
var isUntracked = func(ctx context.Context, root, rel, p string) (bool, error) {
	if _, err := os.Stat(p); err != nil {
		return false, nil
	}
	out, err := git(ctx, root, "--literal-pathspecs", "ls-files", "-z", "--", rel)
	if err != nil {
		return false, err
	}
	return len(out) == 0, nil
}

// errMissing: the path does not exist at the ref.
var errMissing = errors.New("does not exist at the ref")

// maxLinks bounds the symlinks followed for one path, like the kernel's 40.
const maxLinks = 40

// showAt returns the content of rel (slash separated, from the repository
// root) at ref, following symlinks as the ref has them.
func showAt(ctx context.Context, root, ref, rel string) ([]byte, error) {
	for range maxLinks {
		entry, err := git(ctx, root, "ls-tree", "-z", ref, "--", rel)
		if err != nil {
			return nil, err
		}
		if len(entry) == 0 {
			return nil, fmt.Errorf("%s %w %s", rel, errMissing, ref)
		}
		out, err := git(ctx, root, "show", ref+":"+rel)
		if err != nil {
			return nil, err
		}
		if !bytes.HasPrefix(entry, []byte("120000 ")) {
			return out, nil
		}
		target := string(out) // a symlink's blob is its target
		next := pathpkg.Clean(pathpkg.Join(pathpkg.Dir(rel), target))
		if pathpkg.IsAbs(target) || next == ".." || strings.HasPrefix(next, "../") {
			return nil, fmt.Errorf("%s at %s is a symlink out of the repository (%s)", rel, ref, target)
		}
		rel = next
	}
	return nil, fmt.Errorf("%s at %s: more than %d symlinks", rel, ref, maxLinks)
}

// fileRef is a file provider reference; its path is relative to the working
// directory, as the Collector reads it.
var fileRef = regexp.MustCompile(`\$\{file:([^}]+)\}`)

// maxIncludeDepth bounds nested includes (and include cycles).
const maxIncludeDepth = 10

type baseFiles struct {
	ctx            context.Context
	root, ref, dir string
}

// includes rewrites each ${file:...} reference to a repository file into a
// copy of that file at the ref, recursively. Files outside the repository and
// files git does not track (an ignored secret) are not versioned: they stay as
// they are, the same on both sides.
func (b baseFiles) includes(content []byte, depth int) ([]byte, error) {
	if depth > maxIncludeDepth {
		return nil, fmt.Errorf("includes nest more than %d deep", maxIncludeDepth)
	}
	done := map[string]bool{}
	for _, m := range fileRef.FindAllSubmatch(content, -1) {
		ref := string(m[1])
		if done[ref] {
			continue
		}
		done[ref] = true
		p, err := absPath(ref)
		if err != nil {
			return nil, err
		}
		if d, linkErr := evalSymlinks(filepath.Dir(p)); linkErr == nil {
			p = filepath.Join(d, filepath.Base(p))
		}
		rel, err := relPath(b.root, p)
		if err != nil {
			return nil, err
		}
		if rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			continue
		}
		data, err := showAt(b.ctx, b.root, b.ref, filepath.ToSlash(rel))
		if errors.Is(err, errMissing) {
			untracked, trackErr := isUntracked(b.ctx, b.root, filepath.ToSlash(rel), p)
			if trackErr != nil {
				return nil, fmt.Errorf("include %s: %w", ref, trackErr)
			}
			if untracked {
				continue
			}
		}
		if err != nil {
			return nil, fmt.Errorf("include %s: %w", ref, err)
		}
		if data, err = b.includes(data, depth+1); err != nil {
			return nil, fmt.Errorf("include %s: %w", ref, err)
		}
		f, err := createTemp(b.dir, "include-*-"+filepath.Base(p))
		if err != nil {
			return nil, err
		}
		name := f.Name()
		_ = f.Close()
		if err := writeFile(name, data, 0o600); err != nil {
			return nil, err
		}
		content = bytes.ReplaceAll(content, m[0], []byte("${file:"+name+"}"))
	}
	return content, nil
}
