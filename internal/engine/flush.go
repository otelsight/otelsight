package engine

import (
	"context"
	"fmt"
	"time"

	"github.com/jonboulle/clockwork"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

// flushTimeout bounds one flush: a component that does not export after its
// tick is an error, never a hang.
var flushTimeout = 10 * time.Second

// flusher drives one timed component: its fake clock and the signal that
// its export reached the next consumers.
type flusher struct {
	id       component.ID
	clock    *clockwork.FakeClock
	schedule schedule
	n        int        // connector instances (one per output signal), each exports once a tick
	done     chan error // one value per export: what the next consumers returned
}

// flush runs the schedule: for each flush, it waits until every instance's
// ticker is registered, advances the clock by one interval and waits for
// every instance to export.
func (f *flusher) flush(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, flushTimeout)
	defer cancel()
	for range f.schedule.flushes {
		if err := f.clock.BlockUntilContext(ctx, f.n); err != nil {
			return fmt.Errorf("connector %s: its ticker is not running: %w", f.id, err)
		}
		f.clock.Advance(f.schedule.interval)
		for i := 0; i < f.n; i++ {
			select {
			case err := <-f.done:
				// The component may drop this error (spanmetrics logs it): a
				// failing consumer after a flush is still a failed run.
				if err != nil {
					return fmt.Errorf("connector %s: its flush failed downstream: %w", f.id, err)
				}
			case <-ctx.Done():
				return fmt.Errorf("connector %s did not flush within %s", f.id, flushTimeout)
			}
		}
	}
	return nil
}

// notifier passes batches on, then reports the export and its error to its
// flusher.
type notifier struct {
	next any
	done chan error
}

func (n *notifier) signal(err error) error {
	select {
	case n.done <- err:
	default: // a later export than the one a flush waits for
	}
	return err
}

func (n *notifier) Capabilities() consumer.Capabilities {
	return consumer.Capabilities{MutatesData: false}
}

func (n *notifier) ConsumeLogs(ctx context.Context, ld plog.Logs) error {
	return n.signal(n.next.(consumer.Logs).ConsumeLogs(ctx, ld))
}

func (n *notifier) ConsumeTraces(ctx context.Context, td ptrace.Traces) error {
	return n.signal(n.next.(consumer.Traces).ConsumeTraces(ctx, td))
}

func (n *notifier) ConsumeMetrics(ctx context.Context, md pmetric.Metrics) error {
	return n.signal(n.next.(consumer.Metrics).ConsumeMetrics(ctx, md))
}
