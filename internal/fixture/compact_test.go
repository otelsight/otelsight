package fixture

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/pcommon"
)

func compactJSON(t *testing.T, y string) string {
	t.Helper()
	d, err := ParseCompact([]byte(y))
	if err != nil {
		t.Fatal(err)
	}
	return string(d.JSON())
}

func TestCompactLogs(t *testing.T) {
	y := `
resource: {service.name: checkout}
scope: {name: lib, version: "1.0", attributes: {team: shop}}
logs:
  - body: hi
    severity: info
    severity_text: Information
    attributes: {a: 1, b: [x, 2.5], c: {d: true}, t: 2025-01-01T00:00:00Z, n: null}
  - body: {k: v}
    resource: {pod: p1}
    trace_id: 0102030405060708090a0b0c0d0e0f10
    severity_number: 17
    time: 2025-06-01T00:00:00.5Z
  - span_id: 0102030405060708
`
	got := compactJSON(t, y)
	for _, s := range []string{
		`"scope":{"name":"lib","version":"1.0","attributes":[{"key":"team"`,
		`"timeUnixNano":"1735689600000000000","severityNumber":9,"severityText":"Information"`,
		`{"key":"t","value":{"stringValue":"2025-01-01T00:00:00Z"}}`,
		`{"key":"n","value":{}}`,
		`{"key":"pod","value":{"stringValue":"p1"}},{"key":"service.name"`,
		`"severityNumber":17`,
		`"traceId":"0102030405060708090a0b0c0d0e0f10"`,
		`"spanId":"0102030405060708"`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %s in\n%s", s, got)
		}
	}
	if got != compactJSON(t, y) {
		t.Error("not stable")
	}
	if n := strings.Count(got, `"resource":`); n != 2 {
		t.Errorf("resources = %d", n)
	}
}

func TestCompactSpans(t *testing.T) {
	got := compactJSON(t, `
spans:
  - name: GET /cart
    kind: server
    status: error
    status_message: boom
    duration: 35ms
    attributes: {http.route: /cart}
    events: [{name: retry, attributes: {n: 1}}]
    parent_span_id: 0102030405060708
  - name: SELECT
    kind: CLIENT
    start: 2025-01-01T00:00:10Z
    trace_id: 0102030405060708090a0b0c0d0e0f10
    span_id: 1112131415161718
    resource: {service.name: db}
`)
	for _, s := range []string{
		`"name":"GET /cart","kind":2`,
		`"parentSpanId":"0102030405060708"`,
		`"startTimeUnixNano":"1735689600000000000","endTimeUnixNano":"1735689600035000000"`,
		`"events":[{"timeUnixNano":"1735689600000000000","name":"retry"`,
		`"status":{"message":"boom","code":2}`,
		`"startTimeUnixNano":"1735689610000000000","endTimeUnixNano":"1735689610001000000"`,
		`"spanId":"1112131415161718"`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %s in\n%s", s, got)
		}
	}
}

func TestCompactMetrics(t *testing.T) {
	got := compactJSON(t, `
resource: {service.name: api}
metrics:
  - name: up
    value: 1
    attributes: {job: api}
  - name: temp
    unit: Cel
    description: heat
    points: [{value: 21.5, time: 2025-01-01T00:01:00Z, start: 2025-01-01T00:00:30Z}]
  - name: requests
    type: sum
    temporality: delta
    monotonic: false
    value: 3
    points: [{value: 4}]
  - name: latency
    type: histogram
    points: [{count: 3, sum: 0.6, bounds: [0.1, 0.5], buckets: [1, 1, 1]}, {count: 0, bounds: [], buckets: [0]}]
  - name: other
    type: sum
    value: 1
    resource: {service.name: worker}
`)
	for _, s := range []string{
		`"name":"up","gauge":{"dataPoints":[{"attributes":[{"key":"job"`,
		`"asInt":"1"`,
		`"name":"temp","description":"heat","unit":"Cel"`,
		`"startTimeUnixNano":"1735689630000000000","timeUnixNano":"1735689660000000000","asDouble":21.5`,
		`"aggregationTemporality":1}`,
		`"asInt":"4"`,
		`"count":"3","sum":0.6,"bucketCounts":["1","1","1"],"explicitBounds":[0.1,0.5]`,
		`"aggregationTemporality":2,"isMonotonic":true`,
		`"stringValue":"worker"`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %s in\n%s", s, got)
		}
	}
}

