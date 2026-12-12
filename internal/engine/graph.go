package engine

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/jonboulle/clockwork"
	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/connector"
	"go.opentelemetry.io/collector/connector/connectortest"
	"go.opentelemetry.io/collector/consumer"
	"go.opentelemetry.io/collector/consumer/consumertest"
	"go.opentelemetry.io/collector/pipeline"
	"go.opentelemetry.io/collector/processor/processortest"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/fixture"
)

// Graph is the in-memory chain of one entry pipeline: its processors, any
// connectors it exports to and the pipelines behind them. Receivers are
// replaced by the fixture, exporters by one sink per pipeline.
type Graph struct {
	Entry  pipeline.ID
	Signal fixture.Signal
	// Notes are info lines, for example about passthrough processors.
	Notes []string
	// Simulated says, in a few words each, where the graph differs from a
	// running Collector: `memory_limiter passed through`, `spanmetrics on a
	// fake clock`. Reports show it so nobody reads a simulation as delivery.
	Simulated []string

	head       any
	sinks      map[pipeline.ID]*sink
	components []component.Component // creation order: downstream first
	volatile   fixture.Options
	// pipeVolatile is what a connector's volatile output needs masked, only
	// in the pipelines it feeds.
	pipeVolatile map[pipeline.ID]fixture.Options
	// flushAt maps a timed connector's last created instance, in components, to
	// its flusher: shutdown flushes it there, after everything upstream stopped.
	flushAt map[int]*flusher
}

type sink struct {
	signal  fixture.Signal
	logs    *consumertest.LogsSink
	traces  *consumertest.TracesSink
	metrics *consumertest.MetricsSink
}

func newSink(sig fixture.Signal) *sink {
	return &sink{signal: sig, logs: new(consumertest.LogsSink), traces: new(consumertest.TracesSink), metrics: new(consumertest.MetricsSink)}
}

func (s *sink) consumer() any {
	switch s.signal {
	case fixture.Logs:
		return s.logs
	case fixture.Traces:
		return s.traces
	default:
		return s.metrics
	}
}

func (s *sink) data() []fixture.Data {
	var out []fixture.Data
	for _, l := range s.logs.AllLogs() {
		out = append(out, fixture.Data{Signal: fixture.Logs, Logs: l})
	}
	for _, t := range s.traces.AllTraces() {
		out = append(out, fixture.Data{Signal: fixture.Traces, Traces: t})
	}
	for _, m := range s.metrics.AllMetrics() {
		out = append(out, fixture.Data{Signal: fixture.Metrics, Metrics: m})
	}
	return out
}

type connKey struct {
	id component.ID
	in fixture.Signal
}

type builder struct {
	ctx      context.Context
	cfg      *config.Collector
	reg      Registry
	g        *Graph
	heads    map[pipeline.ID]any
	building map[pipeline.ID]bool
	conns    map[connKey]any
	noted    map[component.ID]bool
}

// Build creates every component reachable from the entry pipeline. It does not start them.
func Build(ctx context.Context, cfg *config.Collector, entry string, reg Registry) (*Graph, error) {
	p, err := cfg.Pipeline(entry)
	if err != nil {
		return nil, err
	}
	sig, err := signalOf(p.ID)
	if err != nil {
		return nil, err
	}
	b := &builder{
		ctx: ctx, cfg: cfg, reg: reg,
		g:        &Graph{Entry: p.ID, Signal: sig, sinks: map[pipeline.ID]*sink{}},
		heads:    map[pipeline.ID]any{},
		building: map[pipeline.ID]bool{},
		conns:    map[connKey]any{},
		noted:    map[component.ID]bool{},
	}
	if b.g.head, err = b.head(p.ID, sig); err != nil {
		return nil, err
	}
	return b.g, nil
}

func signalOf(id pipeline.ID) (fixture.Signal, error) {
	switch id.Signal() {
	case pipeline.SignalLogs:
		return fixture.Logs, nil
	case pipeline.SignalTraces:
		return fixture.Traces, nil
	case pipeline.SignalMetrics:
		return fixture.Metrics, nil
	}
	return "", fmt.Errorf("pipeline %s: signal %s is not supported (logs, traces and metrics are)", id, id.Signal())
}

