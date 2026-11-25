// Package engine builds the processors and connectors of a Collector pipeline
// in memory, feeds fixtures through them and collects what comes out.
package engine

import (
	"fmt"
	"sort"

	"github.com/open-telemetry/opentelemetry-collector-contrib/connector/countconnector"
	"github.com/open-telemetry/opentelemetry-collector-contrib/connector/routingconnector"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/attributesprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/cumulativetodeltaprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/filterprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/groupbyattrsprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/logdedupprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/probabilisticsamplerprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/redactionprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/resourceprocessor"
	"github.com/open-telemetry/opentelemetry-collector-contrib/processor/transformprocessor"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/connector/forwardconnector"
	"go.opentelemetry.io/collector/processor"
	"go.opentelemetry.io/collector/processor/batchprocessor"
	"go.opentelemetry.io/collector/processor/memorylimiterprocessor"

	"github.com/paulojmdias/pipetest/internal/fixture"
)

// DocsURL is where the docs explain how to add a component to the registry.
const DocsURL = "https://github.com/paulojmdias/pipetest/blob/main/docs/adding-a-processor.md"

// Registry holds the component factories pipetest can build, fixed at compile time.
type Registry struct {
	Processors map[component.Type]processor.Factory
	Connectors map[component.Type]connector.Factory
}

// Default is the built-in registry.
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
		batchprocessor.NewFactory(),
		memorylimiterprocessor.NewFactory(),
	} {
		add(r.Processors, f)
	}
	for _, f := range []connector.Factory{
		countconnector.NewFactory(),
		routingconnector.NewFactory(),
		forwardconnector.NewFactory(),
	} {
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

// volatile lists, per component type, output fields derived from the wall
// clock, which normalization masks so that snapshots stay byte-stable.
var volatile = map[string]fixture.Options{
	"logdedup": {
		ZeroRecordTimes: true,
		MaskAttributes:  []string{"first_observed_timestamp", "last_observed_timestamp", "first_event_timestamp", "last_event_timestamp"},
	},
}

// UnsupportedError is returned for a component type missing from the registry.
type UnsupportedError struct {
	Kind string // processor or connector
	ID   component.ID
}

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf("%s %q (type %s) is not supported by pipetest; to add it, see %s", e.Kind, e.ID, e.ID.Type(), DocsURL)
}