func TestCompactErrors(t *testing.T) {
	for y, want := range map[string]string{
		`logs: [{bogus: 1}]`:                                         "field bogus not found",
		`resource: {a: 1}`:                                           "exactly one of logs, spans and metrics",
		"logs: [{body: x}]\nspans: [{name: x}]":                      "exactly one",
		`logs: [{severity: loud}]`:                                   `severity "loud"`,
		`logs: [{time: yesterday}]`:                                  `time "yesterday": want RFC 3339`,
		`logs: [{trace_id: zz}]`:                                     `id "zz": want 32 hex characters`,
		`logs: [{span_id: "01"}]`:                                    `id "01": want 16 hex characters`,
		`logs: [{body: .nan}]`:                                       "body: value NaN is not a finite number",
		`logs: [{attributes: {a: [.inf]}}]`:                          "attribute a: value +Inf",
		`logs: [{attributes: {a: {b: .inf}}}]`:                       "attribute a: attribute b",
		`logs: [{resource: {a: .inf}}]`:                              "logs[0]: resource: attribute a",
		"scope: {attributes: {a: .inf}}\nlogs: [{}]":                 "scope: attribute a",
		`spans: [{kind: sideways}]`:                                  `kind "sideways"`,
		`spans: [{status: meh}]`:                                     `status "meh"`,
		`spans: [{start: soon}]`:                                     `start "soon"`,
		`spans: [{duration: long}]`:                                  `duration "long"`,
		`spans: [{trace_id: x}]`:                                     "id \"x\"",
		`spans: [{span_id: x}]`:                                      "id \"x\"",
		`spans: [{parent_span_id: x}]`:                               "id \"x\"",
		`spans: [{events: [{attributes: {a: .inf}}]}]`:               "events[0]: attribute a",
		`spans: [{attributes: {a: .inf}}]`:                           "spans[0]: attribute a",
		`spans: [{resource: {a: .inf}}]`:                             "spans[0]: resource",
		"scope: {attributes: {a: .inf}}\nspans: [{}]":                "scope: attribute a",
		`metrics: [{name: m}]`:                                       "metrics[0] m: points[0]: value <nil>: want a number",
		`metrics: [{name: m, value: x}]`:                             "value x: want a number",
		`metrics: [{name: m, type: summary, value: 1}]`:              `type "summary"`,
		`metrics: [{name: m, temporality: up, value: 1}]`:            `temporality "up"`,
		`metrics: [{name: m, type: sum, value: x}]`:                  "want a number",
		`metrics: [{name: m, type: histogram}]`:                      "buckets must be one more than bounds (0 and 0)",
		`metrics: [{name: m, points: [{value: 1, time: x}]}]`:        `points[0]: time "x"`,
		`metrics: [{name: m, points: [{value: 1, start: x}]}]`:       `points[0]: start "x"`,
		`metrics: [{name: m, type: histogram, points: [{time: x}]}]`: `points[0]: time "x"`,
		`metrics: [{name: m, value: 1, attributes: {a: .inf}}]`:      "attribute a",
		`metrics: [{name: m, type: histogram, points: [{buckets: [1], attributes: {a: .inf}}]}]`: "attribute a",
		`metrics: [{name: m, value: 1, resource: {a: .inf}}]`:                                    "metrics[0]: resource",
		"scope: {attributes: {a: .inf}}\nmetrics: [{name: m, value: 1}]":                         "scope: attribute a",
	} {
		_, err := ParseCompact([]byte(y))
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: got %v, want %q", y, err, want)
		}
	}
	if err := put(pcommon.NewValueEmpty(), struct{}{}); err == nil || !strings.Contains(err.Error(), "not supported") {
		t.Errorf("put struct: %v", err)
	}
	if err := put(pcommon.NewValueEmpty(), math.Inf(-1)); err == nil {
		t.Error("put -Inf accepted")
	}
}

