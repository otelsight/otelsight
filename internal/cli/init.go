package cli

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/runner"
	"github.com/otelsight/otelsight/internal/scaffold"
	"github.com/otelsight/otelsight/internal/version"
)

// runTests runs the generated file; a seam, since its only error (the config
// no longer loads) cannot happen right after init loaded it.
var runTests = runner.Run

type initFlags struct {
	config, out, ci string
	force           bool
	noRun           bool
}

func newInit() *cobra.Command {
	var f initFlags
	cmd := &cobra.Command{
		Use:   "init --config <collector.yaml>",
		Short: "Set up a repository: a starter test file, sample fixtures, the settings file and CI",
		Long: "Init writes a test file with one snapshot test for each pipeline that takes data from a receiver,\n" +
			"fed by a small inline fixture, then runs it with --update to write the golden files. Next to the\n" +
			"test file it writes the same samples as fixtures/<signal>.yaml, and in the working directory (the\n" +
			"repository root) otelsight.settings.yaml: the config, the fixtures, the test file and starter --fail-on\n" +
			"rules, so otelsight diff, the GitHub Action and the GitLab include need no flags. Existing files are\n" +
			"kept unless --force. --ci github also writes .github/workflows/otelsight.yml; --ci gitlab prints the\n" +
			"include for .gitlab-ci.yml.\n" +
			"Exit codes: 0 ok, 2 usage or config error, or the test file exists (use --force).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doInit(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.config, "config", "", "Collector config (required)")
	fl.StringVarP(&f.out, "out", "o", config.DefaultTestFile, "test file to write")
	fl.BoolVar(&f.force, "force", false, "overwrite the test file")
	fl.BoolVar(&f.noRun, "no-run", false, "only write the test file, not the golden files")
	fl.StringVar(&f.ci, "ci", "", "wire otelsight into CI: github (writes the workflow) or gitlab (prints the include)")
	return cmd
}

func doInit(cmd *cobra.Command, f initFlags) error {
	if f.config == "" {
		return usage(errors.New("--config is required"))
	}
	if f.ci != "" && f.ci != "github" && f.ci != "gitlab" {
		return usage(fmt.Errorf("--ci %q: want github or gitlab", f.ci))
	}
	if _, err := os.Stat(f.out); err == nil && !f.force {
		return usage(fmt.Errorf("%s exists: pass --force to overwrite it", f.out))
	} else if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return usage(err)
	}
	cfg, err := config.Load(cmd.Context(), f.config, nil)
	if err != nil {
		return usage(err)
	}
	source(cmd, cfg)
	rel, err := relPath(f.out, f.config)
	if err != nil {
		return usage(err)
	}
	res := scaffold.Generate(cmd.Context(), cfg, rel, registry())
	stderr := cmd.ErrOrStderr()
	for _, s := range res.Skipped {
		fmt.Fprintf(stderr, "skipped %s: %s\n", s.Pipeline, s.Reason)
	}
	if res.Tests == 0 {
		return usage(fmt.Errorf("no pipeline to test in %s", f.config))
	}
	if err = os.WriteFile(f.out, res.YAML, 0o644); err != nil {
		return usage(fmt.Errorf("write %s: %w", f.out, err))
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "wrote %s: %d tests\n", f.out, res.Tests)
	if err = starter(out, f, res.Fixtures); err != nil {
		return usage(err)
	}
	if f.noRun {
		fmt.Fprintf(out, "next: otelsight run --update %s\n", f.out)
		return nil
	}
	file, _ := config.ParseTestFile(res.YAML)  // generated files always parse
	file.Dir, _ = absPath(filepath.Dir(f.out)) // relPath resolved it above
	results, err := runTests(cmd.Context(), file, runner.Options{
		Update: true, Registry: registry(), Fixture: fixture.Options{IgnoreObservedTime: true},
	})
	if err != nil {
		return usage(err)
	}
	for i := range results {
		r := &results[i]
		if r.Err != nil {
			return usage(r.Err)
		}
		fmt.Fprintf(out, "wrote %s\n", filepath.Join(filepath.Dir(f.out), r.Snapshot.Path))
	}
	fmt.Fprintln(out, "next: the fixtures are synthetic samples. Replace them with real traffic:\n"+
		"  otelsight record --out-dir <dir>   # an OTLP receiver: point a Collector or an SDK at it\n"+
		"  otelsight capture --input <file exporter output> -o <fixture>\n"+
		"then add expect: checks and review the golden files")
	return nil
}

// starterFailOn are the --fail-on rules init writes: error records lost,
// series multiplied, a high-cardinality attribute. A record drop and a
// pipeline removed are left out (filtering or retiring on purpose is not a
// regression); the review callout still shows a removed pipeline.
const starterFailOn = "[errors-down>0%, series-up>50%, cardinality]"

// checkoutStep is the pinned checkout of the workflow init writes, the same
// as examples/workflows/otelsight.yml (a test keeps them in step).
const checkoutStep = "actions/checkout@3d3c42e5aac5ba805825da76410c181273ba90b1 # v7.0.1"

