// Package record receives real OTLP traffic (gRPC and HTTP) for a bounded
// window and keeps it, so it can become fixtures and a measured volume.
//
// It is built to be deterministic under test: the caller owns the listeners
// (so tests bind 127.0.0.1:0 and know the port), the stop condition can be
// a record count instead of a timer, and the clock is injected.
package record

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"go.opentelemetry.io/collector/component/componenttest"
	"go.opentelemetry.io/collector/config/configgrpc"
	"go.opentelemetry.io/collector/config/confighttp"
	"go.opentelemetry.io/collector/pdata/plog/plogotlp"
	"go.opentelemetry.io/collector/pdata/pmetric/pmetricotlp"
	"go.opentelemetry.io/collector/pdata/ptrace/ptraceotlp"
	"google.golang.org/grpc"

	"github.com/paulojmdias/pipetest/internal/fixture"
)

// Options control a recording. At least one stop condition should be set;
// a cancelled context and POST /stop on the admin listener always stop it.
type Options struct {
	MaxRecords int           // stop once this many records arrived (0: no limit)
	Duration   time.Duration // stop after this long (0: no limit)
	Inactivity time.Duration // stop after this long without a request (0: no limit)
	Now        func() time.Time
	// Grace bounds the graceful stop: requests in flight finish, then
	// connections that clients keep open (a Collector exporter does) are
	// closed. Zero means DefaultGrace.
	Grace time.Duration
}

// DefaultGrace is how long a stop waits for requests in flight.
const DefaultGrace = 5 * time.Second

// Listeners are the sockets a recording serves; any may be nil. The caller
// opens them, so it knows the ports (tests bind 127.0.0.1:0).
type Listeners struct {
	GRPC  net.Listener // OTLP/gRPC
	HTTP  net.Listener // OTLP/HTTP
	Admin net.Listener // GET /health, POST /stop
}

// Recording is what arrived, per signal, in arrival order.
type Recording struct {
	Payloads map[fixture.Signal][][]byte // OTLP JSON requests
	Records  map[fixture.Signal]int
	Bytes    map[fixture.Signal]int // OTLP protobuf bytes
	// Window is how long the traffic took: from the first to the last
	// request, or from start to stop when fewer than two arrived at
	// different times. Idle time before the first request and after the
	// last (an inactivity timeout) would understate the rate.
	Window time.Duration
}

// Total is the number of records of every signal.
func (r *Recording) Total() int {
	n := 0
	for _, c := range r.Records {
		n += c
	}
	return n
}

type recorder struct {
	mu       sync.Mutex
	max      int
	total    int
	rec      *Recording
	full     chan struct{} // closed when MaxRecords arrived
	once     sync.Once
	stop     chan struct{} // closed by POST /stop
	stopOnce sync.Once
	activity chan struct{} // a request arrived, for the inactivity timer
	now      func() time.Time
	first    time.Time // first and last request kept
	last     time.Time
}

