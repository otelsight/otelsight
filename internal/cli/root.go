// Package cli implements the pipetest commands.
package cli

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/spf13/cobra"

	"github.com/paulojmdias/pipetest/internal/config"
	"github.com/paulojmdias/pipetest/internal/engine"
	"github.com/paulojmdias/pipetest/internal/version"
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

// Execute runs pipetest with args and returns the exit code.
func Execute(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	root := newRoot()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.ExecuteContext(ctx)
	if err == nil {
		return ExitOK
	}
	var ee *exitError
	if errors.As(err, &ee) {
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
		Use:           "pipetest",
		Short:         "Unit test OpenTelemetry Collector pipeline configs",
		Long:          "pipetest replays OTLP JSON fixtures through the processors of a Collector pipeline and checks the output\nwith assertions, snapshots and diffs between two config versions.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newInit(), newRun(), newBuild(), newDiff(), newCapture(), newRecord(), newLint(), newUpgrade(), newOutputs(), newVersion())
	return root
}

func newVersion() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print the pipetest and Collector versions",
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
