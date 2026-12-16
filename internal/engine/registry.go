// Package engine builds the processors and connectors of a Collector pipeline
// in memory, feeds fixtures through them and collects what comes out.
package engine

import (
	"fmt"
	"sort"
	"time"

	"github.com/open-telemetry/opentelemetry-collector-contrib/connector/countconnector"
	"github.com/open-telemetry/opentelemetry-collector-contrib/connector/routingconnector"
	"github.com/open-telemetry/opentelemetry-collector-contrib/connector/signaltometricsconnector"
	"github.com/open-telemetry/opentelemetry-collector-contrib/connector/spanmetricsconnector"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/attributesprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/cumulativetodeltaprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/deltatocumulativeprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/filterprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/groupbyattrsprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/intervalprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/logdedupprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/metricstransformprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/probabilisticsamplerprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/redactionprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/resourceprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/spanprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/tailsamplingprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/transformprocessor"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/connector/forwardconnector"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/batchprocessor"
	"go.opentelemetry.io/collector/processor/memorylimiterprocessor"

	"github.com/otelsight/otelsight/internal/fixture"
)

// DocsURL is where the docs explain how to add a component to the registry.
const DocsURL = "https://github.com/otelsight/otelsight/blob/main/docs/adding-a-processor.md"

// Registry holds the component factories otelsight can build, fixed at compile time.
type Registry struct {
	Processors map[component.Type]processor.Factory
	Connectors map[component.Type]connector.Factory
}

// Factories a `otelsight build` binary adds from a builder manifest, in a
// generated file of this package.
var (
	extraProcessors []processor.Factory
	extraConnectors []connector.Factory
)

// Default is the built-in registry, plus the components of the builder
// manifest the binary was built from.
func Default() Registry {
	r := Registry{Processors: map[component.Type]processor.Factory{}, Connectors: map[component.Type]connector.Factory{}}
	for _, f := range []processor.Factory{
		transformprocessor.NewFactory(),
		filterprocessor.NewFactory(),
		attributesprocessor.NewFactory(),
		resourceprocessor.NewFactory(),
		redactionprocessor.NewFactory(),
		probabilisticsamplerprocessor.NewFactory(),
		groupbyattrsprocessor.NewFactory(),
		logdedupprocessor.NewFactory(),
		cumulativetodeltaprocessor.NewFactory(),
		deltatocumulativeprocessor.NewFactory(),
		metricstransformprocessor.NewFactory(),
		intervalprocessor.NewFactory(),
		spanprocessor.NewFactory(),
		tailsamplingprocessor.NewFactory(),
		batchprocessor.NewFactory(),
		memorylimiterprocessor.NewFactory(),
	} {
		add(r.Processors, f)
	}
	for _, f := range extraProcessors {
		add(r.Processors, f)
	}
	for _, f := range []connector.Factory{
		countconnector.NewFactory(),
		routingconnector.NewFactory(),
		forwardconnector.NewFactory(),
		spanmetricsconnector.NewFactory(),
		signaltometricsconnector.NewFactory(),
	} {
		add(r.Connectors, f)
	}
	for _, f := range extraConnectors {
		add(r.Connectors, f)
	}
	return r
}

// add registers a factory under its type and its deprecated alias, if any.
func add[F interface{ Type() component.Type }](m map[component.Type]F, f F) {
	m[f.Type()] = f
	if a := alias(f); a.String() != "" {
		m[a] = f
	}
}

// alias is a factory's deprecated type alias (for example cumulativetodelta
// for cumulative_to_delta), or the zero type.
func alias(f any) component.Type {
	if a, ok := f.(interface{ DeprecatedAlias() component.Type }); ok {
		return a.DeprecatedAlias()
	}
	return component.Type{}
}

// Names lists the registered processor and connector types, sorted.
func (r Registry) Names() (processors, connectors []string) {
	for t := range r.Processors {
		processors = append(processors, t.String())
	}
	for t := range r.Connectors {
		connectors = append(connectors, t.String())
	}
	sort.Strings(processors)
	sort.Strings(connectors)
	return processors, connectors
}

// passthrough processors change timing, not content: in test mode their
// config is validated, then they are replaced by a passthrough.
var passthrough = map[string]bool{"batch": true, "memory_limiter": true}

// external processors enrich data from outside it, which a test cannot
// reproduce. They are passthroughs without a factory (so their config is
// not validated, and their dependencies stay out of the binary): the
// fixture carries what they would add.
var external = map[string]string{
	"k8s_attributes": "it reads the Kubernetes API; put the k8s.* attributes it adds in the fixture",
	"k8sattributes":  "it reads the Kubernetes API; put the k8s.* attributes it adds in the fixture",
}

// volatile lists, per component type, output fields derived from the wall
// clock, which normalization masks so that snapshots stay byte-stable.
var volatile = map[string]fixture.Options{
	"logdedup": {
		ZeroRecordTimes: true,
		MaskAttributes:  []string{"first_observed_timestamp", "last_observed_timestamp", "first_event_timestamp", "last_event_timestamp"},
	},
	// It stamps every data point with the time the batch was aggregated.
	"signal_to_metrics": {ZeroRecordTimes: true},
}

// InstanceID is the collector.instance.id components see, fixed so that
// outputs that carry it stay byte-stable.
const InstanceID = "otelsight"

// FlushEpoch is where the fake clock of a timed component starts, so the
// timestamps it writes are the same on every run.
var FlushEpoch = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

// schedule is how a timed component flushes: every interval, and how many
// ticks a test needs to see its output.
type schedule struct {
	interval time.Duration
	flushes  int
}

// timed lists component types that only emit on a ticker. Their factories
// take the clock from the create context (clockwork.FromContext), so
// otelsight gives them a fake clock and fires the flushes itself after the
// fixture: no waits, stable timestamps.
var timed = map[string]func(component.Config) schedule{
	// With cumulative temporality a new series is first exported as a zero
	// start point and its counts arrive on the next flush, as in the
	// Collector; delta exports counts on the first flush.
	"spanmetrics": func(c component.Config) schedule {
		cfg := c.(*spanmetricsconnector.Config)
		s := schedule{interval: cfg.MetricsFlushInterval, flushes: 1}
		if cfg.AggregationTemporality != "AGGREGATION_TEMPORALITY_DELTA" {
			s.flushes = 2
		}
		return s
	},
}

// UnsupportedError is returned for a component type missing from the registry.
type UnsupportedError struct {
	Kind string // processor or connector
	ID   component.ID
}

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf("%s %q (type %s) is not supported by otelsight; to add it, see %s", e.Kind, e.ID, e.ID.Type(), DocsURL)
}
