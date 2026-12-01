package cli

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/diff"
	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/runner"
	"github.com/otelsight/otelsight/internal/upgrade"
)

// Seams for the upgrade command: the binary, scratch space and command runner.
var (
	absPath    = filepath.Abs
	executable = os.Executable
	mkdirTemp  = os.MkdirTemp
	runCommand = upgrade.Exec
)

type upgradeFlags struct {
	to, source, format, failOn string
	keep                       bool
}

func newUpgrade() *cobra.Command {
	var f upgradeFlags
	cmd := &cobra.Command{
		Use:   "upgrade [otelsight.yaml] --to <collector-version>",
		Short: "Run the same tests against another Collector release and diff the outputs",
		Long: "Upgrade builds otelsight with every Collector core and contrib module at --to (this needs Go and network access\n" +
			"to download modules), runs every test of the test file with both builds and reports how each test's output\n" +
			"changed, in the diff formats. Exit codes: 0 ok, 1 a --fail-on rule triggered, 2 usage, build or config error.",
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := config.DefaultTestFile
			if len(args) == 1 {
				path = args[0]
			}
			return doUpgrade(cmd, path, f)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.to, "to", "", "target Collector release, for example v0.167.0 (required)")
	fl.StringVar(&f.source, "source", "", "otelsight source tree to build from (default: this release from the Go module cache)")
	fl.StringVar(&f.format, "format", "text", "output format: text, markdown or json")
	fl.StringVar(&f.failOn, "fail-on", "", "comma-separated --fail-on rules, as in diff")
	fl.BoolVar(&f.keep, "keep", false, "keep the scratch directory and print its path")
	return cmd
}

func doUpgrade(cmd *cobra.Command, path string, f upgradeFlags) error {
	ctx := cmd.Context()
	if f.to == "" {
		return usage(fmt.Errorf("--to is required"))
	}
	if f.format != "text" && f.format != "markdown" && f.format != "json" {
		return usage(fmt.Errorf("--format %q: want text, markdown or json", f.format))
	}
	rules, err := diff.ParseRules(f.failOn)
	if err != nil {
		return usage(err)
	}
	testFile, err := absPath(path)
	if err != nil {
		return usage(err)
	}
	self, err := executable()
	if err != nil {
		return usage(err)
	}
	work, err := mkdirTemp("", "otelsight-upgrade-")
	if err != nil {
		return usage(err)
	}
	if f.keep {
		fmt.Fprintln(cmd.ErrOrStderr(), "info: scratch directory", work)
	} else {
		defer os.RemoveAll(work)
	}
	fmt.Fprintf(cmd.ErrOrStderr(), "info: building otelsight against Collector %s\n", f.to)
	bin, err := upgrade.Build(ctx, upgrade.Options{To: f.to, Source: f.source, Work: work, Run: runCommand})
	if err != nil {
		return usage(err)
	}
	baseDir, headDir := filepath.Join(work, "base"), filepath.Join(work, "head")
	base, err := upgrade.Outputs(ctx, runCommand, self, testFile, baseDir)
	if err != nil {
		return usage(err)
	}
	head, err := upgrade.Outputs(ctx, runCommand, bin, testFile, headDir)
	if err != nil {
		return usage(err)
	}
	rep, err := upgrade.Compare(baseDir, base, headDir, head, diff.Cost{})
	if err != nil {
		return usage(err)
	}
	return report(cmd, rep, f.format, rules, "")
}

func newOutputs() *cobra.Command {
	var dir string
	cmd := &cobra.Command{
		Use:    "outputs [otelsight.yaml] --dir <dir>",
		Short:  "Write each test's normalized output to a directory (used by upgrade)",
		Hidden: true,
		Args:   cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := config.DefaultTestFile
			if len(args) == 1 {
				path = args[0]
			}
			return doOutputs(cmd, path, dir)
		},
	}
	cmd.Flags().StringVar(&dir, "dir", "", "directory to write to (required)")
	return cmd
}

func doOutputs(cmd *cobra.Command, path, dir string) error {
	ctx := cmd.Context()
	if dir == "" {
		return usage(fmt.Errorf("--dir is required"))
	}
	file, err := config.ReadTestFile(path)
	if err != nil {
		return usage(err)
	}
	cfg, err := config.Load(ctx, file.Path(file.Config), file.Set)
	if err != nil {
		return usage(err)
	}
	opts := runner.Options{Fixture: fixture.Options{IgnoreObservedTime: true}, Registry: registry()}
	var entries []upgrade.Entry
	for i, t := range file.Tests {
		e := upgrade.Entry{Name: t.Name}
		doc, in, err := runner.Output(ctx, cfg, file, t, opts, func(string) {})
		if err != nil {
			e.Error = err.Error()
			entries = append(entries, e)
			continue
		}
		e.RecordsIn = in
		e.Signal = string(doc.Signal)
		e.File = fmt.Sprintf("%03d.json", i+1)
		if err := os.WriteFile(filepath.Join(dir, e.File), doc.Pretty(), 0o644); err != nil {
			return usage(err)
		}
		entries = append(entries, e)
	}
	if err := upgrade.WriteManifest(dir, entries); err != nil {
		return usage(err)
	}
	return nil
}
