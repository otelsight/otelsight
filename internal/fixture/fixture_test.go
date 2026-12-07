package fixture

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

const (
	logsLine    = `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"k8s.pod.name","value":{"stringValue":"p1"}}]},"scopeLogs":[{"scope":{"name":"s"},"logRecords":[{"timeUnixNano":"2","observedTimeUnixNano":"3","severityNumber":9,"body":{"stringValue":"b"},"attributes":[{"key":"z","value":{"stringValue":"1"}},{"key":"a","value":{"intValue":"5"}}]},{"timeUnixNano":"1","body":{"stringValue":"a"}}]}]}]}`
	tracesLine  = `{"resourceSpans":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeSpans":[{"scope":{"name":"s"},"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"GET","startTimeUnixNano":"1","endTimeUnixNano":"2"}]}]}]}`
	metricsLine = `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{"name":"s"},"metrics":[{"name":"m","sum":{"aggregationTemporality":2,"isMonotonic":true,"dataPoints":[{"asInt":"2","timeUnixNano":"2","attributes":[{"key":"k","value":{"stringValue":"b"}}]},{"asInt":"1","timeUnixNano":"1","attributes":[{"key":"k","value":{"stringValue":"a"}}]}]}},{"name":"g","gauge":{"dataPoints":[{"asDouble":1.5}]}}]}]}]}`
)

func TestDetect(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want Signal
		err  string
	}{
		{`{"resourceLogs":[]}`, Logs, ""},
		{`{"resourceSpans":[]}`, Traces, ""},
		{`{"resourceMetrics":[]}`, Metrics, ""},
		{`{"x":1}`, "", "not an OTLP JSON request"},
		{`{"resourceLogs":[],"resourceSpans":[]}`, "", "mixes signals"},
	} {
		var obj map[string]any
		if err := json.Unmarshal([]byte(tc.in), &obj); err != nil {
			t.Fatal(err)
		}
		got, err := Detect(obj)
		if got != tc.want || !errContains(err, tc.err) {
			t.Errorf("Detect(%s) = %q, %v; want %q, %q", tc.in, got, err, tc.want, tc.err)
		}
	}
}

func errContains(err error, want string) bool {
	if want == "" {
		return err == nil
	}
	return err != nil && strings.Contains(err.Error(), want)
}

func TestParse(t *testing.T) {
	pretty, _ := json.MarshalIndent(json.RawMessage(logsLine), "", "  ")
	for _, tc := range []struct {
		name, in string
		n        int
		err      string
	}{
		{"json lines", logsLine + "\n" + logsLine + "\n", 2, ""},
		{"pretty", string(pretty), 1, ""},
		{"bad json", "{", 0, "object 1"},
		{"not an object", "[1]", 0, "object 1"},
		{"not otlp", `{"a":1}`, 0, "not an OTLP"},
		{"mixed", logsLine + "\n" + tracesLine, 0, "object 2: signal traces differs"},
		{"empty", "  \n", 0, "no OTLP JSON objects"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ps, err := Parse([]byte(tc.in))
			if !errContains(err, tc.err) || len(ps) != tc.n {
				t.Fatalf("Parse = %d, %v; want %d, %q", len(ps), err, tc.n, tc.err)
			}
		})
	}
}

func TestReadFile(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadFile(filepath.Join(dir, "missing")); !errContains(err, "fixture:") {
		t.Errorf("missing file: %v", err)
	}
	bad := write(t, dir, "bad.json", "{")
	if _, err := ReadFile(bad); !errContains(err, "fixture "+bad) {
		t.Errorf("bad file: %v", err)
	}
	notOTLP := write(t, dir, "not-otlp.json", tracesLine+"\n"+`{"resourceSpans":[1]}`)
	if _, err := ReadFile(notOTLP); !errContains(err, "fixture "+notOTLP+": object 2: decode traces") {
		t.Errorf("JSON that is not OTLP: %v", err)
	}
	ok := write(t, dir, "ok.json", tracesLine)
	if ps, err := ReadFile(ok); err != nil || ps[0].Signal != Traces {
		t.Errorf("ok file: %v %v", ps, err)
	}
}

func write(tb testing.TB, dir, name, content string) string {
	tb.Helper()
	p := filepath.Join(dir, name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		tb.Fatal(err)
	}
	return p
}