func TestReadFileCompact(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "f.yaml")
	if err := os.WriteFile(p, []byte("spans: [{name: GET}]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	ps, err := ReadFile(p)
	if err != nil || len(ps) != 1 || ps[0].Signal != Traces {
		t.Fatalf("ReadFile = %v, %v", ps, err)
	}
	if err := os.WriteFile(p, []byte("spans: [{kind: x}]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadFile(p); err == nil || !strings.Contains(err.Error(), "f.yaml: spans[0]") {
		t.Errorf("bad compact: %v", err)
	}
	if !IsCompact("a.yml") || IsCompact("a.json") {
		t.Error("IsCompact")
	}
}

// A metric's attributes go on every point; a point's own win.
func TestCompactMetricAttributes(t *testing.T) {
	got := compactJSON(t, `
metrics:
  - name: requests
    type: sum
    attributes: {job: api, route: /}
    points: [{value: 1}, {value: 2, attributes: {route: /checkout}}]
  - name: latency
    type: histogram
    attributes: {job: api}
    points: [{count: 1, bounds: [], buckets: [1]}]
`)
	for _, s := range []string{
		`{"attributes":[{"key":"job","value":{"stringValue":"api"}},{"key":"route","value":{"stringValue":"/"}}]`,
		`{"attributes":[{"key":"job","value":{"stringValue":"api"}},{"key":"route","value":{"stringValue":"/checkout"}}]`,
		`"name":"latency","histogram":{"dataPoints":[{"attributes":[{"key":"job","value":{"stringValue":"api"}}]`,
	} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %s in\n%s", s, got)
		}
	}
}

// Resources that differ only in a value's type are different resources.
func TestCompactResourceTypes(t *testing.T) {
	got := compactJSON(t, `
logs:
  - {body: a, resource: {n: 1}}
  - {body: b, resource: {n: 1.0}}
  - {body: c, resource: {n: "1"}}
  - {body: d, resource: {n: 1}}
  - {body: e, resource: {l: [1]}}
  - {body: f, resource: {l: [1.0]}}
`)
	if n := strings.Count(got, `"resource":`); n != 5 {
		t.Errorf("resources = %d, want 5:\n%s", n, got)
	}
	for _, s := range []string{`"intValue":"1"`, `"doubleValue":1`, `"stringValue":"1"`} {
		if !strings.Contains(got, s) {
			t.Errorf("missing %s in\n%s", s, got)
		}
	}
	if !strings.Contains(got, `"stringValue":"a"}},{"timeUnixNano":"1735689603000000000","body":{"stringValue":"d"}`) {
		t.Errorf("a and d do not share their resource:\n%s", got)
	}
}

// A span whose parent is another span of the fixture is in that span's trace.
func TestCompactSpanParents(t *testing.T) {
	d, err := ParseCompact([]byte(`
spans:
  - {name: root, span_id: 0102030405060708}
  - {name: child, span_id: 1112131415161718, parent_span_id: 0102030405060708}
  - {name: grandchild, parent_span_id: 1112131415161718}
  - {name: outside, parent_span_id: 2122232425262728}
  - {name: own, trace_id: 0102030405060708090a0b0c0d0e0f10, parent_span_id: 0102030405060708}
  - {name: a, span_id: 3132333435363738, parent_span_id: 4142434445464748}
  - {name: b, span_id: 4142434445464748, parent_span_id: 3132333435363738}
`))
	if err != nil {
		t.Fatal(err)
	}
	trace := map[string]pcommon.TraceID{}
	spans := d.Traces.ResourceSpans().At(0).ScopeSpans().At(0).Spans()
	for i := range spans.Len() {
		trace[spans.At(i).Name()] = spans.At(i).TraceID()
	}
	if trace["child"] != trace["root"] || trace["grandchild"] != trace["root"] {
		t.Errorf("not one trace: %v", trace)
	}
	if trace["outside"] == trace["root"] || trace["a"] == trace["b"] {
		t.Errorf("unrelated spans share a trace: %v", trace)
	}
	if trace["own"].String() != "0102030405060708090a0b0c0d0e0f10" {
		t.Errorf("explicit trace_id: %v", trace["own"])
	}
}
