package cli

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/paulojmdias/pipetest/internal/config"
	"github.com/paulojmdias/pipetest/internal/fixture"
	"github.com/paulojmdias/pipetest/internal/lint"
)

type lintFlags struct {
	config, fixtures, format string
	pipelines, sets          []string
	maxDistinct              int
	strict, noPII            bool
	redactConfig             string
}

func newLint() *cobra.Command {
	var f lintFlags
	cmd := &cobra.Command{
		Use:   "lint --fixtures <glob> [--config <path>]",
		Short: "Check a config against fixtures for conditions that never match and similar mistakes",
		Long: "Lint runs the fixtures through each pipeline and reports:\n" +
			"  unsupported-processor  a processor pipetest cannot build (error)\n" +
			"  ottl-never-matches     a filter or transform condition that matches no record reaching it\n" +
			"  ottl-always-matches    a filter condition that matches every record: it drops everything\n" +
			"  unknown-attribute      a condition reads an attribute no fixture has, with semconv rename hints\n" +
			"  high-cardinality       an output attribute with more than --max-distinct values\n" +
			"  fixture-processed      every fixture record already holds a value a processor writes: output, not input\n" +
			"  ottl-unparsed          a condition pipetest could not evaluate\n" +
			"  pii                    a fixture value the redaction rules would still redact (error; on by default)\n" +
			"Exit codes: 0 ok, 1 an error finding (or any finding with --strict), 2 usage or config error.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doLint(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.config, "config", "", "Collector config (without it, lint only scans the fixtures for PII)")
	fl.StringVar(&f.fixtures, "fixtures", "", "glob of fixture files (required)")
	fl.StringSliceVar(&f.pipelines, "pipeline", nil, "pipeline to lint, repeatable (default: every pipeline with fixtures)")
	fl.StringArrayVar(&f.sets, "set", nil, "override a config value, like otelcol --set, repeatable")
	fl.IntVar(&f.maxDistinct, "max-distinct", lint.DefaultMaxDistinct, "distinct values above which an output attribute is high cardinality")
	fl.BoolVar(&f.strict, "strict", false, "exit 1 on warnings too")
	fl.StringVar(&f.format, "format", "text", "output format: text or json")
	fl.BoolVar(&f.noPII, "no-pii", false, "skip the PII scan of the fixtures")
	fl.StringVar(&f.redactConfig, "redact-config", "", "redaction policy file whose rules the PII scan also applies")
	return cmd
}

func doLint(cmd *cobra.Command, f lintFlags) error {
	ctx := cmd.Context()
	switch {
	case f.fixtures == "":
		return usage(fmt.Errorf("--fixtures is required"))
	case f.config == "" && f.noPII:
		return usage(fmt.Errorf("nothing to check: pass --config, or drop --no-pii"))
	case f.format != "text" && f.format != "json":
		return usage(fmt.Errorf("--format %q: want text or json", f.format))
	}
	fixtures, err := fixture.Glob(f.fixtures)
	if err != nil {
		return usage(err)
	}
	var fs []lint.Finding
	if !f.noPII {
		r := redactFlags{config: f.redactConfig}
		o, err := r.options(io.Discard)
		if err != nil {
			return usage(err)
		}
		fs = lint.PII(fixtures, o.Rules)
	}
	if f.config != "" {
		cfg, err := config.Load(ctx, f.config, f.sets)
		if err != nil {
			return usage(err)
		}
		source(cmd, cfg)
		more, err := lint.Run(ctx, cfg, fixtures, lint.Options{
			Pipelines: f.pipelines, MaxDistinct: f.maxDistinct, Registry: registry(),
			Fixture: fixture.Options{IgnoreObservedTime: true},
		})
		if err != nil {
			return usage(err)
		}
		fs = append(fs, more...)
	}
	out := cmd.OutOrStdout()
	if f.format == "json" {
		if fs == nil {
			fs = []lint.Finding{}
		}
		b, _ := json.MarshalIndent(fs, "", "  ") // plain values only
		fmt.Fprintln(out, string(b))
	} else {
		for _, x := range fs {
			fmt.Fprintln(out, x)
		}
		fmt.Fprintf(out, "%d findings\n", len(fs))
	}
	if lint.Failed(fs, f.strict) {
		return failed()
	}
	return nil
}
