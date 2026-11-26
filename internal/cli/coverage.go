package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/paulojmdias/pipetest/internal/config"
	"github.com/paulojmdias/pipetest/internal/fixture"
	"github.com/paulojmdias/pipetest/internal/lint"
)

type coverageFlags struct {
	config, fixtures, format string
	pipelines, sets          []string
	strict                   bool
}

func newCoverage() *cobra.Command {
	var f coverageFlags
	cmd := &cobra.Command{
		Use:   "coverage --config <collector.yaml> --fixtures <glob>",
		Short: "Show what the fixtures exercise: records through each processor, matches per condition and route",
		Long: "Coverage runs the fixtures through each pipeline and shows, per processor, the records that reach it and leave it\n" +
			"and how many records each filter and transform condition matches, then the records each connector route gets.\n" +
			"Conditions that match nothing and routes that get nothing are listed as gaps: record more traffic, or add a\n" +
			"compact fixture, until they are covered. Exit codes: 0 ok (1 with --strict and gaps), 2 usage or config error.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doCoverage(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.config, "config", "", "Collector config, Helm values or a manifest (required)")
	fl.StringVar(&f.fixtures, "fixtures", "", "glob of fixture files (required)")
	fl.StringSliceVar(&f.pipelines, "pipeline", nil, "pipeline to report, repeatable (default: every pipeline with fixtures)")
	fl.StringArrayVar(&f.sets, "set", nil, "override a config value, like otelcol --set, repeatable")
	fl.StringVar(&f.format, "format", "text", "output format: text or json")
	fl.BoolVar(&f.strict, "strict", false, "exit 1 when there are gaps")
	return cmd
}

func doCoverage(cmd *cobra.Command, f coverageFlags) error {
	switch {
	case f.config == "" || f.fixtures == "":
		return usage(errors.New("--config and --fixtures are required"))
	case f.format != "text" && f.format != "json":
		return usage(fmt.Errorf("--format %q: want text or json", f.format))
	}
	cfg, err := config.Load(cmd.Context(), f.config, f.sets)
	if err != nil {
		return usage(err)
	}
	source(cmd, cfg)
	fixtures, err := fixture.Glob(f.fixtures)
	if err != nil {
		return usage(err)
	}
	cov, err := lint.Covers(cmd.Context(), cfg, fixtures, lint.Options{Pipelines: f.pipelines, Registry: registry(), Fixture: fixture.Options{IgnoreObservedTime: true}})
	if err != nil {
		return usage(err)
	}
	out := cmd.OutOrStdout()
	if f.format == "json" {
		b, _ := json.MarshalIndent(cov, "", "  ") // plain values only
		fmt.Fprintln(out, string(b))
	} else {
		printCoverage(out, cov)
	}
	gaps := 0
	for _, c := range cov {
		gaps += len(c.Gaps)
	}
	if f.strict && gaps > 0 {
		return failed()
	}
	return nil
}

func printCoverage(w io.Writer, cov []lint.Coverage) {
	gaps := 0
	for i, c := range cov {
		if i > 0 {
			fmt.Fprintln(w)
		}
		fmt.Fprintf(w, "%s: %d records in, from %d fixtures\n", c.Pipeline, c.RecordsIn, c.Fixtures)
		for _, s := range c.Steps {
			fmt.Fprintf(w, "  %-28s %d -> %d%s\n", s.Component, s.In, s.Out, delta(s.In, s.Out))
			for _, cond := range s.Conditions {
				switch {
				case cond.Error != "":
					fmt.Fprintf(w, "    %s  not evaluated: %s\n", short(cond.Text), cond.Error)
				default:
					fmt.Fprintf(w, "    %s  matches %d of %d\n", short(cond.Text), cond.Matched, cond.Of)
				}
			}
		}
		for _, r := range c.Routes {
			fmt.Fprintf(w, "  -> %-25s %d records\n", r.Pipeline, r.Records)
		}
		for _, g := range c.Gaps {
			fmt.Fprintf(w, "  GAP %s\n", g)
		}
		gaps += len(c.Gaps)
	}
	switch {
	case len(cov) == 0:
		fmt.Fprintln(w, "no pipeline has fixtures of its signal")
	case gaps == 0:
		fmt.Fprintln(w, "\nevery condition and route is reached by the fixtures")
	default:
		fmt.Fprintf(w, "\n%d gaps: record more traffic, or add a compact fixture (docs/test-file.md), that reaches them\n", gaps)
	}
}

func delta(in, out int) string {
	if in == out {
		return ""
	}
	return fmt.Sprintf(" (%+d)", out-in)
}

// short keeps a condition on one line.
func short(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	if len(s) > 80 {
		s = s[:77] + "..."
	}
	return s
}
