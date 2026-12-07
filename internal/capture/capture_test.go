package capture

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otelsight/otelsight/internal/fixture"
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
	for i := range n {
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

func doc(t *testing.T, attrs, body string) fixture.Doc {
	t.Helper()
	return payloads(t, `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeLogs":[{"scope":{},"logRecords":[{"timeUnixNano":"1","body":{"stringValue":`+body+`},"attributes":[`+attrs+`]}]}]}]}`)
}

func TestDefaultPatterns(t *testing.T) {
	for _, tc := range []struct{ in, want, rule string }{
		{"card 4111 1111 1111 1111 ok", "card [REDACTED] ok", "default:card"},
		{"order 4111 1111 1111 1112", "order 4111 1111 1111 1112", ""}, // fails Luhn: kept
		{"token eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiIxIn0.c2lnbmF0dXJl here", "token [REDACTED] here", "default:jwt"},
		{"GET /pay?user=ana&amount=5#top", "GET /pay?user=[REDACTED]&amount=[REDACTED]#top", "default:url-query"},
		{"from 2001:db8:85a3::8a2e:370:7334", "from [REDACTED]", "default:ipv6"},
		{"from fe80::1 and ::1", "from [REDACTED] and [REDACTED]", "default:ipv6"},
		{"at 10:20:30 on std::vector", "at 10:20:30 on std::vector", ""},
	} {
		d := doc(t, "", `"`+tc.in+`"`)
		out, s := Run(d, Options{Rules: DefaultRules()})
		body := out.Records()[0].Item["body"].(map[string]any)["stringValue"]
		if body != tc.want {
			t.Errorf("%q -> %q, want %q", tc.in, body, tc.want)
		}
		for _, c := range s.Redacted {
			if c.N > 0 && c.Rule != tc.rule {
				t.Errorf("%q: rule %s redacted %d", tc.in, c.Rule, c.N)
			}
		}
	}
	if !luhn("4111111111111111") || luhn("4111111111111112") || !luhn("5555 5555 5555 4444") {
		t.Error("luhn")
	}
}

func TestHMACHash(t *testing.T) {
	rule, _ := ParseRule("hash:user.id")
	attrs := `{"key":"user.id","value":{"stringValue":"u-1"}}`
	hash := func(key []byte) string {
		out, _ := Run(doc(t, attrs, `"x"`), Options{Rules: []Rule{rule}, HashKey: key})
		return out.Records()[0].Attrs(fixture.RecordLevel)["user.id"]
	}
	plain, k1, k1again, k2 := hash(nil), hash([]byte("s1")), hash([]byte("s1")), hash([]byte("s2"))
	if len(k1) != 12 || k1 != k1again || k1 == k2 || k1 == plain {
		t.Errorf("plain %s, k1 %s, k1 again %s, k2 %s", plain, k1, k1again, k2)
	}
}

func TestKeepKeys(t *testing.T) {
	attrs := `{"key":"user.email","value":{"stringValue":"a@b.co"}},{"key":"http.route","value":{"stringValue":"/x"}},
{"key":"nested","value":{"kvlistValue":{"values":[{"key":"inner","value":{"stringValue":"v"}}]}}}`
	keep, err := ParseKeepKeys([]string{"# comment", "", " http.* ", "nested", "service.name"})
	if err != nil {
		t.Fatal(err)
	}
	out, s := Run(doc(t, attrs, `"x"`), Options{KeepKeys: keep})
	r := out.Records()[0]
	got := r.Attrs(fixture.RecordLevel)
	if _, ok := got["user.email"]; ok || got["http.route"] != "/x" || !strings.Contains(got["nested"], "inner") || s.Dropped != 1 {
		t.Errorf("attrs %v, dropped %d", got, s.Dropped)
	}
	if r.Attrs(fixture.ResourceLevel)["service.name"] != "checkout" {
		t.Error("resource attribute on the allowlist dropped")
	}
	if _, err := ParseKeepKeys([]string{"a["}); err == nil {
		t.Error("bad pattern accepted")
	}
}

func TestPolicy(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "p.yaml")
	if err := os.WriteFile(p, []byte("rules: [\"hash:user.id\"]\ndefault_rules: false\nkeep_keys: [\"k8s.*\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	pol, err := LoadPolicy(p)
	if err != nil || pol.Defaults() || len(pol.Rules) != 1 || pol.KeepKeys[0] != "k8s.*" {
		t.Errorf("policy %+v %v", pol, err)
	}
	if !(Policy{}).Defaults() {
		t.Error("defaults off without default_rules")
	}
	if _, err := LoadPolicy(filepath.Join(dir, "nope")); err == nil {
		t.Error("missing file accepted")
	}
	if err := os.WriteFile(p, []byte("rulez: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := LoadPolicy(p); err == nil || !strings.Contains(err.Error(), "rulez") {
		t.Errorf("unknown key: %v", err)
	}
}

func TestScan(t *testing.T) {
	attrs := `{"key":"db.password","value":{"stringValue":"hunter2"}},{"key":"api_key","value":{"stringValue":"[REDACTED]"}},
{"key":"user.id","value":{"stringValue":"u-1"}},{"key":"peer","value":{"stringValue":"192.0.2.7"}},{"key":"ip","value":{"stringValue":"8.8.8.8"}}`
	hash, _ := ParseRule("hash:user.id")
	rules := append([]Rule{hash}, DefaultRules()...)
	d := doc(t, attrs, `"mail ana@example.com and bob@acme.io"`)
	got := map[string]int{}
	for _, c := range Scan(d, rules) {
		got[c.Rule] = c.N
	}
	// user.id is plaintext under a hash rule: capture would hash it, so it counts.
	want := map[string]int{"hash:user.id": 1, "default:sensitive-key": 1, "default:email": 1, "default:ipv4": 1}
	if len(got) != len(want) {
		t.Errorf("scan %v, want %v", got, want)
	}
	for k, v := range want {
		if got[k] != v {
			t.Errorf("%s: %d, want %d (all %v)", k, got[k], v, got)
		}
	}
	for _, v := range []string{"3f2a9c1b7d4e", "[REDACTED]", "ana@example.com"} {
		if got := Scan(doc(t, `{"key":"user.id","value":{"stringValue":"`+v+`"}}`, `"ok"`), []Rule{hash}); len(got) != 0 {
			t.Errorf("hashed, redacted or documentation value %q counted: %v", v, got)
		}
	}
	if d.Records()[0].Attrs(fixture.RecordLevel)["db.password"] != "hunter2" {
		t.Error("Scan changed its input")
	}
	for _, v := range []string{"a@example.com", "a@x.example.org", "b@shop.test", "192.0.2.1", "203.0.113.9", "2001:db8::1"} {
		if !Synthetic(v) {
			t.Errorf("%s is synthetic", v)
		}
	}
	for _, v := range []string{"a@examples.com", "10.0.0.1", "2001:db9::1"} {
		if Synthetic(v) {
			t.Errorf("%s is not synthetic", v)
		}
	}
}

func TestNoAttributesKeepsShape(t *testing.T) {
	out, _ := Run(payloads(t, `{"resourceLogs":[{"resource":{},"scopeLogs":[{"scope":{"name":"s"},"logRecords":[{"timeUnixNano":"1","body":{"stringValue":"x"}}]}]}]}`), Options{Rules: DefaultRules(), KeepKeys: []string{"a"}})
	if strings.Contains(string(out.Lines()), "null") {
		t.Errorf("attributes added: %s", out.Lines())
	}
}

func TestMalformedAttributes(t *testing.T) {
	d, err := fixture.NewDoc(fixture.Logs, []byte(`{"resourceLogs":[{"resource":{"attributes":"x"},"scopeLogs":[{"scope":{},"logRecords":[{"timeUnixNano":"1"}]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	out, _ := Run(d, Options{Rules: DefaultRules()})
	if out.Records()[0].Resource["attributes"] != "x" {
		t.Error("a malformed attributes value was changed")
	}
}

// TestSpanText: a span's name and status message and an event's name are free
// text a service writes; the scan finds personal data there and capture
// redacts it.
func TestSpanText(t *testing.T) {
	span := `{"resourceSpans":[{"resource":{},"scopeSpans":[{"spans":[{"traceId":"0102030405060708090a0b0c0d0e0f10","spanId":"0102030405060708",` +
		`"name":"charge ana@acme.io","status":{"code":2,"message":"upstream said Authorization: Bearer eyJhbGciOiJIUzI1NiJ9.e30.abcdefghij"},` +
		`"events":[{"name":"retry for bob@acme.io"}]}]}]}]}`
	d, err := fixture.NewDoc(fixture.Traces, []byte(span))
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]int{}
	for _, c := range Scan(d, DefaultRules()) {
		got[c.Rule] = c.N
	}
	if got["default:email"] != 2 || got["default:bearer"] != 1 {
		t.Errorf("scan: %v", got)
	}
	out, _ := Run(d, Options{Rules: DefaultRules()})
	b := string(out.Lines())
	for _, leak := range []string{"ana@acme.io", "bob@acme.io", "eyJhbGciOiJIUzI1NiJ9"} {
		if strings.Contains(b, leak) {
			t.Errorf("%s leaked:\n%s", leak, b)
		}
	}
	if !strings.Contains(b, `"name":"charge `) || !strings.Contains(b, `"name":"retry for `) {
		t.Errorf("names lost their text:\n%s", b)
	}
}

// Keys ending in token hold secrets; token counts and types do not.
func TestSensitiveKey(t *testing.T) {
	re := DefaultRules()[0].KeyRe
	for _, k := range []string{"password", "db.password", "token", "access_token", "X-Auth-Token", "csrftoken", "http.request.header.authorization", "api_key"} {
		if !re.MatchString(k) {
			t.Errorf("%s: not redacted", k)
		}
	}
	for _, k := range []string{"gen_ai.usage.input_tokens", "gen_ai.usage.output_tokens", "gen_ai.request.max_tokens", "gen_ai.token.type", "llm.token_count.prompt"} {
		if re.MatchString(k) {
			t.Errorf("%s: redacted", k)
		}
	}
}