func (r *recorder) add(d fixture.Data) {
	select {
	case r.activity <- struct{}{}:
	default: // one pending signal is enough
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.max > 0 && r.total >= r.max {
		return // stopping: later requests are acknowledged but not kept
	}
	at := r.now()
	if r.first.IsZero() {
		r.first = at
	}
	r.last = at
	n := d.Count()
	r.rec.Payloads[d.Signal] = append(r.rec.Payloads[d.Signal], d.JSON())
	r.rec.Records[d.Signal] += n
	r.rec.Bytes[d.Signal] += d.ProtoSize()
	r.total += n
	if r.max > 0 && r.total >= r.max {
		r.once.Do(func() { close(r.full) })
	}
}

// Serve receives OTLP on the given listeners until a stop condition holds,
// then shuts the servers down gracefully, so requests in flight complete,
// and returns the recording.
func Serve(ctx context.Context, l Listeners, opts Options) *Recording {
	r := &recorder{
		max:      opts.MaxRecords,
		full:     make(chan struct{}),
		stop:     make(chan struct{}),
		activity: make(chan struct{}, 1),
		now:      opts.Now,
		rec:      &Recording{Payloads: map[fixture.Signal][][]byte{}, Records: map[fixture.Signal]int{}, Bytes: map[fixture.Signal]int{}},
	}
	start := opts.Now()
	// The servers are built like the Collector's otlp receiver builds them,
	// with configgrpc and confighttp defaults: the same decompression
	// (gzip, zstd, snappy, zlib, deflate, lz4) and the same size limits.
	// Default configs always build, so their errors are not surfaced.
	tel := componenttest.NewNopTelemetrySettings()
	var gs *grpc.Server
	if l.GRPC != nil {
		gcfg := configgrpc.NewDefaultServerConfig()
		gs, _ = gcfg.ToServer(ctx, nil, tel)
		plogotlp.RegisterGRPCServer(gs, &logsServer{r: r})
		ptraceotlp.RegisterGRPCServer(gs, &tracesServer{r: r})
		pmetricotlp.RegisterGRPCServer(gs, &metricsServer{r: r})
		go func() { _ = gs.Serve(l.GRPC) }()
	}
	var servers []*http.Server
	if l.HTTP != nil {
		hcfg := confighttp.NewDefaultServerConfig()
		hs, _ := hcfg.ToServer(ctx, nil, tel, r.handler())
		servers = append(servers, hs)
		go func() { _ = hs.Serve(l.HTTP) }()
	}
	if l.Admin != nil {
		hs := &http.Server{Handler: r.admin(), ReadHeaderTimeout: 10 * time.Second}
		servers = append(servers, hs)
		go func() { _ = hs.Serve(l.Admin) }()
	}
	r.wait(ctx, opts)
	grace := opts.Grace
	if grace <= 0 {
		grace = DefaultGrace
	}
	if gs != nil {
		// GracefulStop waits for RPCs in flight; Stop, after the grace,
		// ends any a client keeps open.
		force := time.AfterFunc(grace, gs.Stop)
		gs.GracefulStop()
		force.Stop()
	}
	sctx, cancel := context.WithTimeout(context.Background(), grace)
	defer cancel()
	for _, hs := range servers {
		_ = hs.Shutdown(sctx) // requests in flight finish within the grace
		_ = hs.Close()        // then whatever is left is closed
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.rec.Window = opts.Now().Sub(start)
	if span := r.last.Sub(r.first); span > 0 {
		r.rec.Window = span
	}
	return r.rec
}

// wait blocks until a stop condition holds.
func (r *recorder) wait(ctx context.Context, opts Options) {
	var timeout, idle <-chan time.Time
	if opts.Duration > 0 {
		t := time.NewTimer(opts.Duration)
		defer t.Stop()
		timeout = t.C
	}
	var idleTimer *time.Timer
	if opts.Inactivity > 0 {
		idleTimer = time.NewTimer(opts.Inactivity)
		defer idleTimer.Stop()
		idle = idleTimer.C
	}
	for {
		select {
		case <-ctx.Done():
			return
		case <-r.full:
			return
		case <-r.stop:
			return
		case <-timeout:
			return
		case <-idle:
			return
		case <-r.activity:
			if idleTimer != nil {
				idleTimer.Reset(opts.Inactivity)
			}
		}
	}
}

// admin serves GET /health (200 once listening, for readiness checks
// instead of sleeps) and POST /stop (ends the recording), like Weaver's
// live-check admin port.
func (r *recorder) admin() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) {
		r.mu.Lock()
		n := r.total
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"state":"recording","records":%d}`+"\n", n)
	})
	mux.HandleFunc("POST /stop", func(w http.ResponseWriter, _ *http.Request) {
		r.stopOnce.Do(func() { close(r.stop) })
		r.mu.Lock()
		n := r.total
		r.mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"state":"stopping","records":%d}`+"\n", n)
	})
	return mux
}

type logsServer struct {
	plogotlp.UnimplementedGRPCServer
	r *recorder
}