// head builds pipeline id, of signal sig, and returns the consumer its
// receivers would feed.
func (b *builder) head(id pipeline.ID, sig fixture.Signal) (any, error) {
	if h, ok := b.heads[id]; ok {
		return h, nil
	}
	if b.building[id] {
		return nil, fmt.Errorf("pipeline %s: connectors form a cycle", id)
	}
	b.building[id] = true
	p := b.cfg.Pipelines[id]
	s := newSink(sig)
	b.g.sinks[id] = s
	next := []any{s.consumer()}
	for _, exp := range p.Exporters {
		if _, ok := b.cfg.Connectors[exp]; !ok {
			continue // a real exporter: replaced by the sink
		}
		c, err := b.connector(exp, id, sig)
		if err != nil {
			return nil, err
		}
		next = append(next, c)
	}
	var cur any = &fanout{next: next}
	var err error
	for _, v := range slices.Backward(p.Processors) {
		if cur, err = b.processor(v, id, sig, cur); err != nil {
			return nil, err
		}
	}
	b.heads[id] = cur
	return cur, nil
}

func unmarshal(raw map[string]any, cfg component.Config) error {
	if err := confmap.NewFromStringMap(raw).Unmarshal(cfg); err != nil {
		return err
	}
	return confmap.Validate(cfg)
}

func (b *builder) processor(id component.ID, pid pipeline.ID, sig fixture.Signal, next any) (any, error) {
	raw, ok := b.cfg.Processors[id]
	if !ok {
		return nil, fmt.Errorf("pipeline %s: processor %q is not defined under processors", pid, id)
	}
	if why, isExternal := external[id.Type().String()]; isExternal {
		b.note(id, fmt.Sprintf("processor %s replaced by a passthrough in test mode: %s", id, why))
		b.g.Simulated = append(b.g.Simulated, id.String()+" passed through")
		return next, nil
	}
	f, ok := b.reg.Processors[id.Type()]
	if !ok {
		return nil, &UnsupportedError{Kind: "processor", ID: id}
	}
	cfg := f.CreateDefaultConfig()
	if err := unmarshal(raw, cfg); err != nil {
		return nil, fmt.Errorf("processor %s: %w", id, err)
	}
	if passthrough[id.Type().String()] {
		b.note(id, fmt.Sprintf("processor %s replaced by a passthrough in test mode: it changes timing, not content", id))
		b.g.Simulated = append(b.g.Simulated, id.String()+" passed through")
		return next, nil
	}
	if v, ok := volatile[id.Type().String()]; ok {
		b.g.volatile = merge(b.g.volatile, v)
	}
	set := processortest.NewNopSettings(id.Type())
	set.ID = id
	var c component.Component
	var err error
	switch sig {
	case fixture.Logs:
		c, err = f.CreateLogs(b.ctx, set, cfg, next.(consumer.Logs))
	case fixture.Traces:
		c, err = f.CreateTraces(b.ctx, set, cfg, next.(consumer.Traces))
	default:
		c, err = f.CreateMetrics(b.ctx, set, cfg, next.(consumer.Metrics))
	}
	if err != nil {
		return nil, fmt.Errorf("processor %s in pipeline %s: %w", id, pid, err)
	}
	b.g.components = append(b.g.components, c)
	return c, nil
}