// starter writes what a repository needs next to the test file: the sample
// fixtures, the settings file and, with --ci github, the workflow. A file
// that exists is kept unless --force.
func starter(out io.Writer, f initFlags, fixtures map[string][]byte) error {
	write := func(path string, b []byte) error {
		if _, err := os.Stat(path); err == nil && !f.force {
			fmt.Fprintf(out, "kept %s (--force rewrites it)\n", path)
			return nil
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, b, 0o644); err != nil {
			return fmt.Errorf("write %s: %w", path, err)
		}
		fmt.Fprintf(out, "wrote %s\n", path)
		return nil
	}
	dir := filepath.Join(filepath.Dir(f.out), "fixtures")
	for _, name := range slices.Sorted(maps.Keys(fixtures)) {
		b := append([]byte(fixture.SyntheticMarker+" written by otelsight init: made-up data, replace it with real traffic\n"), fixtures[name]...)
		if err := write(filepath.Join(dir, name), b); err != nil {
			return err
		}
	}
	cfg, err := relPath(SettingsFile, f.config)
	if err != nil {
		return err
	}
	fx, _ := relPath(SettingsFile, dir)     // resolved above
	test, _ := relPath(SettingsFile, f.out) // as well
	settings := "# yaml-language-server: $schema=https://raw.githubusercontent.com/otelsight/otelsight/main/schema/otelsight.settings.schema.json\n" +
		"# Written by otelsight init. otelsight, the GitHub Action and the GitLab include read it\n" +
		"# here and in every folder below. See https://otelsight.io/settings/\n" +
		"config: " + strconv.Quote(cfg) + "\n" +
		"fixtures: " + strconv.Quote(fx+"/*.yaml") + " # recordings (otelsight record) are *.otlp.json: widen the glob\n" +
		"report:\n  test-file: [" + strconv.Quote(test) + "]\n" +
		"diff:\n" +
		"  # Fail a pull request that loses error spans or logs, multiplies metric series,\n" +
		"  # adds a high-cardinality attribute or removes a pipeline. Add drop>N% to fail\n" +
		"  # on any record loss. The cost model is opt-in: see cost-per-gb.\n" +
		"  fail-on: " + starterFailOn + "\n"
	if err := write(SettingsFile, []byte(settings)); err != nil {
		return err
	}
	switch f.ci {
	case "github":
		paths := []string{SettingsFile}
		for _, p := range []string{path.Dir(cfg), path.Dir(test)} {
			p = strings.TrimPrefix(p+"/**", "./")
			if !slices.Contains(paths, p) {
				paths = append(paths, p)
			}
		}
		return write(filepath.Join(".github", "workflows", "otelsight.yml"), []byte(workflow(paths)))
	case "gitlab":
		fmt.Fprintf(out, "add to .gitlab-ci.yml:\n\ninclude:\n  - remote: https://raw.githubusercontent.com/otelsight/otelsight/%s/ci/gitlab/otelsight.yml\n\n"+
			"and a masked GITLAB_TOKEN CI/CD variable: a project access token with the api scope and the Reporter role\n", actionRef())
	}
	return nil
}

// actionRef is the otelsight release CI uses: this binary's, else main.
func actionRef() string {
	if v := strings.TrimPrefix(version.Version, "v"); semverLike.MatchString(v) {
		return "v" + v
	}
	return "main"
}

var semverLike = regexp.MustCompile(`^\d+\.\d+\.\d+$`)

// workflow is the GitHub Actions workflow init writes.
func workflow(paths []string) string {
	var b strings.Builder
	b.WriteString("# Written by otelsight init --ci github: on every pull request that touches the\n" +
		"# Collector config or its tests, otelsight diffs it against the base, runs the tests\n" +
		"# and keeps one comment up to date. Everything else is in otelsight.settings.yaml.\n" +
		"name: otelsight\n\non:\n  pull_request:\n    paths:\n")
	for _, p := range paths {
		fmt.Fprintf(&b, "      - %s\n", strconv.Quote(p))
	}
	b.WriteString("\npermissions:\n  contents: read\n  pull-requests: write # post or update the otelsight comment\n\n" +
		"jobs:\n  otelsight:\n    runs-on: ubuntu-latest\n    steps:\n" +
		"      - uses: " + checkoutStep + "\n        with:\n          fetch-depth: 0 # the diff reads the base config with git show\n" +
		"      - uses: otelsight/otelsight@" + actionRef() + " # pin a commit SHA for supply chain safety\n")
	return b.String()
}

// relPath is target relative to the directory of from, with forward slashes.
func relPath(from, target string) (string, error) {
	fromDir, err := absPath(filepath.Dir(from))
	if err != nil {
		return "", err
	}
	t, err := absPath(target)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(fromDir, t)
	if err != nil {
		return "", err
	}
	return filepath.ToSlash(rel), nil
}