func (s *logsServer) Export(_ context.Context, req plogotlp.ExportRequest) (plogotlp.ExportResponse, error) {
	s.r.add(fixture.Data{Signal: fixture.Logs, Logs: req.Logs()})
	return plogotlp.NewExportResponse(), nil
}

type tracesServer struct {
	ptraceotlp.UnimplementedGRPCServer
	r *recorder
}

func (s *tracesServer) Export(_ context.Context, req ptraceotlp.ExportRequest) (ptraceotlp.ExportResponse, error) {
	s.r.add(fixture.Data{Signal: fixture.Traces, Traces: req.Traces()})
	return ptraceotlp.NewExportResponse(), nil
}

type metricsServer struct {
	pmetricotlp.UnimplementedGRPCServer
	r *recorder
}

func (s *metricsServer) Export(_ context.Context, req pmetricotlp.ExportRequest) (pmetricotlp.ExportResponse, error) {
	s.r.add(fixture.Data{Signal: fixture.Metrics, Metrics: req.Metrics()})
	return pmetricotlp.NewExportResponse(), nil
}

// decode turns an OTLP/HTTP body into pdata and the encoded response.
type decoder func(body []byte, json bool) (fixture.Data, []byte, error)

var decoders = map[string]decoder{
	"/v1/logs": func(body []byte, json bool) (fixture.Data, []byte, error) {
		req := plogotlp.NewExportRequest()
		if err := unmarshal(req.UnmarshalJSON, req.UnmarshalProto, body, json); err != nil {
			return fixture.Data{}, nil, err
		}
		return fixture.Data{Signal: fixture.Logs, Logs: req.Logs()}, response(plogotlp.NewExportResponse(), json), nil
	},
	"/v1/traces": func(body []byte, json bool) (fixture.Data, []byte, error) {
		req := ptraceotlp.NewExportRequest()
		if err := unmarshal(req.UnmarshalJSON, req.UnmarshalProto, body, json); err != nil {
			return fixture.Data{}, nil, err
		}
		return fixture.Data{Signal: fixture.Traces, Traces: req.Traces()}, response(ptraceotlp.NewExportResponse(), json), nil
	},
	"/v1/metrics": func(body []byte, json bool) (fixture.Data, []byte, error) {
		req := pmetricotlp.NewExportRequest()
		if err := unmarshal(req.UnmarshalJSON, req.UnmarshalProto, body, json); err != nil {
			return fixture.Data{}, nil, err
		}
		return fixture.Data{Signal: fixture.Metrics, Metrics: req.Metrics()}, response(pmetricotlp.NewExportResponse(), json), nil
	},
}

func unmarshal(fromJSON, fromProto func([]byte) error, body []byte, json bool) error {
	if json {
		return fromJSON(body)
	}
	return fromProto(body)
}

type marshaler interface {
	MarshalJSON() ([]byte, error)
	MarshalProto() ([]byte, error)
}

// response encodes an empty export response; that cannot fail.
func response(m marshaler, json bool) []byte {
	var b []byte
	if json {
		b, _ = m.MarshalJSON()
	} else {
		b, _ = m.MarshalProto()
	}
	return b
}

func (r *recorder) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		dec, ok := decoders[req.URL.Path]
		if !ok {
			http.NotFound(w, req)
			return
		}
		if req.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		ct := strings.TrimSpace(strings.SplitN(req.Header.Get("Content-Type"), ";", 2)[0])
		var json bool
		switch ct {
		case "application/json":
			json = true
		case "application/x-protobuf":
		default:
			http.Error(w, fmt.Sprintf("unsupported content type %q", ct), http.StatusUnsupportedMediaType)
			return
		}
		b, err := io.ReadAll(req.Body) // confighttp decompressed and size limited it
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		d, resp, err := dec(b, json)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		r.add(d)
		w.Header().Set("Content-Type", ct)
		_, _ = w.Write(resp)
	})
}
