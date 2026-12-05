package cli

import (
	"cmp"
	"errors"
	"fmt"
	"os"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/upgrade"
)

type buildFlags struct {
	manifest, to, out, source string
	keep                      bool
}

// chmod sets the output's mode (a seam: the error cannot be provoked as root).
var chmod = os.Chmod

func newBuild() *cobra.Command {
	var f buildFlags
	cmd := &cobra.Command{
		Use:   "build --manifest <builder-config.yaml> | --to <release>",
		Short: "Build otelsight for a custom Collector distribution or another Collector release",
		Long: "Build reads an OpenTelemetry Collector Builder manifest and compiles a otelsight binary with every Collector\n" +
			"module at the manifest's release and its processors and connectors registered, so tests run the components\n" +
			"your distribution runs, custom ones included. With --to it builds the standard components at that release\n" +
			"instead, for a config that runs on an older or newer Collector. It needs Go and network access to download modules.\n" +
			"Exit codes: 0 ok, 2 usage, manifest or build error.",
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error { return doBuild(cmd, f) },
	}
	fl := cmd.Flags()
	fl.StringVar(&f.manifest, "manifest", "", "builder manifest, as for ocb --config")
	fl.StringVar(&f.to, "to", "", "Collector release to build the standard components at, like v0.160.0 (instead of --manifest)")
	fl.StringVarP(&f.out, "out", "o", "", "binary to write (default: ./otelsight-<dist name or release>)")
	fl.StringVar(&f.source, "source", "", "otelsight source tree to build from (default: this release from the Go module cache)")
	fl.BoolVar(&f.keep, "keep", false, "keep the scratch directory and print its path")
	return cmd
}

func doBuild(cmd *cobra.Command, f buildFlags) error {
	if (f.manifest == "") == (f.to == "") {
		return usage(errors.New("pass --manifest <builder-config.yaml> or --to <release>"))
	}
	m := upgrade.Manifest{Release: f.to}
	source := "the standard components"
	if f.manifest != "" {
		b, err := os.ReadFile(f.manifest)
		if err != nil {
			return usage(err)
		}
		if m, err = upgrade.ParseManifest(b); err != nil {
			return usage(fmt.Errorf("%s: %w", f.manifest, err))
		}
		source = f.manifest
	}
	label := m.Name
	if label == "" {
		label = m.Release
	}
	out := f.out
	if out == "" {
		out = "otelsight-" + label
	}
	work, err := mkdirTemp("", "otelsight-build-")
	if err != nil {
		return usage(err)
	}
	stderr := cmd.ErrOrStderr()
	if f.keep {
		fmt.Fprintln(stderr, "info: scratch directory", work)
	} else {
		defer os.RemoveAll(work)
	}
	if f.manifest != "" {
		fmt.Fprintf(stderr, "info: building otelsight against Collector %s with %d processors and connectors from %s (%d receivers, exporters and extensions are replaced in tests)\n",
			m.Release, len(m.Components), source, m.Ignored)
	} else {
		fmt.Fprintf(stderr, "info: building otelsight against Collector %s with %s\n", m.Release, source)
	}
	bin, err := upgrade.Build(cmd.Context(), upgrade.Options{
		To: m.Release, Source: f.source, Work: work, Run: runCommand, Components: m.Components, Label: label,
	})
	if err != nil {
		return usage(err)
	}
	exe, err := os.ReadFile(bin)
	if err != nil {
		return usage(err)
	}
	if err := os.WriteFile(out, exe, 0o755); err != nil {
		return usage(err)
	}
	// WriteFile keeps an existing file's mode: an overwritten output must still run.
	if err := chmod(out, 0o755); err != nil {
		return usage(err)
	}
	fmt.Fprintf(cmd.OutOrStdout(), "wrote %s\nnext: %s run, and set collector_version: %s in the test file\n", out, out, cmp.Or(f.manifest, m.Release))
	return nil
}
