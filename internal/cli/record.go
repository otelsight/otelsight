package cli

import (
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/paulojmdias/pipetest/internal/capture"
	"github.com/paulojmdias/pipetest/internal/fixture"
	"github.com/paulojmdias/pipetest/internal/human"
	"github.com/paulojmdias/pipetest/internal/record"
)

// Seams for the record command: listeners and the clock.
var (
	listen = net.Listen
	now    = time.Now
)

type recordFlags struct {
	grpc, http, admin, outDir, prefix string
	maxRecords, samples               int
	duration, inactivity              time.Duration
	dedup, noDefault                  bool
	redact                            []string
	costPerGB                         float64
}

func newRecord() *cobra.Command {
	var f recordFlags
	cmd := &cobra.Command{
		Use:   "record --out-dir <dir> [--max-records n] [--duration d]",
		Short: "Receive real OTLP traffic and save it as fixtures with its measured volume",
		Long: "Record listens for OTLP on gRPC and HTTP, like a Collector receiver, until --max-records records arrived,\n" +
			"--duration passed, or it is interrupted. It writes one fixture per signal (<prefix>.<signal>.otlp.json, sampled,\n" +
			"deduplicated and redacted like capture) and, next to it, <fixture>.volume.json with the window, records and bytes\n" +
			"received. diff and the Action read that file to estimate monthly cost from real volume.\n\n" +
			"Point a Collector's otlp exporter (or an SDK) at it, for example from a second pipeline. Commit the fixtures and\n" +
			"volume files: CI reads them and never listens for live traffic, so its numbers do not change between runs.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doRecord(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.grpc, "grpc", "127.0.0.1:4317", `OTLP/gRPC listen address ("" turns it off)`)
	fl.StringVar(&f.http, "http", "127.0.0.1:4318", `OTLP/HTTP listen address ("" turns it off)`)
	fl.StringVar(&f.admin, "admin", "127.0.0.1:4320", `admin listen address: GET /health for readiness, POST /stop to end ("" turns it off)`)
	fl.IntVar(&f.maxRecords, "max-records", 10000, "stop after this many records (0: no limit)")
	fl.DurationVar(&f.duration, "duration", 5*time.Minute, "stop after this long (0: no limit)")
	fl.DurationVar(&f.inactivity, "inactivity-timeout", 0, "stop after this long without a request (0: no limit)")
	fl.StringVar(&f.outDir, "out-dir", "", "directory for the fixtures (required)")
	fl.StringVar(&f.prefix, "prefix", "recorded", "fixture file name prefix")
	fl.IntVar(&f.samples, "samples", 200, "keep at most n records per signal, spread evenly (0 keeps all)")
	fl.BoolVar(&f.dedup, "dedup", true, "drop records identical after ignoring timestamps and IDs")
	fl.StringArrayVar(&f.redact, "redact", nil, "redaction rule, repeatable, as in capture")
	fl.BoolVar(&f.noDefault, "no-default-redact", false, "turn off the built-in redaction rules")
	fl.Float64Var(&f.costPerGB, "cost-per-gb", 0, "price of one GB of OTLP, to print the monthly cost of the received traffic")
	return cmd
}

func doRecord(cmd *cobra.Command, f recordFlags) error {
	switch {
	case f.outDir == "":
		return usage(errors.New("--out-dir is required"))
	case f.grpc == "" && f.http == "":
		return usage(errors.New("--grpc and --http are both off"))
	case f.maxRecords <= 0 && f.duration <= 0 && f.inactivity <= 0:
		return usage(errors.New("set --max-records, --duration or --inactivity-timeout, or recording never stops"))
	case f.samples < 0:
		return usage(fmt.Errorf("--samples %d: must be 0 or more", f.samples))
	}
	rules, err := redactRules(f.redact, f.noDefault)
	if err != nil {
		return usage(err)
	}
	if err := os.MkdirAll(f.outDir, 0o755); err != nil {
		return usage(err)
	}
	var lns [3]net.Listener
	for i, addr := range []string{f.grpc, f.http, f.admin} {
		if addr == "" {
			continue
		}
		ln, err := listen("tcp", addr)
		if err != nil {
			for _, l := range lns {
				if l != nil {
					_ = l.Close()
				}
			}
			return usage(fmt.Errorf("listen %s: %w", addr, err))
		}
		lns[i] = ln
	}
	stderr := cmd.ErrOrStderr()
	for i, name := range []string{"OTLP/gRPC", "OTLP/HTTP", "admin (GET /health, POST /stop)"} {
		if lns[i] != nil {
			fmt.Fprintf(stderr, "info: %s on %s\n", name, lns[i].Addr())
		}
	}
	fmt.Fprintf(stderr, "info: stops after %s\n", stopText(f))

	ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	rec := record.Serve(ctx, record.Listeners{GRPC: lns[0], HTTP: lns[1], Admin: lns[2]},
		record.Options{MaxRecords: f.maxRecords, Duration: f.duration, Inactivity: f.inactivity, Now: now})
	if rec.Total() == 0 {
		return usage(fmt.Errorf("no telemetry arrived in %s", rec.Window.Round(time.Millisecond)))
	}
	out := cmd.OutOrStdout()
	for _, sig := range []fixture.Signal{fixture.Logs, fixture.Traces, fixture.Metrics} {
		if rec.Records[sig] == 0 {
			continue
		}
		doc, _ := fixture.NewDoc(sig, rec.Payloads[sig]...) // marshaled from pdata, so it decodes
		kept, _ := capture.Run(doc, capture.Options{Samples: f.samples, Dedup: f.dedup, Rules: rules})
		path := filepath.Join(f.outDir, fmt.Sprintf("%s.%s.otlp.json", f.prefix, sig))
		if err := os.WriteFile(path, kept.Lines(), 0o644); err != nil {
			return usage(err)
		}
		v := fixture.Volume{
			Signal: sig, WindowSeconds: rec.Window.Seconds(),
			RecordsReceived: rec.Records[sig], BytesReceived: rec.Bytes[sig], RecordsKept: len(kept.Records()),
		}
		if err := fixture.WriteVolume(path, v); err != nil {
			return usage(err)
		}
		fmt.Fprintf(out, "%-8s received %s records (%s) in %s, kept %s: %s\n", sig, human.Count(int64(v.RecordsReceived)), human.Bytes(float64(v.BytesReceived)),
			rec.Window.Round(time.Second), human.Count(int64(v.RecordsKept)), path)
		line := fmt.Sprintf("about %s a month of OTLP input", human.Bytes(v.MonthlyBytes()))
		if f.costPerGB > 0 {
			line += fmt.Sprintf(", $%.2f a month at $%.2f per GB", v.MonthlyBytes()/1e9*f.costPerGB, f.costPerGB)
		}
		fmt.Fprintf(out, "%-8s %s\n", "", line)
	}
	return nil
}

func stopText(f recordFlags) string {
	var parts []string
	if f.maxRecords > 0 {
		parts = append(parts, fmt.Sprintf("%d records", f.maxRecords))
	}
	if f.duration > 0 {
		parts = append(parts, f.duration.String())
	}
	if f.inactivity > 0 {
		parts = append(parts, f.inactivity.String()+" without a request")
	}
	return strings.Join(parts, " or ") + ", whichever comes first (Ctrl-C or POST /stop end it earlier)"
}

// redactRules builds the capture rules: the user's first, then the defaults.
func redactRules(redact []string, noDefault bool) ([]capture.Rule, error) {
	var rules []capture.Rule
	for _, r := range redact {
		rule, err := capture.ParseRule(r)
		if err != nil {
			return nil, err
		}
		rules = append(rules, rule)
	}
	if !noDefault {
		rules = append(rules, capture.DefaultRules()...)
	}
	return rules, nil
}
