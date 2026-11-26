package record

import (
	"bytes"
	"compress/gzip"
	"compress/zlib"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/klauspost/compress/zstd"
	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"
	"go.opentelemetry.io/collector/pdata/ptrace"
	"go.opentelemetry.io/collector/pdata/ptrace/ptraceotlp"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	"github.com/paulojmdias/pipetest/internal/fixture"
)

// clock returns t0, then t0+5m on every later call: windows are exact.
func clock() func() time.Time {
	t0 := time.Unix(1_764_000_000, 0)
	calls := 0
	return func() time.Time {
		calls++
		if calls == 1 {
			return t0
		}
		return t0.Add(5 * time.Minute)
	}
}

func logs(n int) plog.Logs {
	ld := plog.NewLogs()
	sl := ld.ResourceLogs().AppendEmpty().ScopeLogs().AppendEmpty()
	for i := 0; i < n; i++ {
		sl.LogRecords().AppendEmpty().Body().SetStr("hello")
	}
	return ld
}

func traces(n int) ptrace.Traces {
	td := ptrace.NewTraces()
	ss := td.ResourceSpans().AppendEmpty().ScopeSpans().AppendEmpty()
	for i := 0; i < n; i++ {
		ss.Spans().AppendEmpty().SetName("GET")
	}
	return td
}

func metrics(n int) pmetric.Metrics {
	md := pmetric.NewMetrics()
	g := md.ResourceMetrics().AppendEmpty().ScopeMetrics().AppendEmpty().Metrics().AppendEmpty()
	g.SetName("m")
	dps := g.SetEmptyGauge().DataPoints()
	for i := 0; i < n; i++ {
		dps.AppendEmpty().SetIntValue(int64(i))
	}
	return md
}

func listener(t *testing.T) net.Listener {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	return ln
}

// serve runs Serve in the background and returns a func that waits for it.
func serve(t *testing.T, ctx context.Context, l Listeners, opts Options) func() *Recording {
	t.Helper()
	done := make(chan *Recording, 1)
	go func() { done <- Serve(ctx, l, opts) }()
	return func() *Recording {
		select {
		case r := <-done:
			return r
		case <-time.After(30 * time.Second): // a hang is a bug, not a slow machine
			t.Fatal("Serve did not stop")
			return nil
		}
	}
}

