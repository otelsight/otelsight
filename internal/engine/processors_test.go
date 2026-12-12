package engine

import (
	"slices"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/component"

	"github.com/otelsight/otelsight/internal/fixture"
)

// runCompact runs a compact YAML fixture through one pipeline and returns
// its output as compact JSON.
func runCompact(t *testing.T, cfg, entry, in string) (string, *Graph) {
	t.Helper()
	d, err := fixture.ParseCompact([]byte(in))
	if err != nil {
		t.Fatal(err)
	}
	g, err := Build(t.Context(), load(t, cfg), entry, Default())
	if err != nil {
		t.Fatal(err)
	}
	out, err := g.Run(t.Context(), []fixture.Data{d}, fixture.Options{})
	if err != nil {
		t.Fatal(err)
	}
	return string(out[entry].Compact()), g
}

func wantAll(t *testing.T, got string, want ...string) {
	t.Helper()
	for _, w := range want {
		if !strings.Contains(got, w) {
			t.Errorf("missing %s in\n%s", w, got)
		}
	}
}

func TestMetricsTransform(t *testing.T) {
	got, _ := runCompact(t, `
processors:
  metricstransform:
    transforms:
      - include: http.server.duration
        action: update
        new_name: http.server.request.duration
service: {pipelines: {metrics: {processors: [metricstransform]}}}
`, "metrics", "metrics: [{name: http.server.duration, value: 1.5}]\n")
	wantAll(t, got, `"name":"http.server.request.duration"`)
}

func TestDeltaToCumulative(t *testing.T) {
	got, _ := runCompact(t, `
processors: {delta_to_cumulative: {}}
service: {pipelines: {metrics: {processors: [delta_to_cumulative]}}}
`, "metrics", `
metrics:
  - name: requests
    type: sum
    temporality: delta
    points:
      - {value: 3, start: 2025-01-01T00:00:00Z, time: 2025-01-01T00:00:10Z}
      - {value: 4, start: 2025-01-01T00:00:10Z, time: 2025-01-01T00:00:20Z}
`)
	wantAll(t, got, `"aggregationTemporality":2`, `"asInt":"3"`, `"asInt":"7"`)
}

func TestInterval(t *testing.T) {
	got, _ := runCompact(t, `
processors: {interval: {interval: 1h}}
service: {pipelines: {metrics: {processors: [interval]}}}
`, "metrics", `
metrics:
  - name: requests
    type: sum
    points: [{value: 3, time: 2025-01-01T00:00:10Z}, {value: 7, time: 2025-01-01T00:00:20Z}]
`)
	// The cumulative series is aggregated to its last point, flushed on shutdown.
	wantAll(t, got, `"asInt":"7"`)
	if strings.Contains(got, `"asInt":"3"`) {
		t.Errorf("interval kept the older point:\n%s", got)
	}
}

func TestSpanProcessor(t *testing.T) {
	got, _ := runCompact(t, `
processors:
  span:
    name: {from_attributes: [http.request.method, http.route], separator: " "}
service: {pipelines: {traces: {processors: [span]}}}
`, "traces", "spans: [{name: x, attributes: {http.request.method: GET, http.route: /cart}}]\n")
	wantAll(t, got, `"name":"GET /cart"`)
}

func TestTailSampling(t *testing.T) {
	cfg := `
processors:
  tail_sampling:
    decision_wait: 30s
    policies:
      - {name: errors, type: status_code, status_code: {status_codes: [ERROR]}}
service: {pipelines: {traces: {processors: [tail_sampling]}}}
`
	in := `
spans:
  - {name: ok, trace_id: 0102030405060708090a0b0c0d0e0f10}
  - {name: failed, status: error, trace_id: 1112131415161718191a1b1c1d1e1f20}
  - {name: child, trace_id: 1112131415161718191a1b1c1d1e1f20}
`
	first, _ := runCompact(t, cfg, "traces", in)
	// Pending traces are decided on shutdown; the error trace is kept whole.
	wantAll(t, first, `"name":"failed"`, `"name":"child"`)
	if strings.Contains(first, `"name":"ok"`) {
		t.Errorf("tail_sampling kept the ok trace:\n%s", first)
	}
	for range 4 {
		if got, _ := runCompact(t, cfg, "traces", in); got != first {
			t.Fatalf("not stable:\n%s\n%s", got, first)
		}
	}
}

