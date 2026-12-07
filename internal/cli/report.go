package cli

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/diff"
)

type reportFlags struct {
	out          string
	testFiles    []string
	pii          bool
	summary      bool
	summaryModel string
}

// reportForward are the flags report passes on to diff, as set (by the
// command line or the settings file); report shares their names and types.
var reportForward = []string{
	"fixtures", "base", "pipeline", "fail-on", "cost-per-gb", "volume-factor",
	"monthly-input", "exporter-cost", "collector-version",
}

func newReport() *cobra.Command {
	var f reportFlags
	cmd := &cobra.Command{
		Use:   "report --base <git-ref> [--test-file <otelsight.yaml>]... [-o report.md]",
		Short: "Write the pull request report: the diff against the base, the test files and the PII scan",
		Long: "Report writes the Markdown that the GitHub Action and the GitLab template post: otelsight diff against the base\n" +
			"ref, then one section per test file (otelsight run), then the PII scan of the fixtures (otelsight lint), with the\n" +
			"footer last. Post it with otelsight comment. The diff flags are those of otelsight diff, settings file included.\n" +
			"Exit codes: 0 ok, 1 a --fail-on rule triggered, a test failed or the fixtures hold PII (the report is still\n" +
			"written), 2 usage error.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doReport(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringArray("config", nil, "head Collector config, repeatable, globs allowed: several (Helm values files, Operator CRs) share one report (default: the settings file's)")
	fl.String("fixtures", "", "glob of fixture files (default: the settings file's)")
	fl.String("base", "", "git ref of the base config, like the target branch's commit (required)")
	fl.StringSlice("pipeline", nil, "pipeline to compare, repeatable")
	fl.String("fail-on", "", "rules that make the report fail, like otelsight diff --fail-on")
	fl.Float64("cost-per-gb", 0, "price of one GB of OTLP output, enables the cost model")
	fl.Float64("volume-factor", 0, "how many times a month of production traffic is larger than the fixtures")
	fl.String("monthly-input", "", "OTLP the pipelines receive a month, like 50TB, or per signal")
	fl.StringArray("exporter-cost", nil, "price of one exporter, by ID or type: per GB, or by part (see diff --exporter-cost), repeatable")
	fl.String("collector-version", "", "the Collector release the config runs on: a note when otelsight's differs")
	fl.StringArrayVar(&f.testFiles, "test-file", nil, "test file to run and report, repeatable")
	fl.BoolVar(&f.pii, "pii-check", true, "scan the fixtures for personal or secret data")
	fl.String("redact-config", "", "redaction policy file whose rules the PII scan also applies")
	fl.BoolVar(&f.summary, "summary", false, "add a plain words summary of the diff written by Claude (needs ANTHROPIC_API_KEY; sends numbers and names, no record values)")
	fl.StringVar(&f.summaryModel, "summary-model", "", "Claude model for --summary (default: the newest the key can use)")
	fl.StringVarP(&f.out, "out", "o", "", "file to write (default: stdout)")
	return cmd
}

// reportFooter is the footer of a diff report, moved below the test results.
var reportFooter = regexp.MustCompile(`(?m)^<sub>.*This comment is updated on every push\.</sub>\n?`)

func doReport(cmd *cobra.Command, f reportFlags) error {
	fl := cmd.Flags()
	if base, _ := fl.GetString("base"); base == "" {
		return usage(errors.New("--base is required: the git ref the pull or merge request targets"))
	}
	// The sub-commands find the same settings file: pass an explicit one on.
	var common []string
	if s, _ := cmd.Flags().GetString("settings"); s != "" {
		common = append(common, "--settings", s)
	}
	failedAny := false
	var b strings.Builder

	configs, err := reportConfigs(cmd)
	if err != nil {
		return usage(err)
	}
	if len(configs) <= 1 {
		doc, failed := reportDiff(cmd, f, common, configs)
		b.WriteString(doc)
		failedAny = failed
	} else {
		// One marker and title, then a section per config.
		for i, c := range configs {
			doc, failed := reportDiff(cmd, f, common, []string{c})
			failedAny = failedAny || failed
			head, body := splitTitle(doc)
			if i == 0 {
				b.WriteString(head)
			}
			// Every section has the footer: keep the last, which the end moves down.
			if i < len(configs)-1 {
				body = reportFooter.ReplaceAllString(body, "")
			}
			fmt.Fprintf(&b, "\n#### `%s`\n\n%s\n", display(c), strings.TrimRight(body, "\n"))
		}
	}

	heading := false
	for _, file := range f.testFiles {
		file = strings.TrimSpace(file)
		if file == "" {
			continue
		}
		if !heading {
			b.WriteString("\n#### Tests\n")
			heading = true
		}
		text, rc := combined(cmd.Context(), append(append([]string{"run"}, common...), file))
		icon := ":white_check_mark:"
		if rc != ExitOK {
			icon = ":x:"
			failedAny = true
		}
		fmt.Fprintf(&b, "\n<details><summary>%s <b>%s</b>: %s</summary>\n\n%s\n</details>\n", icon, file, lastLine(text), diff.Fenced("text", text))
	}

	if f.pii {
		// The scan of the fixtures only: the settings file's config and lint
		// flags are for a full lint, not for this.
		args := append(append([]string{"lint", "--config=", "--no-pii=false", "--strict=false", "--format=text"}, common...),
			forwarded(cmd, "fixtures", "redact-config")...)
		text, rc := combined(cmd.Context(), args)
		switch rc {
		case ExitOK:
			b.WriteString("\n#### PII\n\n:white_check_mark: No personal or secret data found in the fixtures.\n")
		case ExitFailed:
			failedAny = true
			b.WriteString("\n#### PII\n\n> [!CAUTION]\n> The fixtures hold values that look like personal or secret data. Redact them with `otelsight capture`, " +
				"or use documentation values (example.com, 192.0.2.0/24) for test data.\n\n" + diff.Fenced("text", text))
		default:
			failedAny = true
			fmt.Fprintf(&b, "\n#### PII\n\n> [!WARNING]\n> The PII scan could not run (exit %d).\n\n%s", rc, diff.Fenced("text", text))
		}
	}

	doc := b.String()
	if footer := reportFooter.FindString(doc); footer != "" {
		doc = reportFooter.ReplaceAllString(doc, "")
		doc += "\n" + strings.TrimSuffix(footer, "\n") + "\n"
	}
	if f.out == "" {
		fmt.Fprint(cmd.OutOrStdout(), doc)
	} else if err := os.WriteFile(f.out, []byte(doc), 0o644); err != nil {
		return usage(err)
	}
	if failedAny {
		return failed()
	}
	return nil
}

// reportDiff runs otelsight diff as Markdown on configs (none: the
// settings file's), with the summary when asked, and reports whether it failed.
func reportDiff(cmd *cobra.Command, f reportFlags, common, configs []string) (string, bool) {
	stderr := cmd.ErrOrStderr()
	args := append([]string{"diff", "--format", "markdown"}, common...)
	args = append(args, forwarded(cmd, reportForward...)...)
	for _, c := range configs {
		args = append(args, "--config="+c)
	}
	// --summary reads the JSON of this same diff run, not a second one.
	var reportJSON string
	var summaryErr error
	if f.summary {
		dir, err := mkdirTemp("", "otelsight-report-")
		if err != nil {
			summaryErr = err
		} else {
			defer func() { _ = os.RemoveAll(dir) }()
			reportJSON = filepath.Join(dir, "diff.json")
			args = append(args, "--json-out", reportJSON)
		}
	}
	var out, errb bytes.Buffer
	code := Execute(cmd.Context(), args, &out, &errb)
	_, _ = stderr.Write(errb.Bytes())
	var doc string
	failed := code != ExitOK
	switch code {
	case ExitOK, ExitFailed:
		doc = out.String() // a failed run lists the triggered rules itself
	default:
		// Execute ends every error with a newline.
		doc = fmt.Sprintf("<!-- otelsight-diff -->\n### otelsight diff\n\notelsight diff failed (exit %d):\n\n%s", code, diff.Fenced("text", errb.String()))
	}
	if f.summary {
		err := summaryErr
		if err == nil {
			doc, err = withSummary(cmd.Context(), doc, reportJSON, f.summaryModel)
		}
		if err != nil {
			fmt.Fprintf(stderr, "otelsight: report: no summary: %v\n", err)
		}
	}
	return doc, failed
}

// reportConfigs expands --config: globs, then each file holding several
// Collector configs (Operator CRs, kube-stack collectors) into each of them.
func reportConfigs(cmd *cobra.Command) ([]string, error) {
	vals, _ := cmd.Flags().GetStringArray("config")
	var out []string
	for _, v := range vals {
		paths := []string{v}
		if strings.ContainsAny(v, "*?[") {
			matches, err := filepath.Glob(v)
			if err != nil {
				return nil, fmt.Errorf("config %q: %w", v, err)
			}
			if len(matches) == 0 {
				return nil, fmt.Errorf("config %q matches no file", v)
			}
			paths = matches
		}
		for _, p := range paths {
			out = append(out, config.Names(p)...)
		}
	}
	return out, nil
}

// splitTitle separates a diff report's marker and title lines from the rest.
func splitTitle(doc string) (head, body string) {
	n := strings.IndexByte(doc, '\n') + 1
	n += strings.IndexByte(doc[n:], '\n') + 1
	return doc[:n], strings.TrimPrefix(doc[n:], "\n")
}

// display is a config path as a reader knows it: relative to the working
// directory when it is under it.
func display(path string) string {
	if wd, err := getwd(); err == nil {
		if rel, err := filepath.Rel(wd, path); err == nil && !strings.HasPrefix(rel, "..") {
			return rel
		}
	}
	return path
}

// forwarded turns the flags of cmd that are set into arguments for a
// sub-command with the same flags.
func forwarded(cmd *cobra.Command, names ...string) []string {
	var out []string
	for _, n := range names {
		fl := cmd.Flags().Lookup(n)
		if !fl.Changed {
			continue
		}
		switch fl.Value.Type() {
		case "stringSlice":
			vals, _ := cmd.Flags().GetStringSlice(n)
			for _, v := range vals {
				out = append(out, "--"+n+"="+v)
			}
		case "stringArray":
			vals, _ := cmd.Flags().GetStringArray(n)
			for _, v := range vals {
				out = append(out, "--"+n+"="+v)
			}
		default:
			out = append(out, "--"+n+"="+fl.Value.String())
		}
	}
	return out
}

// combined runs otelsight with args and returns stdout and stderr together,
// without trailing newlines, and the exit code.
func combined(ctx context.Context, args []string) (string, int) {
	var buf bytes.Buffer
	code := Execute(ctx, args, &buf, &buf)
	return strings.TrimRight(buf.String(), "\n"), code
}

func lastLine(s string) string {
	return s[strings.LastIndex(s, "\n")+1:]
}
