package cli

import (
	"encoding/json"
	"encoding/xml"
	"fmt"
	"io"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/runner"
	"github.com/otelsight/otelsight/internal/snapshot"
	"github.com/otelsight/otelsight/internal/version"
)

type runFlags struct {
	update             bool
	run                string
	format             string
	verbose            bool
	ignoreObservedTime bool
}

func newRun() *cobra.Command {
	var f runFlags
	cmd := &cobra.Command{
		Use:   "run [otelsight.yaml]",
		Short: "Run the tests of a test file",
		Long:  "Run feeds each test's fixture through its pipeline and checks expect and snapshot.\nExit codes: 0 all tests pass, 1 a test failed, 2 usage, config or setup error.",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			path := config.DefaultTestFile
			if len(args) == 1 {
				path = args[0]
			}
			return doRun(cmd, path, f)
		},
	}
	cmd.Flags().BoolVar(&f.update, "update", false, "rewrite golden files with the current output")
	cmd.Flags().StringVar(&f.run, "run", "", "run only tests whose name matches this regular expression")
	cmd.Flags().StringVar(&f.format, "format", "text", "output format: text, json or junit")
	cmd.Flags().BoolVarP(&f.verbose, "verbose", "v", false, "show full snapshot diffs")
	cmd.Flags().BoolVar(&f.ignoreObservedTime, "ignore-observed-time", true, "drop log records' observed timestamps before comparing")
	return cmd
}

func doRun(cmd *cobra.Command, path string, f runFlags) error {
	if f.format != "text" && f.format != "json" && f.format != "junit" {
		return usage(fmt.Errorf("--format %q: want text, json or junit", f.format))
	}
	opts := runner.Options{
		Update:   f.update,
		Fixture:  fixture.Options{IgnoreObservedTime: f.ignoreObservedTime},
		Registry: registry(),
		Note:     func(s string) { fmt.Fprintln(cmd.ErrOrStderr(), "info:", s) },
	}
	if f.run != "" {
		re, err := regexp.Compile(f.run)
		if err != nil {
			return usage(fmt.Errorf("--run: %w", err))
		}
		opts.Filter = re
	}
	file, err := config.ReadTestFile(path)
	if err != nil {
		return usage(err)
	}
	if _, err = driftNote(cmd, file.CollectorVersion, file.Dir); err != nil {
		return usage(err)
	}
	results, err := runner.Run(cmd.Context(), file, opts)
	if err != nil {
		return usage(err)
	}
	if len(results) == 0 {
		return usage(fmt.Errorf("no test matches --run %q", f.run))
	}
	out := cmd.OutOrStdout()
	switch f.format {
	case "json":
		writeJSON(out, results)
	case "junit":
		writeJUnit(out, results)
	default:
		writeText(out, results, f.verbose)
	}
	code := ExitOK
	for k := range results {
		r := &results[k]
		switch {
		case r.Status == runner.Error:
			code = ExitUsage
		case r.Status == runner.Fail && code == ExitOK:
			code = ExitFailed
		}
	}
	if code != ExitOK {
		return &exitError{code: code}
	}
	return nil
}

func ms(d time.Duration) string { return fmt.Sprintf("%dms", d.Milliseconds()) }

func indent(s, pad string) string {
	lines := strings.Split(strings.TrimSuffix(s, "\n"), "\n")
	return pad + strings.Join(lines, "\n"+pad) + "\n"
}

func writeText(w io.Writer, results []runner.Result, verbose bool) {
	counts := map[runner.Status]int{}
	for i := range results {
		r := &results[i]
		counts[r.Status]++
		fmt.Fprintf(w, "%-5s %s (%s)\n", strings.ToUpper(string(r.Status)), r.Name, ms(r.Duration))
		if r.Err != nil {
			fmt.Fprint(w, indent(r.Err.Error(), "      "))
			continue
		}
		for _, fl := range r.Failures {
			if fl.Condition != "" {
				fmt.Fprintf(w, "      %s: %s\n", fl.Kind, fl.Condition)
			} else {
				fmt.Fprintf(w, "      %s:\n", fl.Kind)
			}
			fmt.Fprintf(w, "        %s\n", fl.Message)
			for _, ex := range fl.Examples {
				fmt.Fprintf(w, "        %s\n", ex)
			}
		}
		if s := r.Snapshot; s != nil {
			switch {
			case s.Updated:
				fmt.Fprintf(w, "      wrote %s\n", s.Path)
			case s.Missing:
				fmt.Fprintf(w, "      snapshot %s is missing: run `otelsight run --update` to create it\n", s.Path)
			case s.Diff != "":
				fmt.Fprintf(w, "      snapshot %s differs from the output:\n", s.Path)
				d := s.Diff
				if !verbose {
					d = snapshot.Trim(d, snapshot.MaxDiffLines)
				}
				fmt.Fprint(w, indent(d, "        "))
			}
		}
	}
	fmt.Fprintf(w, "\n%d passed, %d failed, %d errors\n", counts[runner.Pass], counts[runner.Fail], counts[runner.Error])
}

