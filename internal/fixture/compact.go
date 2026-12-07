package fixture

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"
	"time"

	"go.opentelemetry.io/collector/pdata/pcommon"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.yaml.in/yaml/v4"
)

// CompactEpoch is where compact fixture timestamps start: record i is at
// CompactEpoch + i seconds unless it sets time.
var CompactEpoch = time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC)

// Compact is the readable YAML form of a fixture: one signal, a default
// resource and scope, and records with only the fields that matter. IDs
// and timestamps that are left out are derived, so the result is stable.
//
//	resource: { service.name: checkout, k8s.namespace.name: shop }
//	logs:
//	  - body: GET /healthz
//	    severity: INFO
//	    attributes: { url.path: /healthz, http.response.status_code: 200 }
type Compact struct {
	Resource map[string]any  `yaml:"resource"`
	Scope    *CompactScope   `yaml:"scope"`
	Logs     []CompactLog    `yaml:"logs"`
	Spans    []CompactSpan   `yaml:"spans"`
	Metrics  []CompactMetric `yaml:"metrics"`
}

// CompactScope is the instrumentation scope.
type CompactScope struct {
	Name       string         `yaml:"name"`
	Version    string         `yaml:"version"`
	Attributes map[string]any `yaml:"attributes"`
}

// CompactLog is one log record.
type CompactLog struct {
	Body           any            `yaml:"body"`
	Severity       string         `yaml:"severity"` // TRACE, DEBUG, INFO, WARN, ERROR, FATAL: sets severity_number
	SeverityNumber int32          `yaml:"severity_number"`
	SeverityText   string         `yaml:"severity_text"`
	Attributes     map[string]any `yaml:"attributes"`
	Time           string         `yaml:"time"` // RFC 3339
	TraceID        string         `yaml:"trace_id"`
	SpanID         string         `yaml:"span_id"`
	Resource       map[string]any `yaml:"resource"` // merged over the default resource
}

// CompactSpan is one span.
type CompactSpan struct {
	Name          string         `yaml:"name"`
	Kind          string         `yaml:"kind"`   // server, client, internal, producer, consumer
	Status        string         `yaml:"status"` // unset, ok, error
	StatusMessage string         `yaml:"status_message"`
	Start         string         `yaml:"start"`    // RFC 3339
	Duration      string         `yaml:"duration"` // a Go duration, default 1ms
	Attributes    map[string]any `yaml:"attributes"`
	Events        []CompactEvent `yaml:"events"`
	TraceID       string         `yaml:"trace_id"`
	SpanID        string         `yaml:"span_id"`
	ParentSpanID  string         `yaml:"parent_span_id"`
	Resource      map[string]any `yaml:"resource"`
}

// CompactEvent is a span event.
type CompactEvent struct {
	Name       string         `yaml:"name"`
	Attributes map[string]any `yaml:"attributes"`
}

// CompactMetric is one metric with its data points.
type CompactMetric struct {
	Name        string         `yaml:"name"`
	Type        string         `yaml:"type"` // gauge (default), sum, histogram
	Unit        string         `yaml:"unit"`
	Description string         `yaml:"description"`
	Temporality string         `yaml:"temporality"` // cumulative (default) or delta, for sum and histogram
	Monotonic   *bool          `yaml:"monotonic"`   // sum only, default true
	Value       any            `yaml:"value"`       // shorthand for one point
	Attributes  map[string]any `yaml:"attributes"`  // of every point
	Points      []CompactPoint `yaml:"points"`
	Resource    map[string]any `yaml:"resource"`
}

// CompactPoint is one data point.
type CompactPoint struct {
	Value      any            `yaml:"value"` // int or float, gauge and sum
	Attributes map[string]any `yaml:"attributes"`
	Time       string         `yaml:"time"`
	Start      string         `yaml:"start"`
	Count      uint64         `yaml:"count"` // histogram
	Sum        *float64       `yaml:"sum"`
	Bounds     []float64      `yaml:"bounds"`
	Buckets    []uint64       `yaml:"buckets"`
}

var severities = map[string]plog.SeverityNumber{
	"TRACE": plog.SeverityNumberTrace, "DEBUG": plog.SeverityNumberDebug, "INFO": plog.SeverityNumberInfo,
	"WARN": plog.SeverityNumberWarn, "ERROR": plog.SeverityNumberError, "FATAL": plog.SeverityNumberFatal,
}