func TestDecode(t *testing.T) {
	for _, tc := range []struct {
		sig   Signal
		in    string
		count int
	}{{Logs, logsLine, 2}, {Traces, tracesLine, 1}, {Metrics, metricsLine, 3}} {
		d, err := Decode(tc.sig, []byte(tc.in))
		if err != nil {
			t.Fatal(err)
		}
		if d.Count() != tc.count || d.ProtoSize() == 0 || len(d.JSON()) == 0 {
			t.Errorf("%s: count %d size %d", tc.sig, d.Count(), d.ProtoSize())
		}
	}
	if _, err := Decode("profiles", nil); !errContains(err, "unknown signal") {
		t.Errorf("unknown signal: %v", err)
	}
	if _, err := Decode(Logs, []byte(`{"resourceLogs":"x"}`)); !errContains(err, "decode logs") {
		t.Errorf("bad logs: %v", err)
	}
	if _, err := DecodeAll([]Payload{{Signal: Logs, JSON: []byte(logsLine)}, {Signal: Logs, JSON: []byte(`{"resourceLogs":"x"}`)}}); !errContains(err, "object 2") {
		t.Errorf("DecodeAll: %v", err)
	}
}

func TestNewDoc(t *testing.T) {
	if _, err := NewDoc("profiles"); !errContains(err, "unknown signal") {
		t.Errorf("unknown signal: %v", err)
	}
	if _, err := NewDoc(Logs, []byte("{")); !errContains(err, "object 1") {
		t.Errorf("bad json: %v", err)
	}
}

