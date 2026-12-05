// Package upgrade builds otelsight against another Collector release and
// compares every test's output between the two builds.
package upgrade

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/otelsight/otelsight/internal/diff"
	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/version"
)

// Module is otelsight's module path.
const Module = "github.com/otelsight/otelsight"

// collectorModules are the module prefixes whose v0 releases move together: core and contrib.
// Each is a set released under one version, but either can ship a patch the other lacks.
var collectorModules = []string{"go.opentelemetry.io/collector", "github.com/open-telemetry/opentelemetry-collector-contrib"}

// Runner runs a command in dir and returns its combined output.
type Runner func(ctx context.Context, dir, name string, args ...string) ([]byte, error)

// Exec is the Runner that runs real commands.
func Exec(ctx context.Context, dir, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return out, fmt.Errorf("%s %s: %w: %s", name, strings.Join(args, " "), err, strings.TrimSpace(string(out)))
	}
	return out, nil
}

// Options control a build.
type Options struct {
	To         string // the target Collector release, for example v0.167.0
	Source     string // a otelsight source tree; empty: the running release from the module cache
	Work       string // scratch directory
	Run        Runner
	Components []Component // processors and connectors to add, from a builder manifest
	Label      string      // appended to the version, default To
}

// GeneratedFile is where Build registers Components in the source copy.
const GeneratedFile = "internal/engine/zz_manifest.go"

// Build compiles otelsight with every Collector module at opts.To and returns
// the binary's path. It needs the network to download modules.
func Build(ctx context.Context, opts Options) (string, error) {
	if !strings.HasPrefix(opts.To, "v0.") {
		return "", fmt.Errorf("--to %q: want a v0.x.y Collector release", opts.To)
	}
	src := opts.Source
	if src == "" {
		if version.Version == "dev" {
			return "", errors.New("a dev build does not know its source release: pass --source <otelsight checkout>")
		}
		out, err := opts.Run(ctx, opts.Work, "go", "mod", "download", "-json", Module+"@"+version.Version)
		if err != nil {
			return "", err
		}
		var m struct{ Dir string }
		if err := json.Unmarshal(out, &m); err != nil || m.Dir == "" {
			return "", fmt.Errorf("go mod download: no source directory in %q", out)
		}
		src = m.Dir
	}
	dir := filepath.Join(opts.Work, "src")
	if err := os.CopyFS(dir, os.DirFS(src)); err != nil {
		return "", fmt.Errorf("copy %s: %w", src, err)
	}
	out, err := opts.Run(ctx, dir, "go", "mod", "edit", "-json")
	if err != nil {
		return "", err
	}
	var mod struct {
		Require []struct {
			Path     string
			Version  string
			Indirect bool
		}
	}
	if err := json.Unmarshal(out, &mod); err != nil {
		return "", fmt.Errorf("go mod edit -json: %w", err)
	}
	// Each module set's version is looked up once, from the first of its modules asked for.
	versions := map[string]string{}
	at := func(path string) (string, error) {
		set := set(path)
		if v, ok := versions[set]; ok {
			return path + "@" + v, nil
		}
		v, err := resolve(ctx, opts.Run, dir, path, opts.To)
		if err != nil {
			return "", err
		}
		versions[set] = v
		return path + "@" + v, nil
	}
	args := []string{"get"}
	for _, r := range mod.Require {
		if !r.Indirect && strings.HasPrefix(r.Version, "v0.") && collector(r.Path) {
			arg, err := at(r.Path)
			if err != nil {
				return "", err
			}
			args = append(args, arg)
		}
	}
	if len(args) == 1 {
		return "", errors.New("go.mod requires no v0 Collector module")
	}
	if len(opts.Components) > 0 {
		mods, err := register(dir, opts.Components, at)
		if err != nil {
			return "", err
		}
		args = append(args, mods...)
	}
	label := opts.Label
	if label == "" {
		label = opts.To
	}
	bin := filepath.Join(opts.Work, "otelsight-"+label)
	ldflags := fmt.Sprintf("-X %s/internal/version.Collector=%s -X %s/internal/version.Version=%s+%s", Module, opts.To, Module, version.Version, label)
	for _, step := range [][]string{args, {"mod", "tidy"}, {"build", "-ldflags", ldflags, "-o", bin, "./cmd/otelsight"}} {
		if _, err := opts.Run(ctx, dir, "go", step...); err != nil {
			return "", err
		}
	}
	return bin, nil
}