var spanKinds = map[string]ptrace.SpanKind{
	"": ptrace.SpanKindUnspecified, "internal": ptrace.SpanKindInternal, "server": ptrace.SpanKindServer,
	"client": ptrace.SpanKindClient, "producer": ptrace.SpanKindProducer, "consumer": ptrace.SpanKindConsumer,
}

var statusCodes = map[string]ptrace.StatusCode{
	"": ptrace.StatusCodeUnset, "unset": ptrace.StatusCodeUnset, "ok": ptrace.StatusCodeOk, "error": ptrace.StatusCodeError,
}

// ParseCompact reads a compact YAML fixture. Unknown keys fail.
func ParseCompact(b []byte) (Data, error) {
	var c Compact
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&c); err != nil {
		return Data{}, fmt.Errorf("compact fixture: %w", err)
	}
	return c.Data()
}

func parseCompactPayloads(b []byte) ([]Payload, error) {
	d, err := ParseCompact(b)
	if err != nil {
		return nil, err
	}
	return []Payload{{Signal: d.Signal, JSON: d.JSON()}}, nil
}

// IsCompact reports whether a path names a compact YAML fixture.
func IsCompact(path string) bool {
	return hasSuffix(path, ".yaml") || hasSuffix(path, ".yml")
}

// Data builds the pdata of a compact fixture.
func (c Compact) Data() (Data, error) {
	n := 0
	for _, l := range []int{len(c.Logs), len(c.Spans), len(c.Metrics)} {
		if l > 0 {
			n++
		}
	}
	if n != 1 {
		return Data{}, errors.New("compact fixture: set exactly one of logs, spans and metrics")
	}
	b := &builder{c: c}
	switch {
	case len(c.Logs) > 0:
		return b.logs()
	case len(c.Spans) > 0:
		return b.spans()
	default:
		return b.metrics()
	}
}

type builder struct {
	c Compact
}

// resource merges a record's resource over the default one and returns its
// key: records with the same key share a resource, in first seen order.
func (b *builder) resource(over map[string]any) (map[string]any, string) {
	m := map[string]any{}
	maps.Copy(m, b.c.Resource)
	maps.Copy(m, over)
	return m, canonical(typed(m))
}

