package cli

import (
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/scaffold"
)

type fanoutFlags struct {
	config, endpoint, out string
	pipelines, sets       []string
	insecure              bool
}

func newFanout() *cobra.Command {
	var f fanoutFlags
	cmd := &cobra.Command{
		Use:   "fanout --config <collector.yaml>",
		Short: "Print the config overlay that sends what enters your processors to otelsight record",
		Long: "Fanout writes an overlay for your config: per signal, one pipeline with the receivers of your pipelines and no\n" +
			"processors, exporting to otelsight record. Load it next to the config (one more --config, or one more Helm -f) on one\n" +
			"replica while recording; your config itself is not edited. Exit codes: 0 ok, 2 usage or config error.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doFanout(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.config, "config", "", "Collector config, Helm values or a manifest (required)")
	fl.StringVar(&f.endpoint, "endpoint", "otelsight-record:4317", "OTLP gRPC address of otelsight record, as the Collector reaches it")
	fl.StringSliceVar(&f.pipelines, "pipeline", nil, "pipeline whose input to record, repeatable (default: every pipeline that takes data from a receiver)")
	fl.StringArrayVar(&f.sets, "set", nil, "override a config value, like otelcol --set, repeatable")
	fl.StringVarP(&f.out, "out", "o", "", "file to write (default: stdout)")
	fl.BoolVar(&f.insecure, "insecure", false, "send without TLS, for a recorder reached inside the cluster (the Kubernetes example serves plain gRPC)")
	return cmd
}

func doFanout(cmd *cobra.Command, f fanoutFlags) error {
	if f.config == "" {
		return usage(errors.New("--config is required"))
	}
	cfg, err := config.Load(cmd.Context(), f.config, f.sets)
	if err != nil {
		return usage(err)
	}
	source(cmd, cfg)
	b, err := scaffold.Fanout(cfg, f.config, f.endpoint, f.pipelines, f.insecure)
	if err != nil {
		return usage(err)
	}
	if f.out == "" {
		_, _ = cmd.OutOrStdout().Write(b)
		return nil
	}
	if err := os.WriteFile(f.out, b, 0o644); err != nil {
		return usage(err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "wrote %s: %s\n", f.out, scaffold.FanoutHint(cfg))
	return nil
}
