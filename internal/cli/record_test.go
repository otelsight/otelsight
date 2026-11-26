package cli

import (
	"bytes"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pdata/ptrace/ptraceotlp"

	"github.com/paulojmdias/pipetest/internal/fixture"
)

// recordWith runs `pipetest record` in the background with listen replaced
// so the test learns the ports, sends with send, and returns the result.
func recordWith(t *testing.T, send func(httpAddr string), args ...string) result {
	t.Helper()
	addrs := make(chan string, 3)
	defer func() { listen, now = net.Listen, time.Now }()
	listen = func(network, addr string) (net.Listener, error) {
		ln, err := net.Listen(network, addr)
		if err == nil {
			addrs <- ln.Addr().String()
		}
		return ln, err
	}
	t0 := time.Unix(1_764_000_000, 0)
	calls := 0
	now = func() time.Time { calls++; return t0.Add(time.Duration(calls-1) * 5 * time.Minute) }
	done := make(chan result, 1)
	go func() {
		done <- pipetest(append([]string{"record", "--grpc", "", "--admin", "", "--http", "127.0.0.1:0"}, args...)...)
	}()
	if send != nil {
		send(<-addrs)
	}
	select {
	case r := <-done:
		return r
	case <-time.After(30 * time.Second):
		t.Fatal("record did not stop")
		return result{}
	}
}

func postProto(t *testing.T, url string, body []byte) {
	t.Helper()
	resp, err := http.Post(url, "application/x-protobuf", bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s: %d", url, resp.StatusCode)
	}
}

func sendLogsAndTraces(t *testing.T) func(string) {
	return func(addr string) {
		ld := plog.NewLogs()
		rl := ld.ResourceLogs().AppendEmpty()
		rl.Resource().Attributes().PutStr("service.name", "checkout")
		for i := 0; i < 3; i++ {
			lr := rl.ScopeLogs().AppendEmpty().LogRecords().AppendEmpty()
			lr.Body().SetStr("order for ana@example.com")
			lr.SetTimestamp(1)
		}
		lp, _ := plogotlp.NewExportRequestFromLogs(ld).MarshalProto()
		postProto(t, "http://"+addr+"/v1/logs", lp)
		td := ptrace.NewTraces()
		td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty().Spans().AppendEmpty().SetName("GET")
		tp, _ := ptraceotlp.NewExportRequestFromTraces(td).MarshalProto()
		postProto(t, "http://"+addr+"/v1/traces", tp)
	}
}

func TestRecord(t *testing.T) {
	dir := t.TempDir()
	r := recordWith(t, sendLogsAndTraces(t), "--out-dir", dir, "--max-records", "4", "--duration", "0", "--cost-per-gb", "0.30", "--prefix", "prod")
	r.want(t, 0, "info: OTLP/HTTP on 127.0.0.1:", "info: stops after 4 records, whichever comes first",
		"logs     received 3 records (", "in 5m0s, kept 1: "+filepath.Join(dir, "prod.logs.otlp.json"),
		"traces   received 1 records", "a month of OTLP input, $")
	b, err := os.ReadFile(filepath.Join(dir, "prod.logs.otlp.json"))
	if err != nil || bytes.Contains(b, []byte("ana@example.com")) {
		t.Fatalf("fixture: %v (email must be redacted)\n%s", err, b)
	}
	v, err := fixture.ReadVolume(filepath.Join(dir, "prod.logs.otlp.json"))
	if err != nil || v == nil || v.RecordsReceived != 3 || v.RecordsKept != 1 || v.WindowSeconds != 300 || v.BytesReceived == 0 {
		t.Fatalf("volume: %+v %v", v, err)
	}
	if v.Factor() != 3*fixture.Month.Seconds()/300 {
		t.Errorf("factor %v", v.Factor())
	}
	// diff picks the measured volume up from the volume file.
	cfg := write(t, filepath.Join(dir, "c.yaml"), "service:\n  pipelines:\n    logs: {}\n")
	pipetest("diff", "--base-config", cfg, "--config", cfg, "--fixtures", filepath.Join(dir, "*.otlp.json"), "--format", "markdown", "--cost-per-gb", "1").
		want(t, 0, "the traffic volume pipetest record measured")
}

func TestRecordErrors(t *testing.T) {
	dir := t.TempDir()
	blocker := write(t, filepath.Join(dir, "file"), "")
	for _, tc := range []struct {
		args []string
		err  string
	}{
		{nil, "--out-dir is required"},
		{[]string{"--out-dir", dir, "--http", ""}, "--grpc and --http are both off"},
		{[]string{"--out-dir", dir, "--max-records", "0", "--duration", "0"}, "or recording never stops"},
		{[]string{"--out-dir", dir, "--samples", "-1"}, "--samples -1"},
		{[]string{"--out-dir", dir, "--redact", "nope"}, `--redact "nope"`},
		{[]string{"--out-dir", filepath.Join(blocker, "x")}, "not a directory"},
		{[]string{"--out-dir", dir, "--admin", "256.0.0.1:1"}, "listen 256.0.0.1:1"},
		{[]string{"--out-dir", dir, "--inactivity-timeout", "1ms", "--max-records", "0", "--duration", "0"}, "no telemetry arrived"},
	} {
		recordWith(t, nil, tc.args...).want(t, 2, tc.err)
	}
	// The fixture path, then the volume file path, is a directory.
	for _, p := range []string{"recorded.logs.otlp.json", "recorded.logs.otlp.json" + fixture.VolumeSuffix} {
		d := t.TempDir()
		if err := os.MkdirAll(filepath.Join(d, p), 0o755); err != nil {
			t.Fatal(err)
		}
		recordWith(t, sendLogsAndTraces(t), "--out-dir", d, "--max-records", "4").want(t, 2, "is a directory")
	}
}

func TestStopText(t *testing.T) {
	got := stopText(recordFlags{maxRecords: 5, duration: time.Minute, inactivity: time.Second})
	if got != "5 records or 1m0s or 1s without a request, whichever comes first (Ctrl-C or POST /stop end it earlier)" {
		t.Errorf("stopText = %q", got)
	}
}

func TestRedactRules(t *testing.T) {
	if r, err := redactRules([]string{"key:a"}, true); err != nil || len(r) != 1 {
		t.Errorf("redactRules = %v %v", r, err)
	}
	if _, err := redactRules([]string{"x"}, false); err == nil {
		t.Error("bad rule accepted")
	}
}
