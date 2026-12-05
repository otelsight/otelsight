// Package scaffold writes a starter test file for a Collector config: one
// snapshot test per entry pipeline, fed by a small compact fixture.
package scaffold

import (
	"context"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"go.opentelemetry.io/collector/pipeline"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/lint"
)

// Skipped is a pipeline init wrote no test for, and why.
type Skipped struct {
	Pipeline string
	Reason   string
}

// Result is a generated test file.
type Result struct {
	YAML    []byte
	Tests   int
	Skipped []Skipped
	// Fixtures are the same samples as compact fixture files, one per
	// signal tested, by file name (logs.yaml): what otelsight diff reads.
	Fixtures map[string][]byte
}

// samples are the inline fixtures, per signal: a few typical records to
// replace with your own. They use documentation values only.
var samples = map[pipeline.Signal]string{
	pipeline.SignalLogs: `      resource: { service.name: checkout, k8s.namespace.name: shop }
      logs:
        - { body: GET /api/orders 200, severity: INFO, attributes: { url.path: /api/orders, http.response.status_code: 200 } }
        - { body: payment failed, severity: ERROR, attributes: { error.type: timeout } }
        - { body: GET /healthz, severity: DEBUG, attributes: { url.path: /healthz } }
`,
	pipeline.SignalTraces: `      resource: { service.name: checkout, k8s.namespace.name: shop }
      spans:
        - { name: GET /api/orders, kind: server, duration: 12ms, attributes: { http.route: /api/orders, http.response.status_code: 200 } }
        - { name: POST /api/pay, kind: server, status: error, duration: 950ms, attributes: { http.route: /api/pay, http.response.status_code: 503 } }
        - { name: SELECT orders, kind: client, duration: 3ms, attributes: { db.system.name: postgresql } }
`,
	pipeline.SignalMetrics: `      resource: { service.name: checkout, k8s.namespace.name: shop }
      metrics:
        - { name: http.server.active_requests, type: sum, monotonic: false, value: 4 }
        - { name: http.server.request.duration, type: histogram, unit: s, points: [ { count: 3, sum: 0.6, bounds: [0.1, 0.5], buckets: [1, 1, 1], attributes: { http.route: /api/orders } } ] }
        - { name: process.cpu.utilization, value: 0.42 }
`,
}

// Generate builds the test file for cfg, whose path relative to the test
// file is configPath. Entry pipelines (with a receiver that is not a
// connector) get a test; one otelsight cannot build is skipped with its error.
func Generate(ctx context.Context, cfg *config.Collector, configPath string, reg engine.Registry) Result {
	var b strings.Builder
	fmt.Fprintf(&b, "# yaml-language-server: $schema=https://raw.githubusercontent.com/otelsight/otelsight/main/schema/otelsight.schema.json\n")
	fmt.Fprintf(&b, "# Written by otelsight init. Replace each data: with records like your services send\n")
	fmt.Fprintf(&b, "# (or capture real ones: otelsight capture / record), add expect: checks, then\n")
	fmt.Fprintf(&b, "# otelsight run --update and review the golden files.\n")
	fmt.Fprintf(&b, "config: %s\ntests:\n", strconv.Quote(configPath))
	r := Result{Fixtures: map[string][]byte{}}
	names := cfg.PipelineNames()
	sort.Strings(names)
	// One sample per signal, seeded with what every entry pipeline of it reads,
	// so the test file and the fixture files hold the same records.
	keys := map[pipeline.Signal][]lint.Key{}
	for _, name := range names {
		p, _ := cfg.Pipeline(name) // names come from the config
		if entry(cfg, p) {
			keys[p.ID.Signal()] = append(keys[p.ID.Signal()], lint.Keys(cfg, name)...)
		}
	}
	for _, name := range names {
		p, _ := cfg.Pipeline(name) // names come from the config
		if !entry(cfg, p) {
			continue
		}
		if _, err := engine.Build(ctx, cfg, name, reg); err != nil {
			r.Skipped = append(r.Skipped, Skipped{Pipeline: name, Reason: err.Error()})
			continue
		}
		golden := "golden/" + strings.ReplaceAll(name, "/", "-") + ".json"
		fmt.Fprintf(&b, "  - name: %s\n    pipeline: %s\n    data:\n%s    snapshot: %s\n",
			strconv.Quote(name+" output is stable"), strconv.Quote(name), seeded(p.ID.Signal(), keys[p.ID.Signal()]), strconv.Quote(golden))
		r.Tests++
		sig := p.ID.Signal()
		r.Fixtures[sig.String()+".yaml"] = []byte("# Written by otelsight init: sample " + sig.String() + " to replace with your own.\n" +
			strings.ReplaceAll(strings.TrimPrefix(seeded(sig, keys[sig]), "      "), "\n      ", "\n"))
	}
	r.YAML = []byte(b.String())
	return r
}

// seedRecords are the records that carry the seeded keys, per signal: %s
// is their attributes and resource.
var seedRecords = map[pipeline.Signal]string{
	pipeline.SignalLogs:    "        - { body: seeded from the config, severity: INFO%s }\n",
	pipeline.SignalTraces:  "        - { name: seeded from the config, kind: server, duration: 5ms%s }\n",
	pipeline.SignalMetrics: "        - { name: otelsight.seeded, value: 1%s }\n",
}

// maxSeeds caps the seeded records: one per literal a key is compared to.
const maxSeeds = 3

// seeded is the sample of a signal plus records that carry the resource and
// record attributes the config reads, one record per literal value (at most
// maxSeeds), so a filter or a route on a value has a record to act on and
// the plain samples still reach the output. Scope keys are left out.
func seeded(sig pipeline.Signal, keys []lint.Key) string {
	sample := samples[sig]
	seen := map[string]bool{}
	var use []lint.Key
	n := 0
	for _, k := range keys {
		id := string(k.Level) + "\x00" + k.Key
		// A key the sample already carries needs no seed unless a literal is compared.
		if seen[id] || k.Level == fixture.ScopeLevel || (len(k.Values) == 1 && k.Values[0] == lint.Example && strings.Contains(sample, " "+k.Key+": ")) {
			continue
		}
		seen[id] = true
		use = append(use, k)
		n = max(n, min(len(k.Values), maxSeeds))
	}
	for i := range n {
		var attrs, res []string
		for _, k := range use {
			kv := pair(k.Key, k.Values[min(i, len(k.Values)-1)])
			if k.Level == fixture.ResourceLevel {
				res = append(res, kv)
			} else {
				attrs = append(attrs, kv)
			}
		}
		var extra string
		if len(attrs) > 0 {
			extra += ", attributes: { " + strings.Join(attrs, ", ") + " }"
		}
		if len(res) > 0 {
			extra += ", resource: { " + strings.Join(res, ", ") + " }"
		}
		sample += fmt.Sprintf(seedRecords[sig], extra)
	}
	return sample
}

// pair renders key: value in a YAML flow map, both quoted.
func pair(k, v string) string {
	return strconv.Quote(k) + ": " + strconv.Quote(v)
}

// entry reports whether a pipeline takes data from outside: a pipeline fed
// only by connectors is tested through the pipeline upstream of it.
func entry(cfg *config.Collector, p config.Pipeline) bool {
	if len(p.Receivers) == 0 {
		return true
	}
	for _, id := range p.Receivers {
		if _, ok := cfg.Connectors[id]; !ok {
			return true
		}
	}
	return false
}