func post(t *testing.T, url, ct, enc string, body []byte) *http.Response {
	t.Helper()
	req, err := http.NewRequest(http.MethodPost, url, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", ct)
	if enc != "" {
		req.Header.Set("Content-Encoding", enc)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	_ = resp.Body.Close()
	return resp
}

func gz(b []byte) []byte {
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	_, _ = w.Write(b)
	_ = w.Close()
	return buf.Bytes()
}

// TestServeAllProtocols sends exactly 12 records over gRPC and HTTP (proto,
// JSON, gzip) for all three signals; the 12th stops the recording.
func TestServeAllProtocols(t *testing.T) {
	g, h := listener(t), listener(t)
	// The gRPC client stays connected until after the stop, like a Collector
	// exporter: the bounded grace closes it.
	wait := serve(t, context.Background(), Listeners{GRPC: g, HTTP: h}, Options{MaxRecords: 12, Now: clock(), Grace: 100 * time.Millisecond})

	conn, err := grpc.NewClient(g.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	ctx := context.Background()
	if _, err := plogotlp.NewGRPCClient(conn).Export(ctx, plogotlp.NewExportRequestFromLogs(logs(2))); err != nil {
		t.Fatal(err)
	}
	if _, err := ptraceotlp.NewGRPCClient(conn).Export(ctx, ptraceotlp.NewExportRequestFromTraces(traces(2))); err != nil {
		t.Fatal(err)
	}
	if _, err := pmetricotlp.NewGRPCClient(conn).Export(ctx, pmetricotlp.NewExportRequestFromMetrics(metrics(2))); err != nil {
		t.Fatal(err)
	}
	base := "http://" + h.Addr().String()
	lp, _ := plogotlp.NewExportRequestFromLogs(logs(2)).MarshalProto()
	tj, _ := ptraceotlp.NewExportRequestFromTraces(traces(2)).MarshalJSON()
	mp, _ := pmetricotlp.NewExportRequestFromMetrics(metrics(2)).MarshalProto()
	for _, c := range []struct {
		path, ct, enc string
		body          []byte
	}{
		{"/v1/logs", "application/x-protobuf", "", lp},
		{"/v1/traces", "application/json; charset=utf-8", "", tj},
		{"/v1/metrics", "application/x-protobuf", "gzip", gz(mp)},
	} {
		if resp := post(t, base+c.path, c.ct, c.enc, c.body); resp.StatusCode != http.StatusOK {
			t.Fatalf("%s: %d", c.path, resp.StatusCode)
		}
	}
	rec := wait()
	if rec.Total() != 12 || rec.Window != 5*time.Minute {
		t.Fatalf("total %d window %s", rec.Total(), rec.Window)
	}
	for _, sig := range []fixture.Signal{fixture.Logs, fixture.Traces, fixture.Metrics} {
		if rec.Records[sig] != 4 || len(rec.Payloads[sig]) != 2 || rec.Bytes[sig] == 0 {
			t.Errorf("%s: %d records, %d payloads, %d bytes", sig, rec.Records[sig], len(rec.Payloads[sig]), rec.Bytes[sig])
		}
		if _, err := fixture.NewDoc(sig, rec.Payloads[sig]...); err != nil {
			t.Errorf("%s payloads do not decode: %v", sig, err)
		}
	}
}

func TestAdminHealthAndStop(t *testing.T) {
	h, a := listener(t), listener(t)
	wait := serve(t, context.Background(), Listeners{GRPC: listener(t), HTTP: h, Admin: a}, Options{Now: clock()})
	admin := "http://" + a.Addr().String()
	resp, err := http.Get(admin + "/health")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK || !strings.Contains(string(b), `"state":"recording","records":0`) {
		t.Fatalf("health: %d %s", resp.StatusCode, b)
	}
	lp, _ := plogotlp.NewExportRequestFromLogs(logs(3)).MarshalProto()
	post(t, "http://"+h.Addr().String()+"/v1/logs", "application/x-protobuf", "", lp)
	if resp := post(t, admin+"/stop", "application/json", "", nil); resp.StatusCode != http.StatusOK {
		t.Fatalf("stop: %d", resp.StatusCode)
	}
	if rec := wait(); rec.Total() != 3 {
		t.Errorf("total %d", rec.Total())
	}
}

func TestStopConditions(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	wait := serve(t, ctx, Listeners{}, Options{Now: clock()})
	cancel()
	if rec := wait(); rec.Total() != 0 || rec.Window != 5*time.Minute {
		t.Errorf("cancel: %+v", rec)
	}
	if rec := serve(t, context.Background(), Listeners{}, Options{Duration: time.Millisecond, Now: clock()})(); rec.Total() != 0 {
		t.Errorf("duration: %+v", rec)
	}
	if rec := serve(t, context.Background(), Listeners{}, Options{Inactivity: time.Millisecond, Now: clock()})(); rec.Total() != 0 {
		t.Errorf("inactivity: %+v", rec)
	}
}

// TestInactivityResets checks that a request pushes the inactivity
// deadline back: the recording outlives its first deadline.
func TestInactivityResets(t *testing.T) {
	r := &recorder{full: make(chan struct{}), stop: make(chan struct{}), activity: make(chan struct{}, 1), now: time.Now,
		rec: &Recording{Payloads: map[fixture.Signal][][]byte{}, Records: map[fixture.Signal]int{}, Bytes: map[fixture.Signal]int{}}}
	r.add(fixture.Data{Signal: fixture.Logs, Logs: logs(1)})
	r.add(fixture.Data{Signal: fixture.Logs, Logs: logs(1)}) // the activity channel is full: no block
	done := make(chan struct{})
	go func() { r.wait(context.Background(), Options{Inactivity: 50 * time.Millisecond}); close(done) }()
	<-done
	if r.total != 2 {
		t.Errorf("total %d", r.total)
	}
}

// TestWindowIsTheTrafficSpan: idle time before the first request and after
// the last does not count.
func TestWindowIsTheTrafficSpan(t *testing.T) {
	h := listener(t)
	t0 := time.Unix(1_764_000_000, 0)
	var mu sync.Mutex
	calls := 0
	now := func() time.Time { // start, then each request a minute apart, then stop an hour later
		mu.Lock()
		defer mu.Unlock()
		calls++
		if calls > 4 {
			return t0.Add(time.Hour)
		}
		return t0.Add(time.Duration(calls-1) * time.Minute)
	}
	wait := serve(t, context.Background(), Listeners{HTTP: h}, Options{MaxRecords: 3, Now: now})
	lp, _ := plogotlp.NewExportRequestFromLogs(logs(1)).MarshalProto()
	for i := 0; i < 3; i++ {
		post(t, "http://"+h.Addr().String()+"/v1/logs", "application/x-protobuf", "", lp)
	}
	if rec := wait(); rec.Window != 2*time.Minute {
		t.Errorf("window %s, want 2m (first to last request)", rec.Window)
	}
}

func TestDropsPastLimit(t *testing.T) {
	r := &recorder{max: 1, full: make(chan struct{}), activity: make(chan struct{}, 1), now: time.Now,
		rec: &Recording{Payloads: map[fixture.Signal][][]byte{}, Records: map[fixture.Signal]int{}, Bytes: map[fixture.Signal]int{}}}
	r.add(fixture.Data{Signal: fixture.Logs, Logs: logs(1)})
	r.add(fixture.Data{Signal: fixture.Logs, Logs: logs(1)})
	if r.total != 1 || len(r.rec.Payloads[fixture.Logs]) != 1 {
		t.Errorf("kept %d records", r.total)
	}
}

func TestHandlerErrors(t *testing.T) {
	r := &recorder{full: make(chan struct{}), activity: make(chan struct{}, 1), now: time.Now,
		rec: &Recording{Payloads: map[fixture.Signal][][]byte{}, Records: map[fixture.Signal]int{}, Bytes: map[fixture.Signal]int{}}}
	h := r.handler()
	lp, _ := plogotlp.NewExportRequestFromLogs(logs(1)).MarshalProto()
	lj, _ := plogotlp.NewExportRequestFromLogs(logs(1)).MarshalJSON()
	mj, _ := pmetricotlp.NewExportRequestFromMetrics(metrics(1)).MarshalJSON()
	tp, _ := ptraceotlp.NewExportRequestFromTraces(traces(1)).MarshalProto()
	for _, tc := range []struct {
		method, path, ct, enc string
		body                  []byte
		code                  int
	}{
		{"POST", "/v1/profiles", "application/x-protobuf", "", lp, 404},
		{"GET", "/v1/logs", "application/x-protobuf", "", nil, 405},
		{"POST", "/v1/logs", "text/plain", "", lp, 415},
		{"POST", "/v1/logs", "application/x-protobuf", "", []byte{0xff}, 400}, // bad proto
		{"POST", "/v1/logs", "application/x-protobuf", "", nil, 200},          // empty export
		{"POST", "/v1/traces", "application/json", "", []byte("{"), 400},
		{"POST", "/v1/metrics", "application/x-protobuf", "", []byte{0xff}, 400},
		{"POST", "/v1/logs", "application/json", "", lj, 200},
		{"POST", "/v1/metrics", "application/json", "", mj, 200},
		{"POST", "/v1/traces", "application/x-protobuf", "", tp, 200},
	} {
		req := httptest.NewRequest(tc.method, tc.path, bytes.NewReader(tc.body))
		req.Header.Set("Content-Type", tc.ct)
		if tc.enc != "" {
			req.Header.Set("Content-Encoding", tc.enc)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, req)
		if w.Code != tc.code {
			t.Errorf("%s %s %s %s: %d, want %d (%s)", tc.method, tc.path, tc.ct, tc.enc, w.Code, tc.code, w.Body)
		}
	}
	if r.total != 3 {
		t.Errorf("accepted %d records, want 3", r.total)
	}
	errBody := httptest.NewRequest(http.MethodPost, "/v1/logs", errReader{})
	errBody.Header.Set("Content-Type", "application/x-protobuf")
	w := httptest.NewRecorder()
	h.ServeHTTP(w, errBody)
	if w.Code != 400 {
		t.Errorf("unreadable body: %d", w.Code)
	}
}

type errReader struct{}

func (errReader) Read([]byte) (int, error) { return 0, io.ErrUnexpectedEOF }

// TestCompression sends what a Collector's exporters send: gRPC with gzip
// (the otlp exporter default), zstd and snappy; HTTP with gzip, zstd and
// deflate. An unknown encoding is refused with a clear 400.
func TestCompression(t *testing.T) {
	g, h := listener(t), listener(t)
	wait := serve(t, context.Background(), Listeners{GRPC: g, HTTP: h}, Options{MaxRecords: 6, Now: clock(), Grace: 100 * time.Millisecond})
	conn, err := grpc.NewClient(g.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	for _, c := range []string{"gzip", "zstd", "snappy"} {
		if _, err := plogotlp.NewGRPCClient(conn).Export(context.Background(), plogotlp.NewExportRequestFromLogs(logs(1)), grpc.UseCompressor(c)); err != nil {
			t.Fatalf("gRPC %s: %v", c, err)
		}
	}
	lp, _ := plogotlp.NewExportRequestFromLogs(logs(1)).MarshalProto()
	url := "http://" + h.Addr().String() + "/v1/logs"
	if resp := post(t, url, "application/x-protobuf", "br", lp); resp.StatusCode != http.StatusBadRequest {
		t.Errorf("unknown encoding: %d", resp.StatusCode)
	}
	zenc, _ := zstd.NewWriter(nil)
	var zl bytes.Buffer
	zw := zlib.NewWriter(&zl)
	_, _ = zw.Write(lp)
	_ = zw.Close()
	for _, c := range []struct {
		enc  string
		body []byte
	}{{"gzip", gz(lp)}, {"zstd", zenc.EncodeAll(lp, nil)}, {"deflate", zl.Bytes()}} {
		if resp := post(t, url, "application/x-protobuf", c.enc, c.body); resp.StatusCode != http.StatusOK {
			t.Fatalf("HTTP %s: %d", c.enc, resp.StatusCode)
		}
	}
	if rec := wait(); rec.Records[fixture.Logs] != 6 {
		t.Errorf("records %d, want 6", rec.Records[fixture.Logs])
	}
}