// typed tags each value with its Go type, so 1 and 1.0, an int and a double
// attribute, give different resource keys.
func typed(x any) any {
	switch t := x.(type) {
	case map[string]any:
		out := make(map[string]any, len(t))
		for k, v := range t {
			out[k] = typed(v)
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, v := range t {
			out[i] = typed(v)
		}
		return out
	}
	return fmt.Sprintf("%T:%v", x, x)
}

func (b *builder) scope(s pcommon.InstrumentationScope) error {
	if b.c.Scope == nil {
		return nil
	}
	s.SetName(b.c.Scope.Name)
	s.SetVersion(b.c.Scope.Version)
	return putAll(s.Attributes(), b.c.Scope.Attributes)
}

func at(i int, s, field string) (pcommon.Timestamp, error) {
	if s == "" {
		return pcommon.NewTimestampFromTime(CompactEpoch.Add(time.Duration(i) * time.Second)), nil
	}
	t, err := time.Parse(time.RFC3339Nano, s)
	if err != nil {
		return 0, fmt.Errorf("%s %q: want RFC 3339, like 2025-01-01T00:00:00Z", field, s)
	}
	return pcommon.NewTimestampFromTime(t), nil
}

// derived is a stable ID from a seed: the same fixture gives the same IDs.
func derived(seed string, n int) []byte {
	sum := sha256.Sum256([]byte("otelsight/" + seed))
	return sum[:n]
}

func traceID(s, seed string) (pcommon.TraceID, error) {
	var id pcommon.TraceID
	if s == "" {
		copy(id[:], derived(seed, 16))
		return id, nil
	}
	b, err := hexID(s, 16)
	copy(id[:], b)
	return id, err
}

func spanID(s, seed string) (pcommon.SpanID, error) {
	var id pcommon.SpanID
	if s == "" {
		copy(id[:], derived(seed, 8))
		return id, nil
	}
	b, err := hexID(s, 8)
	copy(id[:], b)
	return id, err
}

func hexID(s string, n int) ([]byte, error) {
	out, err := hex.DecodeString(s)
	if err != nil || len(out) != n {
		return nil, fmt.Errorf("id %q: want %d hex characters", s, 2*n)
	}
	return out, nil
}

func (b *builder) logs() (Data, error) {
	ld := plog.NewLogs()
	byRes := map[string]plog.ScopeLogs{}
	for i, l := range b.c.Logs {
		res, key := b.resource(l.Resource)
		sl, ok := byRes[key]
		if !ok {
			rl := ld.ResourceLogs().AppendEmpty()
			if err := putAll(rl.Resource().Attributes(), res); err != nil {
				return Data{}, fmt.Errorf("logs[%d]: resource: %w", i, err)
			}
			sl = rl.ScopeLogs().AppendEmpty()
			if err := b.scope(sl.Scope()); err != nil {
				return Data{}, fmt.Errorf("scope: %w", err)
			}
			byRes[key] = sl
		}
		if err := b.log(i, l, sl.LogRecords().AppendEmpty()); err != nil {
			return Data{}, fmt.Errorf("logs[%d]: %w", i, err)
		}
	}
	return Data{Signal: Logs, Logs: ld}, nil
}

func (*builder) log(i int, l CompactLog, lr plog.LogRecord) error {
	ts, err := at(i, l.Time, "time")
	if err != nil {
		return err
	}
	lr.SetTimestamp(ts)
	if l.Body != nil {
		if err := put(lr.Body(), l.Body); err != nil {
			return fmt.Errorf("body: %w", err)
		}
	}
	if l.Severity != "" {
		n, ok := severities[strings.ToUpper(l.Severity)]
		if !ok {
			return fmt.Errorf("severity %q: want TRACE, DEBUG, INFO, WARN, ERROR or FATAL", l.Severity)
		}
		lr.SetSeverityNumber(n)
	}
	if l.SeverityNumber != 0 {
		lr.SetSeverityNumber(plog.SeverityNumber(l.SeverityNumber))
	}
	lr.SetSeverityText(l.SeverityText)
	if l.TraceID != "" || l.SpanID != "" {
		tid, err := traceID(l.TraceID, fmt.Sprintf("log/%d", i))
		if err != nil {
			return err
		}
		sid, err := spanID(l.SpanID, fmt.Sprintf("log/%d", i))
		if err != nil {
			return err
		}
		lr.SetTraceID(tid)
		lr.SetSpanID(sid)
	}
	return putAll(lr.Attributes(), l.Attributes)
}

func (b *builder) spans() (Data, error) {
	td := ptrace.NewTraces()
	byRes := map[string]ptrace.ScopeSpans{}
	traces := spanTraces(b.c.Spans)
	for i := range b.c.Spans {
		s := &b.c.Spans[i]
		res, key := b.resource(s.Resource)
		ss, ok := byRes[key]
		if !ok {
			rs := td.ResourceSpans().AppendEmpty()
			if err := putAll(rs.Resource().Attributes(), res); err != nil {
				return Data{}, fmt.Errorf("spans[%d]: resource: %w", i, err)
			}
			ss = rs.ScopeSpans().AppendEmpty()
			if err := b.scope(ss.Scope()); err != nil {
				return Data{}, fmt.Errorf("scope: %w", err)
			}
			byRes[key] = ss
		}
		if err := span(i, *s, traces[i], ss.Spans().AppendEmpty()); err != nil {
			return Data{}, fmt.Errorf("spans[%d]: %w", i, err)
		}
	}
	return Data{Signal: Traces, Traces: td}, nil
}

// spanTraces gives each span without a trace_id the trace of its parent,
// when the parent is a span of the fixture, up the chain: a parent_span_id
// links spans into one trace. A span whose parents leave the fixture ends at
// the last one in it; a span in a cycle of parents keeps a trace of its own.
// Empty: the span's own.
func spanTraces(spans []CompactSpan) []string {
	byID := map[pcommon.SpanID]int{}
	for i := range spans {
		if id, err := spanID(spans[i].SpanID, fmt.Sprintf("span/%d", i)); err == nil {
			byID[id] = i
		}
	}
	parent := func(i int) (int, bool) {
		if spans[i].ParentSpanID == "" {
			return 0, false
		}
		pid, err := spanID(spans[i].ParentSpanID, "")
		p, ok := byID[pid]
		return p, err == nil && ok
	}
	out := make([]string, len(spans))
	for i := range spans {
		seen := map[int]bool{i: true}
		at, cycle := i, false
		for spans[at].TraceID == "" {
			p, ok := parent(at)
			if !ok {
				break
			}
			if seen[p] {
				cycle = true
				break
			}
			seen[p] = true
			at = p
		}
		switch {
		case at == i || cycle:
		case spans[at].TraceID != "":
			out[i] = spans[at].TraceID
		default:
			id, _ := traceID("", fmt.Sprintf("span/%d", at))
			out[i] = id.String()
		}
	}
	return out
}

func span(i int, s CompactSpan, inherited string, sp ptrace.Span) error {
	sp.SetName(s.Name)
	kind, ok := spanKinds[strings.ToLower(s.Kind)]
	if !ok {
		return fmt.Errorf("kind %q: want server, client, internal, producer or consumer", s.Kind)
	}
	sp.SetKind(kind)
	code, ok := statusCodes[strings.ToLower(s.Status)]
	if !ok {
		return fmt.Errorf("status %q: want unset, ok or error", s.Status)
	}
	sp.Status().SetCode(code)
	sp.Status().SetMessage(s.StatusMessage)
	start, err := at(i, s.Start, "start")
	if err != nil {
		return err
	}
	d := time.Millisecond
	if s.Duration != "" {
		if d, err = time.ParseDuration(s.Duration); err != nil {
			return fmt.Errorf("duration %q: want a Go duration, like 35ms", s.Duration)
		}
	}
	sp.SetStartTimestamp(start)
	sp.SetEndTimestamp(start + pcommon.Timestamp(d.Nanoseconds()))
	if s.TraceID == "" {
		s.TraceID = inherited
	}
	tid, err := traceID(s.TraceID, fmt.Sprintf("span/%d", i))
	if err != nil {
		return err
	}
	sid, err := spanID(s.SpanID, fmt.Sprintf("span/%d", i))
	if err != nil {
		return err
	}
	sp.SetTraceID(tid)
	sp.SetSpanID(sid)
	if s.ParentSpanID != "" {
		pid, err := spanID(s.ParentSpanID, "")
		if err != nil {
			return err
		}
		sp.SetParentSpanID(pid)
	}
	for j, e := range s.Events {
		ev := sp.Events().AppendEmpty()
		ev.SetName(e.Name)
		ev.SetTimestamp(start)
		if err := putAll(ev.Attributes(), e.Attributes); err != nil {
			return fmt.Errorf("events[%d]: %w", j, err)
		}
	}
	return putAll(sp.Attributes(), s.Attributes)
}

func (b *builder) metrics() (Data, error) {
	md := pmetric.NewMetrics()
	byRes := map[string]pmetric.ScopeMetrics{}
	for i := range b.c.Metrics {
		m := &b.c.Metrics[i]
		res, key := b.resource(m.Resource)
		sm, ok := byRes[key]
		if !ok {
			rm := md.ResourceMetrics().AppendEmpty()
			if err := putAll(rm.Resource().Attributes(), res); err != nil {
				return Data{}, fmt.Errorf("metrics[%d]: resource: %w", i, err)
			}
			sm = rm.ScopeMetrics().AppendEmpty()
			if err := b.scope(sm.Scope()); err != nil {
				return Data{}, fmt.Errorf("scope: %w", err)
			}
			byRes[key] = sm
		}
		if err := metric(*m, sm.Metrics().AppendEmpty()); err != nil {
			return Data{}, fmt.Errorf("metrics[%d] %s: %w", i, m.Name, err)
		}
	}
	return Data{Signal: Metrics, Metrics: md}, nil
}

func temporality(s string) (pmetric.AggregationTemporality, error) {
	switch strings.ToLower(s) {
	case "", "cumulative":
		return pmetric.AggregationTemporalityCumulative, nil
	case "delta":
		return pmetric.AggregationTemporalityDelta, nil
	}
	return 0, fmt.Errorf("temporality %q: want cumulative or delta", s)
}

func metric(c CompactMetric, m pmetric.Metric) error {
	m.SetName(c.Name)
	m.SetUnit(c.Unit)
	m.SetDescription(c.Description)
	points := slices.Clone(c.Points)
	if c.Value != nil || len(points) == 0 {
		points = append([]CompactPoint{{Value: c.Value}}, points...)
	}
	// The metric's attributes go on every point; a point's own win.
	if len(c.Attributes) > 0 {
		for i := range points {
			attrs := maps.Clone(c.Attributes)
			maps.Copy(attrs, points[i].Attributes)
			points[i].Attributes = attrs
		}
	}
	temp, err := temporality(c.Temporality)
	if err != nil {
		return err
	}
	switch strings.ToLower(c.Type) {
	case "", "gauge":
		dps := m.SetEmptyGauge().DataPoints()
		for i, p := range points {
			if err := number(i, p, dps.AppendEmpty()); err != nil {
				return err
			}
		}
	case "sum":
		s := m.SetEmptySum()
		s.SetAggregationTemporality(temp)
		s.SetIsMonotonic(c.Monotonic == nil || *c.Monotonic)
		for i, p := range points {
			if err := number(i, p, s.DataPoints().AppendEmpty()); err != nil {
				return err
			}
		}
	case "histogram":
		h := m.SetEmptyHistogram()
		h.SetAggregationTemporality(temp)
		for i, p := range points {
			if err := histogram(i, p, h.DataPoints().AppendEmpty()); err != nil {
				return err
			}
		}
	default:
		return fmt.Errorf("type %q: want gauge, sum or histogram", c.Type)
	}
	return nil
}

func times(i int, p CompactPoint) (pcommon.Timestamp, pcommon.Timestamp, error) {
	t, err := at(i, p.Time, "time")
	if err != nil {
		return 0, 0, err
	}
	s := pcommon.NewTimestampFromTime(CompactEpoch)
	if p.Start != "" {
		if s, err = at(i, p.Start, "start"); err != nil {
			return 0, 0, err
		}
	}
	return s, t, nil
}

func number(i int, p CompactPoint, dp pmetric.NumberDataPoint) error {
	s, t, err := times(i, p)
	if err != nil {
		return fmt.Errorf("points[%d]: %w", i, err)
	}
	dp.SetStartTimestamp(s)
	dp.SetTimestamp(t)
	switch v := p.Value.(type) {
	case int:
		dp.SetIntValue(int64(v))
	case float64:
		dp.SetDoubleValue(v)
	default:
		return fmt.Errorf("points[%d]: value %v: want a number", i, p.Value)
	}
	return putAll(dp.Attributes(), p.Attributes)
}

func histogram(i int, p CompactPoint, dp pmetric.HistogramDataPoint) error {
	s, t, err := times(i, p)
	if err != nil {
		return fmt.Errorf("points[%d]: %w", i, err)
	}
	if len(p.Buckets) != len(p.Bounds)+1 {
		return fmt.Errorf("points[%d]: buckets must be one more than bounds (%d and %d)", i, len(p.Buckets), len(p.Bounds))
	}
	dp.SetStartTimestamp(s)
	dp.SetTimestamp(t)
	dp.SetCount(p.Count)
	if p.Sum != nil {
		dp.SetSum(*p.Sum)
	}
	dp.ExplicitBounds().FromRaw(p.Bounds)
	dp.BucketCounts().FromRaw(p.Buckets)
	return putAll(dp.Attributes(), p.Attributes)
}

// putAll writes attributes in key order.
func putAll(m pcommon.Map, attrs map[string]any) error {
	keys := make([]string, 0, len(attrs))
	for k := range attrs {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		if err := put(m.PutEmpty(k), attrs[k]); err != nil {
			return fmt.Errorf("attribute %s: %w", k, err)
		}
	}
	return nil
}

// put writes a YAML value into an AnyValue.
func put(v pcommon.Value, x any) error {
	switch t := x.(type) {
	case string:
		v.SetStr(t)
	case int:
		v.SetInt(int64(t))
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return fmt.Errorf("value %v is not a finite number", t)
		}
		v.SetDouble(t)
	case bool:
		v.SetBool(t)
	case time.Time: // YAML reads an unquoted timestamp as a time
		v.SetStr(t.UTC().Format(time.RFC3339Nano))
	case []any:
		s := v.SetEmptySlice()
		for _, e := range t {
			if err := put(s.AppendEmpty(), e); err != nil {
				return err
			}
		}
	case map[string]any:
		return putAll(v.SetEmptyMap(), t)
	case nil:
	default:
		return fmt.Errorf("value %v of type %T is not supported", x, x)
	}
	return nil
}
