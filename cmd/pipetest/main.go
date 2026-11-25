// Command pipetest unit tests OpenTelemetry Collector pipeline configs.
package main

import (
	"context"
	"os"

	"github.com/paulojmdias/pipetest/internal/cli"
)

func main() {
	os.Exit(cli.Execute(context.Background(), os.Args[1:], os.Stdout, os.Stderr))
}