func TestK8sAttributesPassthrough(t *testing.T) {
	for _, typ := range []string{"k8s_attributes", "k8sattributes"} {
		got, g := runCompact(t, `
processors:
  `+typ+`: {passthrough: false, extract: {metadata: [k8s.pod.name]}}
service: {pipelines: {logs: {processors: [`+typ+`, `+typ+`]}}}
`, "logs", "resource: {k8s.pod.name: checkout-0}\nlogs: [{body: hi}]\n")
		wantAll(t, got, `"stringValue":"checkout-0"`, `"stringValue":"hi"`)
		if len(g.Notes) != 1 || !strings.Contains(g.Notes[0], "processor "+typ+" replaced by a passthrough in test mode: it reads the Kubernetes API") {
			t.Errorf("notes: %v", g.Notes)
		}
	}
}

func TestManifestExtras(t *testing.T) {
	defer func() { extraProcessors, extraConnectors = nil, nil }()
	f := fakeRegistry()
	for _, p := range f.Processors {
		extraProcessors = append(extraProcessors, p)
	}
	extraConnectors = append(extraConnectors, Default().Connectors[component.MustNewType("forward")])
	r := Default()
	for typ := range f.Processors {
		if _, ok := r.Processors[typ]; !ok {
			t.Errorf("extra processor %s not registered", typ)
		}
	}
	if _, ok := r.Connectors[component.MustNewType("forward")]; !ok {
		t.Error("extra connector not registered")
	}
}

func TestSignalToMetrics(t *testing.T) {
	for _, tc := range []struct{ typ, entry, conf, in string }{
		{
			"signal_to_metrics", "logs",
			"logs: [{name: log.errors, conditions: ['severity_number >= SEVERITY_NUMBER_ERROR'], attributes: [{key: db.system.name}], sum: {value: \"1\"}}]",
			"resource: {service.name: checkout}\nlogs: [{body: a, severity: ERROR, time: '2025-01-01T00:00:00Z', attributes: {db.system.name: postgresql}}, {body: b, severity: ERROR, time: '2025-01-01T00:00:01Z', attributes: {db.system.name: postgresql}}, {body: c, severity: INFO, time: '2025-01-01T00:00:02Z', attributes: {db.system.name: postgresql}}]\n",
		},
		{
			"signaltometrics", "traces",
			"spans: [{name: log.errors, conditions: ['status.code == STATUS_CODE_ERROR'], attributes: [{key: db.system.name}], sum: {value: \"1\"}}]",
			"resource: {service.name: checkout}\nspans: [{name: a, status: error, start: '2025-01-01T00:00:00Z', attributes: {db.system.name: postgresql}}, {name: b, status: error, start: '2025-01-01T00:00:01Z', attributes: {db.system.name: postgresql}}, {name: c, start: '2025-01-01T00:00:02Z', attributes: {db.system.name: postgresql}}]\n",
		},
	} {
		cfg := "connectors:\n  " + tc.typ + ": {" + tc.conf + "}\nservice:\n  pipelines:\n    " + tc.entry + ": {exporters: [" + tc.typ + "]}\n    metrics/errors: {receivers: [" + tc.typ + "]}\n"
		var first string
		for i := range 3 {
			d, err := fixture.ParseCompact([]byte(tc.in))
			if err != nil {
				t.Fatal(err)
			}
			g, err := Build(t.Context(), load(t, cfg), tc.entry, Default())
			if err != nil {
				t.Fatal(err)
			}
			if !slices.Contains(g.Simulated, tc.typ+" timestamps masked") {
				t.Errorf("%s: simulated %v", tc.typ, g.Simulated)
			}
			out, err := g.Run(t.Context(), []fixture.Data{d}, fixture.Options{})
			if err != nil {
				t.Fatal(err)
			}
			got := string(out["metrics/errors"].Compact())
			wantAll(t, got, `"name":"log.errors"`, `"asInt":"2"`)
			if strings.Contains(got, "TimeUnixNano") || strings.Contains(got, "timeUnixNano") {
				t.Errorf("%s: timestamps not masked: %s", tc.typ, got)
			}
			if src := string(out[tc.entry].Compact()); !strings.Contains(src, "1735689601") {
				t.Errorf("%s: source pipeline lost its timestamps: %s", tc.typ, src)
			}
			if i > 0 && got != first {
				t.Fatalf("%s: run %d differs", tc.typ, i+1)
			}
			first = got
		}
	}
}
