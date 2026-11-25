package assert

import (
	"context"
	"strings"
	"testing"

	"github.com/paulojmdias/pipetest/internal/config"
	"github.com/paulojmdias/pipetest/internal/fixture"
)

func doc(t *testing.T, sig fixture.Signal, js string) fixture.Doc {
	t.Helper()
	d, err := fixture.NewDoc(sig, []byte(js))
	if err != nil {
		t.Fatal(err)
	}
	return d.Normalize(fixture.Options{})
}

func logs(n int) string {
	var recs []string
	for i := 0; i < n; i++ {
		recs = append(recs, `{"timeUnixNano":"`+string(rune('1'+i))+`","severityNumber":9,"body":{"stringValue":"not json"},"attributes":[{"key":"user.email","value":{"stringValue":"a@b.c"}}]}`)
	}
	return `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeLogs":[{"scope":{},"logRecords":[` + strings.Join(recs, ",") + `]}]}]}`
}

const spans = `{"resourceSpans":[{"resource":{},"scopeSpans":[{"scope":{},"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"GET","status":{"code":2}}]}]}]}`

const metrics = `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{},"metrics":[
{"name":"g","gauge":{"dataPoints":[{"asInt":"1"}]}},
{"name":"s","sum":{"dataPoints":[{"asInt":"2"}]}},
{"name":"h","histogram":{"dataPoints":[{"count":"3"}]}},
{"name":"e","exponentialHistogram":{"dataPoints":[{"count":"4"}]}},
{"name":"y","summary":{"dataPoints":[{"count":"5"}]}}]}]}]}`

func ctx() context.Context { return context.Background() }

func TestCompile(t *testing.T) {
	for _, tc := range []struct {
		sig  fixture.Signal
		text string
		err  string
	}{
		{fixture.Logs, `attributes["a"] == nil`, ""},
		{fixture.Logs, `log.attributes["a"] == nil`, ""},
		{fixture.Traces, `status.code == STATUS_CODE_ERROR`, ""},
		{fixture.Traces, `span.name == "GET"`, ""},
		{fixture.Metrics, `metric.name == "g"`, ""},
		{fixture.Metrics, `datapoint.value_int == 1`, ""},
		{fixture.Logs, `attributes["a"] ==`, `condition "attributes[\"a\"] ==":`},
	} {
		if _, err := Compile(tc.sig, tc.text); (err == nil) != (tc.err == "") || (err != nil && !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("Compile(%s, %q) = %v, want %q", tc.sig, tc.text, err, tc.err)
		}
	}
}

func TestMatches(t *testing.T) {
	for _, tc := range []struct {
		sig  fixture.Signal
		js   string
		text string
		want string
	}{
		{fixture.Logs, logs(2), `resource.attributes["service.name"] == "checkout"`, "[true true]"},
		{fixture.Traces, spans, `status.code == STATUS_CODE_ERROR`, "[true]"},
		{fixture.Metrics, metrics, `metric.name == "g" or metric.name == "y"`, "[false true false false true]"},
	} {
		c, err := Compile(tc.sig, tc.text)
		if err != nil {
			t.Fatal(err)
		}
		m, err := c.Matches(ctx(), doc(t, tc.sig, tc.js))
		if err != nil {
			t.Fatal(err)
		}
		if got := fmtBools(m); got != tc.want {
			t.Errorf("%s: %s, want %s", tc.text, got, tc.want)
		}
	}
	noPoints := `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{},"metrics":[{"name":"empty"}]}]}]}`
	d, _ := fixture.NewDoc(fixture.Metrics, []byte(noPoints))
	c, _ := Compile(fixture.Metrics, "true")
	if m, err := c.Matches(ctx(), d); err != nil || len(m) != 0 {
		t.Errorf("metric without points: %v %v", m, err)
	}
}

func fmtBools(b []bool) string {
	var parts []string
	for _, x := range b {
		if x {
			parts = append(parts, "true")
		} else {
			parts = append(parts, "false")
		}
	}
	return "[" + strings.Join(parts, " ") + "]"
}

func TestMatchesErrors(t *testing.T) {
	bad := fixture.Doc{Signal: fixture.Logs, Root: map[string]any{"resourceLogs": "x"}}
	c, _ := Compile(fixture.Logs, "true")
	if _, err := c.Matches(ctx(), bad); err == nil {
		t.Error("bad doc accepted")
	}
	for _, tc := range []struct {
		sig  fixture.Signal
		js   string
		text string
	}{
		{fixture.Logs, logs(1), `ParseJSON(body)["a"] == 1`},
		{fixture.Traces, spans, `ParseJSON(name)["a"] == 1`},
		{fixture.Metrics, metrics, `ParseJSON(metric.name)["a"] == 1`},
	} {
		c, err := Compile(tc.sig, tc.text)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := c.Matches(ctx(), doc(t, tc.sig, tc.js)); err == nil || !strings.Contains(err.Error(), "on record 1") {
			t.Errorf("%s: %v", tc.sig, err)
		}
	}
}

func intp(i int) *int { return &i }

func TestCheck(t *testing.T) {
	d := doc(t, fixture.Logs, logs(5))
	set, err := CompileExpect(fixture.Logs, &config.Expect{
		Count: &config.Count{Max: intp(2)},
		All:   config.Conditions{`attributes["user.email"] == nil`, `severity_number == 9`},
		Any:   config.Conditions{`body == "x"`, `body == "not json"`},
		None:  config.Conditions{`IsMatch(attributes["user.email"], "@")`},
	})
	if err != nil {
		t.Fatal(err)
	}
	fs, err := set.Check(ctx(), d)
	if err != nil {
		t.Fatal(err)
	}
	kinds := ""
	for _, f := range fs {
		kinds += f.Kind + ":" + f.Message + ";"
		if f.Kind != "count" && len(f.Examples) != MaxExamples {
			t.Errorf("%s: %d examples", f.Kind, len(f.Examples))
		}
	}
	want := "count:got 5 records, want at most 2;all:5 of 5 records do not match;none:5 of 5 records match;any:none of 5 records match;"
	if kinds != want {
		t.Errorf("failures:\n%s\nwant\n%s", kinds, want)
	}
	few, _ := CompileExpect(fixture.Logs, &config.Expect{All: config.Conditions{"false"}})
	if fs, _ := few.Check(ctx(), doc(t, fixture.Logs, logs(2))); len(fs) != 1 || len(fs[0].Examples) != 2 {
		t.Errorf("two records: %+v", fs)
	}
	ok, _ := CompileExpect(fixture.Logs, &config.Expect{All: config.Conditions{"true"}, None: config.Conditions{"false"}, Any: config.Conditions{"true"}})
	if fs, err := ok.Check(ctx(), d); err != nil || len(fs) != 0 {
		t.Errorf("passing set: %v %v", fs, err)
	}
	if _, err := CompileExpect(fixture.Logs, &config.Expect{None: config.Conditions{"=="}}); err == nil {
		t.Error("bad condition compiled")
	}
	for _, e := range []*config.Expect{{All: config.Conditions{`ParseJSON(body)["a"] == 1`}}, {Any: config.Conditions{`ParseJSON(body)["a"] == 1`}}} {
		s, err := CompileExpect(fixture.Logs, e)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.Check(ctx(), d); err == nil {
			t.Error("eval error swallowed")
		}
	}
}
