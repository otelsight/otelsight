package cli

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/capture"
	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/diff"
	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/human"
)

type diffFlags struct {
	config, base, baseConfig, fixtures, format, failOn string
	pipelines, sets, exporterCosts                     []string
	costPerGB, volumeFactor                            float64
	monthlyInput                                       string
	ignoreObservedTime                                 bool
	collectorVersion                                   string
	jsonOut                                            string // report's --summary reads the same run
}

func newDiff() *cobra.Command {
	var f diffFlags
	cmd := &cobra.Command{
		Use:   "diff --config <path> --fixtures <glob> (--base <git-ref> | --base-config <path>)",
		Short: "Show what a config change does to the output: telemetry lost, series and cardinality added",
		Long: "Diff runs every fixture through the base and the head config and reports, per pipeline (connector-fed ones\n" +
			"included), what to review first: records and error spans or logs lost, pipelines removed, metric series and\n" +
			"cardinality added, attribute keys removed; then bytes out, changed records and, with prices, the monthly cost.\n" +
			"Exit codes: 0 ok, 1 a --fail-on rule triggered, 2 usage or config error.\n\n--fail-on rules (comma-separated):\n" + diff.RuleHelp(),
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doDiff(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.config, "config", "", "head Collector config (required)")
	fl.StringSliceVar(&f.pipelines, "pipeline", nil, "pipeline to compare, repeatable (default: every logs, traces and metrics pipeline)")
	fl.StringVar(&f.fixtures, "fixtures", "", "glob of fixture files (required)")
	fl.StringVar(&f.base, "base", "", "git ref of the base config: `git show <ref>:<config>`")
	fl.StringVar(&f.baseConfig, "base-config", "", "path of the base config")
	fl.StringVar(&f.format, "format", "text", "output format: text, markdown or json")
	fl.StringVar(&f.failOn, "fail-on", "", "comma-separated rules that make diff exit 1, for example drop>30%,cost-up>$100,cardinality (see the list above)")
	fl.StringArrayVar(&f.sets, "set", nil, "override a config value in both configs, like otelcol --set, repeatable")
	fl.Float64Var(&f.costPerGB, "cost-per-gb", 0, "price of one GB of OTLP output, enables the cost model")
	fl.Float64Var(&f.volumeFactor, "volume-factor", 0, "how many times a month of production traffic is larger than the fixtures (0: the volume otelsight record measured for each fixture, else 1)")
	fl.StringArrayVar(&f.exporterCosts, "exporter-cost", nil, "price of one exporter, by ID or type: per GB, like awss3/archive=0.02, or by part, like awss3=storage:0.023,retention:90d,requests:0.005 (repeatable; others cost --cost-per-gb; see docs/diff.md)")
	fl.StringVar(&f.monthlyInput, "monthly-input", "", "OTLP the pipelines receive a month, like 50TB, or per signal, like logs=40TB,traces=8TB,metrics=2TB: the fixtures stand for that traffic (instead of --volume-factor)")
	fl.StringVar(&f.jsonOut, "json-out", "", "also write the report as JSON to this file")
	_ = fl.MarkHidden("json-out") // internal: otelsight report --summary
	fl.BoolVar(&f.ignoreObservedTime, "ignore-observed-time", true, "drop log records' observed timestamps before comparing")
	fl.StringVar(&f.collectorVersion, "collector-version", "", "the Collector release the config runs on, or its builder manifest: a note when otelsight's differs")
	return cmd
}

func doDiff(cmd *cobra.Command, f diffFlags) error {
	ctx := cmd.Context()
	switch {
	case f.config == "" || f.fixtures == "":
		return usage(fmt.Errorf("--config and --fixtures are required, or a settings file that sets them: otelsight init --config <collector.yaml> --ci github writes one"))
	case (f.base == "") == (f.baseConfig == ""):
		return usage(fmt.Errorf("pass exactly one of --base and --base-config"))
	case f.format != "text" && f.format != "markdown" && f.format != "json":
		return usage(fmt.Errorf("--format %q: want text, markdown or json", f.format))
	}
	for _, n := range []struct {
		flag string
		v    float64
	}{{"--cost-per-gb", f.costPerGB}, {"--volume-factor", f.volumeFactor}} {
		if !nonNegative(n.v) {
			return usage(fmt.Errorf("%s %v: want a finite, non-negative number", n.flag, n.v))
		}
	}
	rules, err := diff.ParseRules(f.failOn)
	if err != nil {
		return usage(err)
	}
	note, err := driftNote(cmd, f.collectorVersion, ".")
	if err != nil {
		return usage(err)
	}
	exporters, err := exporterPrices(f.exporterCosts)
	if err != nil {
		return usage(err)
	}
	var monthly float64
	var bySignal map[string]float64
	if f.monthlyInput != "" {
		if f.volumeFactor > 0 {
			return usage(errors.New("pass --monthly-input or --volume-factor, not both"))
		}
		if monthly, bySignal, err = monthlyInput(f.monthlyInput); err != nil {
			return usage(fmt.Errorf("--monthly-input: %w", err))
		}
	}
	basePath := f.baseConfig
	var base *config.Collector
	if f.base != "" {
		file, selector := config.Split(f.config)
		p, cleanup, baseErr := diff.BaseConfig(ctx, f.base, file)
		switch {
		case errors.Is(baseErr, diff.ErrNotInBase):
			fmt.Fprintf(cmd.ErrOrStderr(), "info: %s does not exist at %s: every pipeline is new\n", f.config, f.base)
			base = config.Empty()
		case baseErr != nil:
			return usage(fmt.Errorf("--base %s: %w", f.base, baseErr))
		default:
			defer cleanup()
			basePath = p
			if selector != "" {
				basePath += "#" + selector
			}
		}
	}
	if base == nil {
		if base, err = config.Load(ctx, basePath, f.sets); err != nil {
			return usage(fmt.Errorf("base: %w", err))
		}
	}
	head, err := config.Load(ctx, f.config, f.sets)
	if err != nil {
		return usage(fmt.Errorf("head: %w", err))
	}
	source(cmd, head)
	fixtures, err := fixture.Glob(f.fixtures)
	if err != nil {
		return usage(err)
	}
	rep, err := diff.Compare(ctx, base, head, fixtures, diff.Options{
		Pipelines: f.pipelines,
		Fixture:   fixture.Options{IgnoreObservedTime: f.ignoreObservedTime},
		Registry:  registry(),
		PII:       capture.DefaultRules(),
		Today:     now(),
		Cost:      diff.Cost{PerGB: f.costPerGB, VolumeFactor: f.volumeFactor, MonthlyInput: monthly, MonthlyInputBy: bySignal, Exporters: exporters},
	})
	if err != nil {
		return usage(err)
	}
	if note != "" {
		rep.Notes = append(rep.Notes, note)
	}
	return report(cmd, rep, f.format, rules, f.jsonOut)
}

// report prints a diff report and applies --fail-on rules; with jsonOut it
// also writes the JSON report there.
func report(cmd *cobra.Command, rep *diff.Report, format string, rules []diff.Rule, jsonOut string) error {
	failedRules := rep.Apply(rules)
	var js string
	if jsonOut != "" || format == "json" {
		var err error
		if js, err = rep.JSON(); err != nil {
			return usage(err)
		}
	}
	if jsonOut != "" {
		if err := os.WriteFile(jsonOut, []byte(js), 0o600); err != nil {
			return usage(err)
		}
	}
	out := cmd.OutOrStdout()
	switch format {
	case "markdown":
		fmt.Fprint(out, rep.Markdown())
	case "json":
		fmt.Fprint(out, js)
	default:
		fmt.Fprint(out, rep.Text())
	}
	if failedRules {
		fmt.Fprintln(cmd.ErrOrStderr(), "fail-on:\n  "+strings.Join(rep.Failed, "\n  "))
		return failed()
	}
	return nil
}

// monthlyInput parses --monthly-input: a size, or sizes per signal
// (logs=40TB,traces=8TB,metrics=2TB).
func monthlyInput(s string) (float64, map[string]float64, error) {
	if !strings.Contains(s, "=") {
		v, err := human.ParseBytes(s)
		return v, nil, err
	}
	by := map[string]float64{}
	for item := range strings.SplitSeq(s, ",") {
		sig, size, _ := strings.Cut(strings.TrimSpace(item), "=")
		sig = strings.TrimSpace(sig)
		if sig != "logs" && sig != "traces" && sig != "metrics" {
			return 0, nil, fmt.Errorf("signal %q: want logs, traces or metrics, like logs=40TB,traces=8TB", sig)
		}
		if _, dup := by[sig]; dup {
			return 0, nil, fmt.Errorf("signal %s is given twice", sig)
		}
		v, err := human.ParseBytes(size)
		if err != nil {
			return 0, nil, fmt.Errorf("%s: %w", sig, err)
		}
		by[sig] = v
	}
	return 0, by, nil
}