// connector builds connector id as an exporter of a pipeline with signal in,
// with one instance per output signal, each routing to the pipelines that
// list the connector as a receiver.
func (b *builder) connector(id component.ID, pid pipeline.ID, in fixture.Signal) (any, error) {
	key := connKey{id: id, in: in}
	if c, ok := b.conns[key]; ok {
		return c, nil
	}
	f, ok := b.reg.Connectors[id.Type()]
	if !ok {
		return nil, &UnsupportedError{Kind: "connector", ID: id}
	}
	cfg := f.CreateDefaultConfig()
	if err := unmarshal(b.cfg.Connectors[id], cfg); err != nil {
		return nil, fmt.Errorf("connector %s: %w", id, err)
	}
	downstream := map[fixture.Signal]map[pipeline.ID]any{}
	var unsupported []fixture.Signal
	for _, name := range b.cfg.PipelineNames() {
		p, _ := b.cfg.Pipeline(name)
		if !slices.Contains(p.Receivers, id) {
			continue
		}
		out, err := signalOf(p.ID)
		if err != nil {
			return nil, err
		}
		// Like the Collector, skip a pipeline whose signal the connector
		// cannot reach from this one: it is fed from another signal.
		if !connects(f, in, out) {
			unsupported = append(unsupported, out)
			continue
		}
		h, err := b.head(p.ID, out)
		if err != nil {
			return nil, err
		}
		if downstream[out] == nil {
			downstream[out] = map[pipeline.ID]any{}
		}
		downstream[out][p.ID] = h
	}
	if len(downstream) == 0 && len(unsupported) > 0 {
		return nil, fmt.Errorf("connector %s from %s to %s: %w", id, in, unsupported[0], pipeline.ErrSignalNotSupported)
	}
	if len(downstream) == 0 {
		return nil, fmt.Errorf("connector %s is an exporter of pipeline %s but no pipeline lists it as a receiver", id, pid)
	}
	if v, ok := volatile[f.Type().String()]; ok {
		if b.g.pipeVolatile == nil {
			b.g.pipeVolatile = map[pipeline.ID]fixture.Options{}
		}
		for _, pipes := range downstream {
			for pid := range pipes {
				b.g.pipeVolatile[pid] = merge(b.g.pipeVolatile[pid], v)
			}
		}
		b.g.Simulated = append(b.g.Simulated, id.String()+" timestamps masked")
	}
	set := connectortest.NewNopSettings(id.Type())
	set.ID = id
	// The Collector names each instance with collector.instance.id; without
	// it some connectors (spanmetrics) fall back to a random UUID.
	set.Resource.Attributes().PutStr("collector.instance.id", InstanceID)
	ctx := b.ctx
	var fl *flusher
	if sched, ok := timed[id.Type().String()]; ok {
		fl = &flusher{id: id, clock: clockwork.NewFakeClockAt(FlushEpoch), schedule: sched(cfg), done: make(chan error, len(downstream))}
		b.g.Simulated = append(b.g.Simulated, id.String()+" on a fake clock")
		ctx = clockwork.AddToContext(ctx, fl.clock)
	}
	var next []any
	for _, out := range []fixture.Signal{fixture.Logs, fixture.Traces, fixture.Metrics} {
		pipes, ok := downstream[out]
		if !ok {
			continue
		}
		to := router(out, pipes)
		if fl != nil {
			to = &notifier{next: to, done: fl.done}
			fl.n++
		}
		c, err := createConnector(ctx, f, set, cfg, in, out, to)
		if err != nil {
			return nil, fmt.Errorf("connector %s from %s to %s: %w", id, in, out, err)
		}
		b.g.components = append(b.g.components, c)
		next = append(next, c)
	}
	if fl != nil {
		if b.g.flushAt == nil {
			b.g.flushAt = map[int]*flusher{}
		}
		b.g.flushAt[len(b.g.components)-1] = fl
	}
	var c any = &fanout{next: next}
	b.conns[key] = c
	return c, nil
}

func router(sig fixture.Signal, pipes map[pipeline.ID]any) any {
	switch sig {
	case fixture.Logs:
		m := map[pipeline.ID]consumer.Logs{}
		for id, h := range pipes {
			m[id] = h.(consumer.Logs)
		}
		return connector.NewLogsRouter(m)
	case fixture.Traces:
		m := map[pipeline.ID]consumer.Traces{}
		for id, h := range pipes {
			m[id] = h.(consumer.Traces)
		}
		return connector.NewTracesRouter(m)
	default:
		m := map[pipeline.ID]consumer.Metrics{}
		for id, h := range pipes {
			m[id] = h.(consumer.Metrics)
		}
		return connector.NewMetricsRouter(m)
	}
}

// connects reports whether connector factory f has a pair from signal in to
// signal out, by the same stability levels the Collector checks.
func connects(f connector.Factory, in, out fixture.Signal) bool {
	var l component.StabilityLevel
	switch in + "/" + out {
	case "logs/logs":
		l = f.LogsToLogsStability()
	case "logs/traces":
		l = f.LogsToTracesStability()
	case "logs/metrics":
		l = f.LogsToMetricsStability()
	case "traces/logs":
		l = f.TracesToLogsStability()
	case "traces/traces":
		l = f.TracesToTracesStability()
	case "traces/metrics":
		l = f.TracesToMetricsStability()
	case "metrics/logs":
		l = f.MetricsToLogsStability()
	case "metrics/traces":
		l = f.MetricsToTracesStability()
	default:
		l = f.MetricsToMetricsStability()
	}
	return l != component.StabilityLevelUndefined
}