type jsonResult struct {
	Name       string        `json:"name"`
	Pipeline   string        `json:"pipeline"`
	Status     runner.Status `json:"status"`
	DurationMS int64         `json:"duration_ms"`
	Failures   any           `json:"failures,omitempty"`
	Snapshot   *jsonSnapshot `json:"snapshot,omitempty"`
	Error      string        `json:"error,omitempty"`
	Records    int           `json:"records"`
}

type jsonSnapshot struct {
	Path    string `json:"path"`
	Updated bool   `json:"updated,omitempty"`
	Missing bool   `json:"missing,omitempty"`
	Diff    string `json:"diff,omitempty"`
}

func writeJSON(w io.Writer, results []runner.Result) {
	out := struct {
		Tests   []jsonResult   `json:"tests"`
		Summary map[string]int `json:"summary"`
	}{Summary: map[string]int{"pass": 0, "fail": 0, "error": 0}}
	for i := range results {
		r := &results[i]
		jr := jsonResult{Name: r.Name, Pipeline: r.Pipeline, Status: r.Status, DurationMS: r.Duration.Milliseconds()}
		if len(r.Failures) > 0 {
			jr.Failures = r.Failures
		}
		if r.Err != nil {
			jr.Error = r.Err.Error()
		} else {
			jr.Records = len(r.Output.Records())
		}
		if s := r.Snapshot; s != nil {
			jr.Snapshot = &jsonSnapshot{Path: s.Path, Updated: s.Updated, Missing: s.Missing, Diff: s.Diff}
		}
		out.Tests = append(out.Tests, jr)
		out.Summary[string(r.Status)]++
	}
	b, _ := json.MarshalIndent(out, "", "  ") // plain values only
	fmt.Fprintln(w, string(b))
}

type junitSuites struct {
	XMLName  xml.Name     `xml:"testsuites"`
	Name     string       `xml:"name,attr"`
	Tests    int          `xml:"tests,attr"`
	Failures int          `xml:"failures,attr"`
	Errors   int          `xml:"errors,attr"`
	Time     string       `xml:"time,attr"`
	Suites   []junitSuite `xml:"testsuite"`
}

type junitSuite struct {
	Name     string      `xml:"name,attr"`
	Tests    int         `xml:"tests,attr"`
	Failures int         `xml:"failures,attr"`
	Errors   int         `xml:"errors,attr"`
	Time     string      `xml:"time,attr"`
	Cases    []junitCase `xml:"testcase"`
}

type junitCase struct {
	Name      string        `xml:"name,attr"`
	Classname string        `xml:"classname,attr"`
	Time      string        `xml:"time,attr"`
	Failure   *junitProblem `xml:"failure,omitempty"`
	Error     *junitProblem `xml:"error,omitempty"`
}

type junitProblem struct {
	Message string `xml:"message,attr"`
	Text    string `xml:",chardata"`
}

func seconds(d time.Duration) string { return fmt.Sprintf("%.3f", d.Seconds()) }

func writeJUnit(w io.Writer, results []runner.Result) {
	suite := junitSuite{Name: "otelsight"}
	var total time.Duration
	for i := range results {
		r := &results[i]
		total += r.Duration
		c := junitCase{Name: r.Name, Classname: r.Pipeline, Time: seconds(r.Duration)}
		switch r.Status {
		case runner.Error:
			suite.Errors++
			c.Error = &junitProblem{Message: r.Err.Error(), Text: r.Err.Error()}
		case runner.Fail:
			suite.Failures++
			var sb strings.Builder
			writeText(&sb, []runner.Result{*r}, true)
			c.Failure = &junitProblem{Message: failureSummary(*r), Text: sb.String()}
		case runner.Pass: // a passing case carries no problem
		}
		suite.Tests++
		suite.Cases = append(suite.Cases, c)
	}
	suite.Time = seconds(total)
	doc := junitSuites{Name: "otelsight", Tests: suite.Tests, Failures: suite.Failures, Errors: suite.Errors, Time: suite.Time, Suites: []junitSuite{suite}}
	b, _ := xml.MarshalIndent(doc, "", "  ") // plain values only
	fmt.Fprintln(w, xml.Header+string(b))
}

func failureSummary(r runner.Result) string {
	var parts []string
	for _, f := range r.Failures {
		parts = append(parts, f.Kind+": "+f.Message)
	}
	if s := r.Snapshot; s != nil && !s.OK() {
		parts = append(parts, "snapshot "+s.Path+" differs or is missing")
	}
	return strings.Join(parts, "; ")
}

// driftNote prints a warning when target, a Collector release or a builder
// manifest path (relative to dir), differs from the release otelsight runs,
// and returns it (empty when there is none).
func driftNote(cmd *cobra.Command, target, dir string) (string, error) {
	if target == "" {
		return "", nil
	}
	v, err := version.Target(target, dir)
	if err != nil {
		return "", err
	}
	note := version.Drift(v)
	if note != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), "warning:", note)
	}
	return note, nil
}
