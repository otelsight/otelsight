// Package cli implements the otelsight commands.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/version"
)

// Exit codes.
const (
	ExitOK     = 0
	ExitFailed = 1 // tests failed, or a --fail-on rule triggered
	ExitUsage  = 2 // usage, config or setup errors
)

// exitError carries an exit code; a nil err means the message was already printed.
type exitError struct {
	code int
	err  error
}

func (e *exitError) Error() string {
	if e.err == nil {
		return fmt.Sprintf("exit %d", e.code)
	}
	return e.err.Error()
}

func failed() error { return &exitError{code: ExitFailed} }

func usage(err error) error { return &exitError{code: ExitUsage, err: err} }

// registry is the component registry the commands build with.
var registry = engine.Default

// Execute runs otelsight with args and returns the exit code.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	root := newRoot()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return ExitOK
	}
	if ee, ok := errors.AsType[*exitError](err); ok {
		if ee.err != nil {
			fmt.Fprintln(stderr, "error:", ee.err)
		}
		return ee.code
	}
	fmt.Fprintln(stderr, "error:", err) // cobra flag and argument errors
	return ExitUsage
}

func newRoot() *cobra.Command {
	root := &cobra.Command{
		Use:           "otelsight",
		Short:         "Test OpenTelemetry Collector pipelines before they reach production",
		Long:          "otelsight replays OTLP fixtures through the processors and connectors of your Collector pipelines and shows\nwhat a config change does to the output (otelsight diff), with assertions and snapshots (otelsight run).\nStart with: otelsight init --config <collector.yaml> --ci github",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, _ []string) error {
			explicit, _ := cmd.Flags().GetString("settings") // a persistent flag of root: always there
			path, err := findSettings(explicit)
			if err != nil {
				return usage(fmt.Errorf("settings: %w", err))
			}
			if path == "" {
				return nil
			}
			if err := applySettings(cmd, path); err != nil {
				return usage(err)
			}
			fmt.Fprintln(cmd.ErrOrStderr(), "info: settings from", path)
			return nil
		},
	}
	root.PersistentFlags().String("settings", "", "CLI settings file (default: the nearest "+SettingsFile+" up to the repository root, or $"+SettingsEnv+")")
	root.AddCommand(newInit(), newRun(), newBuild(), newFanout(), newCoverage(), newDiff(), newReport(), newComment(), newCapture(), newRecord(), newLint(), newUpgrade(), newOutputs(), newMCP(), newVersion())
	return root
}

func newVersion() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the otelsight and Collector versions",
		Args:  cobra.NoArgs,
		Run: func(cmd *cobra.Command, _ []string) {
			fmt.Fprint(cmd.OutOrStdout(), version.String())
		},
	}
}

// source prints where a config came from, when the file was not a
// Collector config itself (Helm values, Kubernetes manifests).
func source(cmd *cobra.Command, c *config.Collector) {
	if c.Source != "" {
		fmt.Fprintln(cmd.ErrOrStderr(), "info: config from", c.Source)
	}
}