func mustDoc(t *testing.T, sig Signal, lines ...string) Doc {
	t.Helper()
	ps := make([][]byte, len(lines))
	for i, l := range lines {
		ps[i] = []byte(l)
	}
	d, err := NewDoc(sig, ps...)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestNormalizeMergesAndSorts(t *testing.T) {
	// The same resource twice, attributes in another order: one resource out.
	other := strings.Replace(logsLine, `{"key":"service.name","value":{"stringValue":"checkout"}},{"key":"k8s.pod.name","value":{"stringValue":"p1"}}`, `{"key":"k8s.pod.name","value":{"stringValue":"p1"}},{"key":"service.name","value":{"stringValue":"checkout"}}`, 1)
	d := mustDoc(t, Logs, logsLine, other).Normalize(Options{IgnoreObservedTime: true})
	rs := d.Root["resourceLogs"].([]any)
	if len(rs) != 1 {
		t.Fatalf("resources = %d, want 1", len(rs))
	}
	recs := d.Records()
	if len(recs) != 4 {
		t.Fatalf("records = %d", len(recs))
	}
	if recs[0].Item["timeUnixNano"] != "1" {
		t.Errorf("records not sorted: %v", recs[0].Item)
	}
	attrs := recs[len(recs)-1].Item["attributes"].([]any) // the record at time 2
	if attrs[0].(map[string]any)["key"] != "a" {
		t.Errorf("attributes not sorted: %v", attrs)
	}
	if _, ok := recs[len(recs)-1].Item["observedTimeUnixNano"]; ok {
		t.Error("observed time kept")
	}
	// Stable bytes, and the output decodes back to pdata.
	again := mustDoc(t, Logs, other, logsLine).Normalize(Options{IgnoreObservedTime: true})
	if !bytes.Equal(d.Pretty(), again.Pretty()) {
		t.Error("normalization depends on input order")
	}
	if data, err := d.Data(); err != nil || data.Count() != 4 {
		t.Errorf("Data: %v %v", data.Count(), err)
	}
	if !strings.HasSuffix(string(d.Pretty()), "}\n") || strings.Count(string(d.Lines()), "\n") != 1 || len(d.Compact()) == 0 {
		t.Error("encodings")
	}
}

func TestNormalizeOptions(t *testing.T) {
	d := mustDoc(t, Logs, logsLine).Normalize(Options{ZeroRecordTimes: true, MaskAttributes: []string{"z"}})
	for _, r := range d.Records() {
		if _, ok := r.Item["timeUnixNano"]; ok {
			t.Error("time kept")
		}
		if v, ok := r.Attrs(RecordLevel)["z"]; ok && v != Masked {
			t.Errorf("z = %q", v)
		}
	}
}

func TestNormalizeDropsEmpty(t *testing.T) {
	empty := `{"resourceLogs":[{"resource":{},"scopeLogs":[{"scope":{},"logRecords":[]}]},{"resource":{"attributes":[{"key":"x","value":{"stringValue":"y"}}]}}]}`
	d := mustDoc(t, Logs, empty).Normalize(Options{})
	if got := string(d.Compact()); got != `{"resourceLogs":[]}` {
		t.Errorf("got %s", got)
	}
	if len(d.Lines()) != 0 {
		t.Error("lines for an empty doc")
	}
}

func TestNormalizeMetrics(t *testing.T) {
	noData := `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{"name":"s"},"metrics":[{"name":"empty"},{"name":"nopoints","gauge":{"dataPoints":[]}}]}]}]}`
	d := mustDoc(t, Metrics, metricsLine, metricsLine, noData).Normalize(Options{})
	recs := d.Records()
	if len(recs) != 6 {
		t.Fatalf("points = %d, want 6", len(recs))
	}
	metrics := d.Root["resourceMetrics"].([]any)[0].(map[string]any)["scopeMetrics"].([]any)[0].(map[string]any)["metrics"].([]any)
	if len(metrics) != 2 {
		t.Fatalf("metrics = %d, want 2 (merged, empty ones dropped)", len(metrics))
	}
	if recs[0].Metric == nil || !strings.Contains(recs[0].JSON(), `"metric"`) {
		t.Errorf("metric record: %s", recs[0].JSON())
	}
	for _, typ := range []string{"histogram", "exponentialHistogram", "summary"} {
		line := `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"metrics":[{"name":"h","` + typ + `":{"dataPoints":[{"count":"1"}]}}]}]}]}`
		if n := len(mustDoc(t, Metrics, line).Normalize(Options{}).Records()); n != 1 {
			t.Errorf("%s: %d points", typ, n)
		}
	}
}

func TestSortAttributeLists(t *testing.T) {
	for _, l := range [][]any{{}, {"x"}, {map[string]any{"value": 1}}} {
		if isAttributeList(l) {
			t.Errorf("isAttributeList(%v)", l)
		}
	}
	nested := map[string]any{"body": map[string]any{"kvlistValue": map[string]any{"values": []any{
		map[string]any{"key": "b"}, map[string]any{"key": "a"},
	}}}}
	sortAttributeLists(nested)
	if Canonical(nested) != `{"body":{"kvlistValue":{"values":[{"key":"a"},{"key":"b"}]}}}` {
		t.Errorf("nested: %s", Canonical(nested))
	}
}

func TestRecordsAndAttrs(t *testing.T) {
	d := mustDoc(t, Logs, logsLine).Normalize(Options{})
	r := d.Records()[1]
	if r.Attrs(ResourceLevel)["service.name"] != "checkout" || r.Attrs(ScopeLevel) == nil || r.Attrs(RecordLevel)["a"] != "5" {
		t.Errorf("attrs: %v %v %v", r.Attrs(ResourceLevel), r.Attrs(ScopeLevel), r.Attrs(RecordLevel))
	}
	noScope := Record{Resource: map[string]any{}, Item: map[string]any{"a": 1}}
	if strings.Contains(noScope.JSON(), "scope") {
		t.Error("scope rendered")
	}
	if got := Attributes(map[string]any{"attributes": []any{"x", map[string]any{"key": "k", "value": map[string]any{"stringValue": "v"}}}}); got["k"] != "v" || len(got) != 1 {
		t.Errorf("Attributes: %v", got)
	}
}

func TestValueString(t *testing.T) {
	for _, tc := range []struct {
		in   any
		want string
	}{
		{"x", `"x"`},
		{map[string]any{"stringValue": "s"}, "s"},
		{map[string]any{"intValue": json.Number("7")}, "7"},
		{map[string]any{"intValue": "8"}, "8"},
		{map[string]any{"boolValue": true}, "true"},
		{map[string]any{"doubleValue": json.Number("1.5")}, "1.5"},
		{map[string]any{"arrayValue": map[string]any{}}, `{"arrayValue":{}}`},
	} {
		if got := ValueString(tc.in); got != tc.want {
			t.Errorf("ValueString(%v) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestGlob(t *testing.T) {
	dir := t.TempDir()
	if _, err := Glob("["); !errContains(err, "fixtures") {
		t.Errorf("bad pattern: %v", err)
	}
	if _, err := Glob(filepath.Join(dir, "*.json")); !errContains(err, "no file matches") {
		t.Errorf("no match: %v", err)
	}
	write(t, dir, "b.json", tracesLine)
	write(t, dir, "a.json", logsLine)
	got, err := Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(got) != 2 || got[0].Signal != Logs {
		t.Fatalf("Glob = %v, %v", got, err)
	}
	write(t, dir, "c.json", "{")
	if _, err := Glob(filepath.Join(dir, "*.json")); err == nil {
		t.Error("bad file accepted")
	}
}

func TestFilterConcat(t *testing.T) {
	d := mustDoc(t, Logs, logsLine).Filter(func(i int) bool { return i == 0 }).Normalize(Options{})
	if n := len(d.Records()); n != 1 {
		t.Errorf("logs kept %d", n)
	}
	m := mustDoc(t, Metrics, metricsLine).Filter(func(i int) bool { return i != 0 }).Normalize(Options{})
	if n := len(m.Records()); n != 2 {
		t.Errorf("points kept %d", n)
	}
	c := Concat(Logs, d, d)
	if len(c.Records()) != 2 || len(Empty(Traces).Records()) != 0 {
		t.Error("Concat")
	}
	if got := FromData(Traces, mustData(t, Traces, tracesLine)); len(got.Records()) != 1 {
		t.Error("FromData")
	}
}

func mustData(t *testing.T, sig Signal, line string) Data {
	t.Helper()
	d, err := Decode(sig, []byte(line))
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestDecodeAll(t *testing.T) {
	ds, err := DecodeAll([]Payload{{Signal: Logs, JSON: []byte(logsLine)}})
	if err != nil || len(ds) != 1 {
		t.Fatalf("DecodeAll = %v, %v", ds, err)
	}
}

func TestReadDoc(t *testing.T) {
	dir := t.TempDir()
	if _, err := ReadDoc(filepath.Join(dir, "missing")); err == nil {
		t.Error("missing file accepted")
	}
	d, err := ReadDoc(write(t, dir, "a.json", logsLine+"\n"+logsLine))
	if err != nil || len(d.Records()) != 4 {
		t.Errorf("ReadDoc = %d records, %v", len(d.Records()), err)
	}
}

func TestVolume(t *testing.T) {
	v := Volume{WindowSeconds: Month.Seconds() / 2, RecordsReceived: 100, RecordsKept: 10, BytesReceived: 1000}
	if v.Factor() != 20 || v.MonthlyBytes() != 2000 {
		t.Errorf("Factor = %v, MonthlyBytes = %v", v.Factor(), v.MonthlyBytes())
	}
	if (Volume{RecordsKept: 1}).Factor() != 0 || (Volume{WindowSeconds: 1}).Factor() != 0 || (Volume{}).MonthlyBytes() != 0 {
		t.Error("unknown volume is not zero")
	}
	dir := t.TempDir()
	p := write(t, dir, "a.json", logsLine)
	if got, err := ReadVolume(p); got != nil || err != nil {
		t.Errorf("no volume file: %v %v", got, err)
	}
	if err := WriteVolume(p, v); err != nil {
		t.Fatal(err)
	}
	fs, err := Glob(filepath.Join(dir, "*.json"))
	if err != nil || len(fs) != 1 || fs[0].Volume == nil || fs[0].Volume.RecordsReceived != 100 {
		t.Fatalf("Glob with volume: %+v %v", fs, err)
	}
	write(t, dir, "a.json"+VolumeSuffix, "{")
	if _, err := Glob(filepath.Join(dir, "*.json")); err == nil {
		t.Error("bad volume file accepted")
	}
	if err := os.Mkdir(filepath.Join(dir, "b.json"+VolumeSuffix), 0o755); err != nil {
		t.Fatal(err)
	}
	if _, err := ReadVolume(filepath.Join(dir, "b.json")); err == nil || !strings.Contains(err.Error(), "volume:") {
		t.Errorf("unreadable volume file: %v", err)
	}
}

func TestTimeSpan(t *testing.T) {
	d := mustDoc(t, Logs, logsLine) // times 1, 2 and observed 3
	if got := d.TimeSpan(); got != 2 {
		t.Errorf("TimeSpan = %d", got)
	}
	if got := mustDoc(t, Traces, tracesLine).TimeSpan(); got != 1 {
		t.Errorf("traces TimeSpan = %d", got)
	}
	// Two exports a minute apart of a cumulative sum that began an hour
	// earlier: the window is the minute, not the hour.
	cum := `{"resourceMetrics":[{"scopeMetrics":[{"metrics":[{"name":"requests","sum":{"aggregationTemporality":2,"dataPoints":[` +
		`{"startTimeUnixNano":"1000000000000","timeUnixNano":"4600000000000","asInt":"1"},` +
		`{"startTimeUnixNano":"1000000000000","timeUnixNano":"4660000000000","asInt":"2"}]}}]}]}]}`
	if got := mustDoc(t, Metrics, cum).TimeSpan(); got != time.Minute {
		t.Errorf("cumulative metrics TimeSpan = %s, want 1m", got)
	}
	if got := Empty(Logs).TimeSpan(); got != 0 {
		t.Errorf("empty TimeSpan = %d", got)
	}
}

func TestSeries(t *testing.T) {
	logs, _ := NewDoc(Logs, []byte(`{"resourceLogs":[{"resource":{},"scopeLogs":[{"scope":{},"logRecords":[{"body":{"stringValue":"x"}}]}]}]}`))
	if s := logs.Records()[0].Series(); s != "" {
		t.Errorf("a log record has no series: %q", s)
	}
	m, _ := NewDoc(Metrics, []byte(`{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{"name":"s"},"metrics":[{"name":"m","gauge":{"dataPoints":[{"asInt":"1","timeUnixNano":"1"},{"asInt":"2","timeUnixNano":"2"},{"asInt":"1","attributes":[{"key":"k","value":{"stringValue":"v"}}]}]}}]}]}]}`))
	r := m.Records()
	if r[0].Series() != r[1].Series() || r[0].Series() == r[2].Series() {
		t.Errorf("series: %q %q %q", r[0].Series(), r[1].Series(), r[2].Series())
	}
}

func TestProvenance(t *testing.T) {
	for _, c := range []struct {
		n    Named
		want string
	}{
		{Named{}, "curated"},
		{Named{Synthetic: true, Volume: &Volume{Source: "record"}}, "synthetic"},
		{Named{Volume: &Volume{}}, "recorded"}, // a volume file from before provenance
		{Named{Volume: &Volume{Source: "record", RecordedAt: "2026-12-01"}}, "recorded 2026-12-01"},
		{Named{Volume: &Volume{Source: "capture", RecordedAt: "2026-11-30"}}, "captured 2026-11-30"},
	} {
		if got := c.n.Provenance(); got != c.want {
			t.Errorf("%+v: %q, want %q", c.n, got, c.want)
		}
	}
	dir := t.TempDir()
	sample := filepath.Join(dir, "sample.yaml")
	body := "logs:\n  - body: hello\n"
	if err := os.WriteFile(sample, []byte(SyntheticMarker+"\n"+body), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "real.yaml"), []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	got, err := Glob(filepath.Join(dir, "*.yaml"))
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0].Synthetic || !got[1].Synthetic {
		t.Errorf("synthetic = %v, %v", got[0].Synthetic, got[1].Synthetic)
	}
}

func TestAgeAndMetricType(t *testing.T) {
	today := time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		n    Named
		days int
		ok   bool
	}{
		{Named{Volume: &Volume{RecordedAt: "2026-12-01"}}, 4, true},
		{Named{Volume: &Volume{RecordedAt: "2026-12-09"}}, 0, true},
		{Named{Volume: &Volume{RecordedAt: "soon"}}, 0, false},
		{Named{Synthetic: true}, 0, false},
		{Named{}, 0, false},
	} {
		if d, ok := c.n.Age(today); d != c.days || ok != c.ok {
			t.Errorf("%+v: %d %v", c.n.Volume, d, ok)
		}
	}
	if (Record{}).MetricType() != "" || (Record{Metric: map[string]any{"name": "m", "gauge": map[string]any{}}}).MetricType() != "gauge" {
		t.Error("metric type")
	}
}

// pdata reads null as an empty object, but otelsight's tree walks would
// panic on it: a null in a list is an error that says where it is.
func TestNullEntries(t *testing.T) {
	dir := t.TempDir()
	for i, tc := range []struct{ in, want string }{
		{`{"resourceLogs":[null]}`, "object 1: resourceLogs[0] is null"},
		{`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{},null]}]}]}`, "resourceLogs[0].scopeLogs[0].logRecords[1] is null"},
		{`{"resourceSpans":[{"resource":{"attributes":[null]}}]}`, "resourceSpans[0].resource.attributes[0] is null"},
		{`{"resourceLogs":[{"resource":null}]}`, ""},
		{`{"resourceLogs":[{"scopeLogs":[{"logRecords":[{"body":{"stringValue":"nullable"}}]}]}]}`, ""},
	} {
		p := filepath.Join(dir, strconv.Itoa(i)+".json")
		if err := os.WriteFile(p, []byte(tc.in), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := ReadFile(p)
		if tc.want == "" && err != nil || tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
			t.Errorf("%s: err %v, want %q", tc.in, err, tc.want)
		}
	}
}

// Editors on Windows save UTF-8 with a byte order mark: it is not part of
// the fixture.
func TestReadFileBOM(t *testing.T) {
	dir := t.TempDir()
	for name, content := range map[string]string{
		"bom.json": "\xef\xbb\xbf" + tracesLine,
		"bom.yaml": "\xef\xbb\xbfspans:\n  - name: GET\n",
	} {
		if ps, err := ReadFile(write(t, dir, name, content)); err != nil || ps[0].Signal != Traces {
			t.Errorf("%s: %v %v", name, ps, err)
		}
	}
}
