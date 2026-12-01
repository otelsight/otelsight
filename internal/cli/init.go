package cli

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/runner"
	"github.com/otelsight/otelsight/internal/scaffold"
)

// runTests runs the generated file; a seam, since its only error (the config
// no longer loads) cannot happen right after init loaded it.
var runTests = runner.Run

type initFlags struct {
	config, out string
	force       bool
	noRun       bool
}

func newInit() *cobra.Command {
	var f initFlags
	cmd := &cobra.Command{
		Use:   "init --config <collector.yaml>",
		Short: "Write a starter test file: one snapshot test per pipeline",
		Long: "Init writes a test file with one snapshot test for each pipeline that takes data from a receiver,\n" +
			"fed by a small inline fixture, then runs it with --update to write the golden files.\n" +
			"Exit codes: 0 ok, 2 usage or config error, or the test file exists (use --force).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doInit(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.config, "config", "", "Collector config (required)")
	fl.StringVarP(&f.out, "out", "o", config.DefaultTestFile, "test file to write")
	fl.BoolVar(&f.force, "force", false, "overwrite the test file")
	fl.BoolVar(&f.noRun, "no-run", false, "only write the test file, not the golden files")
	return cmd
}

func doInit(cmd *cobra.Command, f initFlags) error {
	if f.config == "" {
		return usage(errors.New("--config is required"))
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
	fmt.Fprintln(out, "next: replace the sample data with your own, add expect: checks, and review the golden files")
	return nil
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