// resolve returns the version of module's set for the release to: the release itself if the set
// has it, else the set's highest earlier patch of the same minor. Core and contrib each ship patch
// releases the other may not have (contrib v0.165.1 runs on core v0.165.0).
func resolve(ctx context.Context, run Runner, dir, module, to string) (string, error) {
	out, err := run(ctx, dir, "go", "list", "-m", "-versions", module)
	if err != nil {
		return "", err
	}
	fields := strings.Fields(string(out))
	if len(fields) > 0 {
		fields = fields[1:] // the module path
	}
	v, ok := pick(fields, to)
	if !ok {
		minor := to[:strings.LastIndex(to, ".")]
		return "", fmt.Errorf("collector release %s: %s has no release in %s", to, set(module), minor)
	}
	return v, nil
}

// pick returns to if versions has it, else the highest version of the same minor with a lower
// patch. Pre-releases and other minors never match.
func pick(versions []string, to string) (string, bool) {
	dot := strings.LastIndex(to, ".")
	minor, want := to[:dot+1], to[dot+1:]
	z, err := strconv.Atoi(want)
	if err != nil {
		return "", false
	}
	best := -1
	for _, v := range versions {
		if v == to {
			return to, true
		}
		p, err := strconv.Atoi(strings.TrimPrefix(v, minor))
		if strings.HasPrefix(v, minor) && err == nil && p < z && p > best {
			best = p
		}
	}
	if best < 0 {
		return "", false
	}
	return minor + strconv.Itoa(best), true
}

// set returns the Collector module set path belongs to, or "" for any other module.
func set(path string) string {
	for _, p := range collectorModules {
		if strings.HasPrefix(path, p+"/") {
			return p
		}
	}
	return ""
}

func collector(path string) bool { return set(path) != "" }

// Entry is one test's output, as written by `otelsight outputs`.
type Entry struct {
	Name      string `json:"name"`
	Signal    string `json:"signal,omitempty"`
	RecordsIn int    `json:"records_in"`
	File      string `json:"file,omitempty"` // normalized output, relative to the manifest
	Error     string `json:"error,omitempty"`
}

// ManifestName is the manifest file `otelsight outputs` writes.
const ManifestName = "manifest.json"

// WriteManifest writes entries to dir.
func WriteManifest(dir string, entries []Entry) error {
	b, _ := json.MarshalIndent(entries, "", "  ") // entries only hold plain values
	return os.WriteFile(filepath.Join(dir, ManifestName), b, 0o644)
}

// Outputs runs bin's hidden outputs command on the test file and reads the result.
func Outputs(ctx context.Context, run Runner, bin, testFile, dir string) ([]Entry, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	if _, err := run(ctx, filepath.Dir(testFile), bin, "outputs", testFile, "--dir", dir); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(dir, ManifestName))
	if err != nil {
		return nil, err
	}
	var es []Entry
	if err := json.Unmarshal(b, &es); err != nil {
		return nil, fmt.Errorf("%s: %w", ManifestName, err)
	}
	return es, nil
}

// Compare builds a report with one row per test, from the outputs of the
// current build (base) and the target build (head).
func Compare(baseDir string, base []Entry, headDir string, head []Entry, cost diff.Cost) (*diff.Report, error) {
	rep := &diff.Report{Title: "otelsight upgrade", Cost: cost}
	heads := map[string]Entry{}
	for _, e := range head {
		heads[e.Name] = e
	}
	for _, b := range base {
		h, ok := heads[b.Name]
		if !ok {
			return nil, fmt.Errorf("test %q: missing from the target build's outputs", b.Name)
		}
		if b.Error != "" || h.Error != "" {
			return nil, fmt.Errorf("test %q: base: %q, target: %q", b.Name, b.Error, h.Error)
		}
		bd, err := load(baseDir, b)
		if err != nil {
			return nil, err
		}
		hd, err := load(headDir, h)
		if err != nil {
			return nil, err
		}
		rep.Pipelines = append(rep.Pipelines, diff.Docs(b.Name, b.RecordsIn, &bd, &hd, cost))
	}
	return rep, nil
}

func load(dir string, e Entry) (fixture.Doc, error) {
	b, err := os.ReadFile(filepath.Join(dir, e.File))
	if err != nil {
		return fixture.Doc{}, fmt.Errorf("test %q: %w", e.Name, err)
	}
	d, err := fixture.NewDoc(fixture.Signal(e.Signal), bytes.TrimSpace(b))
	if err != nil {
		return fixture.Doc{}, fmt.Errorf("test %q: %w", e.Name, err)
	}
	return d, nil
}