func createConnector(ctx context.Context, f connector.Factory, set connector.Settings, cfg component.Config, in, out fixture.Signal, next any) (component.Component, error) {
	var c component.Component
	var err error
	switch in + "/" + out {
	case "logs/logs":
		c, err = f.CreateLogsToLogs(ctx, set, cfg, next.(consumer.Logs))
	case "logs/traces":
		c, err = f.CreateLogsToTraces(ctx, set, cfg, next.(consumer.Traces))
	case "logs/metrics":
		c, err = f.CreateLogsToMetrics(ctx, set, cfg, next.(consumer.Metrics))
	case "traces/logs":
		c, err = f.CreateTracesToLogs(ctx, set, cfg, next.(consumer.Logs))
	case "traces/traces":
		c, err = f.CreateTracesToTraces(ctx, set, cfg, next.(consumer.Traces))
	case "traces/metrics":
		c, err = f.CreateTracesToMetrics(ctx, set, cfg, next.(consumer.Metrics))
	case "metrics/logs":
		c, err = f.CreateMetricsToLogs(ctx, set, cfg, next.(consumer.Logs))
	case "metrics/traces":
		c, err = f.CreateMetricsToTraces(ctx, set, cfg, next.(consumer.Traces))
	default:
		c, err = f.CreateMetricsToMetrics(ctx, set, cfg, next.(consumer.Metrics))
	}
	return c, err
}

func merge(a, b fixture.Options) fixture.Options {
	a.IgnoreObservedTime = a.IgnoreObservedTime || b.IgnoreObservedTime
	a.ZeroRecordTimes = a.ZeroRecordTimes || b.ZeroRecordTimes
	a.MaskAttributes = append(append([]string(nil), a.MaskAttributes...), b.MaskAttributes...)
	return a
}

// Output is what reached the end of each pipeline of the graph, keyed by pipeline ID.
type Output map[string]fixture.Doc

// Run starts the components, feeds every batch in order, shuts down in
// reverse order and returns each pipeline's normalized output.
func (g *Graph) Run(ctx context.Context, in []fixture.Data, opts fixture.Options) (Output, error) {
	for i, d := range in {
		if d.Signal != g.Signal {
			return nil, fmt.Errorf("fixture object %d is %s but pipeline %s takes %s", i+1, d.Signal, g.Entry, g.Signal)
		}
	}
	host := componenttest.NewNopHost()
	for i, c := range g.components {
		if err := c.Start(ctx, host); err != nil {
			return nil, errors.Join(fmt.Errorf("start: %w", err), shutdown(ctx, g.components[:i]))
		}
	}
	var errs []error
	for i, d := range in {
		if err := consume(ctx, g.head, d); err != nil {
			errs = append(errs, fmt.Errorf("fixture object %d: %w", i+1, err))
		}
	}
	// Shut down upstream first, like the Collector. A timed connector flushes
	// just before its own shutdown: by then everything upstream has stopped and
	// delivered what it held (tail_sampling decides pending traces on shutdown),
	// and its flush still reaches downstream components that are running.
	for i, c := range slices.Backward(g.components) {
		if fl := g.flushAt[i]; fl != nil {
			if err := fl.flush(ctx); err != nil {
				errs = append(errs, err)
			}
		}
		if err := c.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("shutdown: %w", err))
		}
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	opts = merge(opts, g.volatile)
	out := Output{}
	for id, s := range g.sinks {
		out[id.String()] = fixture.FromData(s.signal, s.data()...).Normalize(merge(opts, g.pipeVolatile[id]))
	}
	return out, nil
}

// shutdown stops components in reverse creation order.
func shutdown(ctx context.Context, cs []component.Component) error {
	var errs []error
	for _, c := range slices.Backward(cs) {
		if err := c.Shutdown(ctx); err != nil {
			errs = append(errs, fmt.Errorf("shutdown: %w", err))
		}
	}
	return errors.Join(errs...)
}

func consume(ctx context.Context, c any, d fixture.Data) error {
	switch d.Signal {
	case fixture.Logs:
		return c.(consumer.Logs).ConsumeLogs(ctx, d.Logs)
	case fixture.Traces:
		return c.(consumer.Traces).ConsumeTraces(ctx, d.Traces)
	default:
		return c.(consumer.Metrics).ConsumeMetrics(ctx, d.Metrics)
	}
}

// note adds an info line once per component.
func (b *builder) note(id component.ID, s string) {
	if !b.noted[id] {
		b.noted[id] = true
		b.g.Notes = append(b.g.Notes, s)
	}
}
