package engine

import (
	"context"
	"errors"

	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

// fanout sends a copy of every batch to each consumer, so a consumer that
// mutates data never changes what the others see. It is the end of every
// pipeline: the pipeline's sink plus the connectors it exports to.
type fanout struct {
	next []any
}

func (f *fanout) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (f *fanout) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	var errs []error
	for _, n := range f.next {
		cp := plog.NewLogs()
		ld.CopyTo(cp)
		errs = append(errs, n.(consumer.Logs).ConsumeLogs(ctx, cp))
	}
	return errors.Join(errs...)
}

func (f *fanout) ConsumeTraces(ctx context.Context, td ptrace.Traces) error {
	var errs []error
	for _, n := range f.next {
		cp := ptrace.NewTraces()
		td.CopyTo(cp)
		errs = append(errs, n.(consumer.Traces).ConsumeTraces(ctx, cp))
	}
	return errors.Join(errs...)
}

func (f *fanout) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	var errs []error
	for _, n := range f.next {
		cp := pmetric.NewMetrics()
		md.CopyTo(cp)
		errs = append(errs, n.(consumer.Metrics).ConsumeMetrics(ctx, cp))
	}
	return errors.Join(errs...)
}
