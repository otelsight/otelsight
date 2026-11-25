package cli

import (
	"fmt"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/paulojmdias/pipetest/internal/capture"
	"github.com/paulojmdias/pipetest/internal/fixture"
)

type captureFlags struct {
	input, output    string
	samples          int
	dedup, noDefault bool
	redact           []string
}

func newCapture() *cobra.Command {
	var f captureFlags
	cmd := &cobra.Command{
		Use:   "capture --input <file-exporter-output> -o <fixture>",
		Short: "Turn file exporter output into a clean, redacted fixture",
		Long: "Capture reads `file` exporter JSON lines, keeps at most --samples records spread evenly, drops duplicates\n" +
			"with --dedup, redacts values and writes normalized OTLP JSON lines.\n" +
			"Default redaction (unless --no-default-redact): emails, IPv4 addresses, bearer tokens and values of keys\n" +
			"matching (?i)(password|secret|token|authorization|cookie).",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doCapture(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.input, "input", "", "file exporter output, JSON lines (required)")
	fl.StringVarP(&f.output, "output", "o", "", "fixture file to write (required)")
	fl.IntVar(&f.samples, "samples", 0, "keep at most n records in total, spread evenly (0 keeps all)")
	fl.BoolVar(&f.dedup, "dedup", false, "drop records identical after ignoring timestamps and trace and span IDs")
	fl.StringArrayVar(&f.redact, "redact", nil, "redaction rule, repeatable: key:<attr-key>, hash:<attr-key> or regex:<pattern>")
	fl.BoolVar(&f.noDefault, "no-default-redact", false, "turn off the built-in redaction rules")
	return cmd
}

func doCapture(cmd *cobra.Command, f captureFlags) error {
	if f.input == "" || f.output == "" {
		return usage(fmt.Errorf("--input and -o are required"))
	}
	if f.samples < 0 {
		return usage(fmt.Errorf("--samples %d: must be 0 or more", f.samples))
	}
	var rules []capture.Rule
	for _, r := range f.redact {
		rule, err := capture.ParseRule(r)
		if err != nil {
			return usage(err)
		}
		rules = append(rules, rule)
	}
	if !f.noDefault {
		rules = append(rules, capture.DefaultRules()...)
	}
	in, err := fixture.ReadDoc(f.input)
	if err != nil {
		return usage(err)
	}
	doc, s := capture.Run(in, capture.Options{Samples: f.samples, Dedup: f.dedup, Rules: rules})
	if err := os.WriteFile(f.output, doc.Lines(), 0o644); err != nil {
		return usage(err)
	}
	out := cmd.OutOrStdout()
	fmt.Fprintf(out, "records in     %d\n", s.In)
	if f.dedup {
		fmt.Fprintf(out, "duplicates     %d dropped\n", s.Deduped)
	}
	fmt.Fprintf(out, "records kept   %d\n", s.Kept)
	var parts []string
	for _, c := range s.Redacted {
		parts = append(parts, fmt.Sprintf("%s %d", c.Rule, c.N))
	}
	if len(parts) > 0 {
		fmt.Fprintf(out, "redacted       %s\n", strings.Join(parts, ", "))
	}
	fmt.Fprintf(out, "wrote %s (%s)\n", f.output, doc.Signal)
	return nil
}
