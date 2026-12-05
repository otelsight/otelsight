package cli

import (
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/capture"
	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/human"
)

type captureFlags struct {
	input, output string
	samples       int
	dedup         bool
	window        time.Duration
	redaction     redactFlags
}

func newCapture() *cobra.Command {
	var f captureFlags
	cmd := &cobra.Command{
		Use:   "capture --input <file-exporter-output> -o <fixture>",
		Short: "Turn file exporter output into a clean, redacted fixture",
		Long: "Capture reads `file` exporter output (format: json; plain, gzip, zstd or with compression: zstd), keeps at most\n" +
			"--samples records spread evenly, drops duplicates with --dedup, redacts values and writes normalized OTLP JSON\n" +
			"lines (gzip or zstd when -o ends in .gz or .zst). It also writes <output>.volume.json, so diff estimates cost\n" +
			"from the measured volume; the window is --window or the span of the record timestamps.\n" +
			"Default redaction (unless --no-default-redact): values of keys like password, secret, token, authorization,\n" +
			"cookie or api_key; emails, bearer tokens and JWTs, card numbers (Luhn checked), URL query values, IPv4 and IPv6.\n" +
			"Hash rules are HMAC-SHA256 keyed by $OTELSIGHT_HASH_KEY.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doCapture(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.input, "input", "", "file exporter output, JSON lines (required)")
	fl.StringVarP(&f.output, "output", "o", "", "fixture file to write (required)")
	fl.IntVar(&f.samples, "samples", 0, "keep at most n records in total, spread evenly (0 keeps all)")
	fl.BoolVar(&f.dedup, "dedup", false, "drop records identical after ignoring timestamps and trace and span IDs")
	f.redaction.add(cmd)
	fl.DurationVar(&f.window, "window", 0, "how long the input took to produce, for a .volume.json and measured cost (0: from the first and last record timestamps)")
	return cmd
}

func doCapture(cmd *cobra.Command, f captureFlags) error {
	if f.input == "" || f.output == "" {
		return usage(fmt.Errorf("--input and -o are required"))
	}
	if f.samples < 0 {
		return usage(fmt.Errorf("--samples %d: must be 0 or more", f.samples))
	}
	opts, err := f.redaction.options(cmd.ErrOrStderr())
	if err != nil {
		return usage(err)
	}
	opts.Samples, opts.Dedup = f.samples, f.dedup
	in, err := fixture.ReadDoc(f.input)
	if err != nil {
		return usage(err)
	}
	received, _ := in.Data() // read from a fixture file, so it converts
	// Measure the input before capture: sampling and dedup keep fewer records
	// (in place), and the window is how long all of them took to produce.
	window, basis := f.window, "--window"
	if window <= 0 {
		window, basis = in.TimeSpan(), "the first and last record timestamps"
	}
	doc, s := capture.Run(in, opts)
	if err := os.WriteFile(f.output, fixture.Compress(f.output, doc.Lines()), 0o644); err != nil {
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
		if c.N > 0 {
			parts = append(parts, fmt.Sprintf("%s %d", c.Rule, c.N))
		}
	}
	if len(parts) > 0 {
		fmt.Fprintf(out, "redacted       %s\n", strings.Join(parts, ", "))
	}
	if s.Dropped > 0 {
		fmt.Fprintf(out, "dropped        %d attributes outside the allowlist\n", s.Dropped)
	}
	if window <= 0 {
		fmt.Fprintf(out, "volume         unknown: the records span no time (no or equal timestamps); pass --window to estimate cost\n")
	} else {
		v := fixture.Volume{
			Signal: doc.Signal, WindowSeconds: window.Seconds(), RecordsReceived: s.In, BytesReceived: received.ProtoSize(), RecordsKept: s.Kept,
			Source: "capture", RecordedAt: now().UTC().Format(time.DateOnly),
		}
		if err := fixture.WriteVolume(f.output, v); err != nil {
			return usage(err)
		}
		fmt.Fprintf(out, "volume         %s over %s (from %s): %s\n", human.Bytes(float64(v.BytesReceived)), window.Round(time.Millisecond), basis, f.output+fixture.VolumeSuffix)
	}
	fmt.Fprintf(out, "wrote %s (%s)\n", f.output, doc.Signal)
	fmt.Fprintf(out, "next: otelsight diff --base main --config <collector.yaml> --fixtures %s\n", f.output)
	return nil
}
