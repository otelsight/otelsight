package capture

import (
	"fmt"
	"strings"
	"testing"

	"github.com/paulojmdias/pipetest/internal/fixture"
)

func payloads(t *testing.T, js string) fixture.Doc {
	t.Helper()
	ps, err := fixture.Parse([]byte(js))
	if err != nil {
		t.Fatal(err)
	}
	d, err := fixture.NewDoc(ps[0].Signal, ps[0].JSON)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func TestParseRule(t *testing.T) {
	for _, tc := range []struct{ in, err string }{
		{"key:user.email", ""},
		{"hash:user.id", ""},
		{"regex:[0-9]+", ""},
		{"regex:(", "error parsing regexp"},
		{"nope", "want key:<attr-key>"},
		{"key:", "want key:<attr-key>"},
		{"mask:x", `unknown kind "mask"`},
	} {
		r, err := ParseRule(tc.in)
		if (err == nil) != (tc.err == "") || (err != nil && !strings.Contains(err.Error(), tc.err)) {
			t.Errorf("ParseRule(%q) = %v, want %q", tc.in, err, tc.err)
		}
		if err == nil && r.Name != tc.in {
			t.Errorf("name = %q", r.Name)
		}
	}
}

func logRecord(i int) string {
	return fmt.Sprintf(`{"timeUnixNano":"%d","traceId":"%032x","spanId":"%016x","body":{"stringValue":"from 10.0.0.%d mail a%d@example.com Bearer abc.def"},"attributes":[
{"key":"user.id","value":{"stringValue":"u%d"}},
{"key":"db.password","value":{"stringValue":"hunter2"}},
{"key":"user.email","value":{"stringValue":"x@example.com"}},
{"key":"nested","value":{"kvlistValue":{"values":[{"key":"token","value":{"stringValue":"t"}},{"key":"ip","value":{"stringValue":"192.168.1.1"}}]}}},
{"key":"list","value":{"arrayValue":{"values":[{"stringValue":"b@c.io"},{"intValue":"1"}]}}},
"not-an-attribute"]}`, i, i+1, i+1, i%2, i%2, i%3)
}

func logsLine(n int) string {
	var recs []string
	for i := 0; i < n; i++ {
		recs = append(recs, logRecord(i))
	}
	return `{"resourceLogs":[{"resource":{"attributes":[{"key":"cookie","value":{"stringValue":"c"}}]},"scopeLogs":[{"scope":{"name":"s","attributes":[{"key":"k","value":{"stringValue":"10.1.2.3"}}]},"logRecords":[` + strings.Join(recs, ",") + `]}]}]}`
}

func TestRun(t *testing.T) {
	rules := []Rule{}
	for _, s := range []string{"hash:user.id", "key:user.email", `regex:abc\.def`} {
		r, err := ParseRule(s)
		if err != nil {
			t.Fatal(err)
		}
		rules = append(rules, r)
	}
	rules = append(rules, DefaultRules()...)
	doc, s := Run(payloads(t, logsLine(10)), Options{Samples: 3, Rules: rules})
	if s.In != 10 || s.Kept != 3 || s.Deduped != 0 {
		t.Errorf("summary = %+v", s)
	}
	out := string(doc.Lines())
	for _, leak := range []string{"hunter2", "example.com", "b@c.io", "10.0.0.", "192.168", "10.1.2.3", "abc.def", `"u0"`, `"c"`, `"t"`} {
		if strings.Contains(out, leak) {
			t.Errorf("%s leaked:\n%s", leak, out)
		}
	}
	// Even spread: records 0, 3 and 6 of 10.
	for _, r := range doc.Records() {
		ts := fmt.Sprint(r.Item["timeUnixNano"])
		if ts != "0" && ts != "3" && ts != "6" {
			t.Errorf("sampled record %s", ts)
		}
	}
	// hash is stable: u0 and u1 have different, repeatable hashes.
	if got := doc.Records()[0].Attrs(fixture.RecordLevel)["user.id"]; len(got) != 12 || got == Redacted {
		t.Errorf("hash = %q", got)
	}
	doc2, _ := Run(payloads(t, logsLine(10)), Options{Samples: 3, Rules: rules})
	if string(doc2.Lines()) != out {
		t.Error("capture is not deterministic")
	}
	counts := map[string]int{}
	for _, c := range s.Redacted {
		counts[c.Rule] = c.N
	}
	// Per kept record: db.password, nested token, a body IP, a nested IP, a
	// body email, a list email. Once: the resource cookie and the scope IP.
	// The bearer token is gone first, by the user's regex rule.
	want := map[string]int{"hash:user.id": 3, "key:user.email": 3, `regex:abc\.def`: 3, "default:sensitive-key": 7, "default:email": 6, "default:bearer": 0, "default:ipv4": 7}
	for k, v := range want {
		if counts[k] != v {
			t.Errorf("%s redacted %d, want %d (all: %v)", k, counts[k], v, counts)
		}
	}
}

func TestDedup(t *testing.T) {
	// Record i differs from the others only by i%2 (body) and i%3 (user.id),
	// besides timestamps and IDs: 12 records hold 6 distinct ones.
	doc, s := Run(payloads(t, logsLine(12)), Options{Dedup: true})
	if s.Deduped != 6 || s.Kept != 6 || len(doc.Records()) != 6 {
		t.Errorf("summary = %+v", s)
	}
	metrics := `{"resourceMetrics":[{"resource":{},"scopeMetrics":[{"scope":{},"metrics":[{"name":"m","gauge":{"dataPoints":[{"asInt":"1","timeUnixNano":"1"},{"asInt":"1","timeUnixNano":"2"}]}}]}]}]}`
	if _, s := Run(payloads(t, metrics), Options{Dedup: true}); s.Kept != 1 {
		t.Errorf("metrics dedup kept %d", s.Kept)
	}
}

func TestSpans(t *testing.T) {
	spans := `{"resourceSpans":[{"resource":{},"scopeSpans":[{"scope":{},"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708","name":"GET",
"events":[{"name":"e","attributes":[{"key":"user.email","value":{"stringValue":"a@b.co"}}]},"x"],
"links":[{"traceId":"0102030405060708090a0b0c0d0e0f11","spanId":"0102030405060709","attributes":[{"key":"authorization","value":{"stringValue":"Basic x"}}]}]}]}]}]}`
	doc, s := Run(payloads(t, spans), Options{Rules: DefaultRules()})
	if out := string(doc.Lines()); strings.Contains(out, "a@b.co") || strings.Contains(out, "Basic x") {
		t.Errorf("span event or link leaked:\n%s", out)
	}
	if s.Kept != 1 {
		t.Errorf("kept %d", s.Kept)
	}
}
