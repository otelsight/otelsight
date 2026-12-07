package cli

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/otelsight/otelsight/internal/diff"
)

func TestExporterPrices(t *testing.T) {
	if p, err := exporterPrices(nil); p != nil || err != nil {
		t.Errorf("none: %v %v", p, err)
	}
	got, err := exporterPrices([]string{
		"awss3/archive=$0.02, debug=0",
		"otlp_grpc=ingest:0.50/10TB:0.30/50TB:0.25,egress:0.09,unit:GiB",
		"awss3=storage:0.023,retention:90d,requests:0.005,unit:gb",
		"prw=series:0/10k:0.10/1M:0.05,storage:0.1,retention:36h",
		"kafka=requests:0/1K:0.01/2B:0.001",
	})
	if err != nil {
		t.Fatal(err)
	}
	const gib = 1 << 30
	want := map[string]diff.Price{
		"awss3/archive": {Ingest: diff.Flat(0.02)},
		"debug":         {Ingest: diff.Flat(0)},
		"otlp_grpc": {
			Ingest: diff.Rate{{Upto: 1e13 / gib, Price: 0.5}, {Upto: 5e13 / gib, Price: 0.3}, {Price: 0.25}},
			Egress: diff.Flat(0.09), GiB: true,
		},
		"awss3": {Storage: diff.Flat(0.023), Retention: 90 * 24, Requests: diff.Flat(0.005)},
		"prw":   {Series: diff.Rate{{Upto: 10, Price: 0}, {Upto: 1000, Price: 0.1}, {Price: 0.05}}, Storage: diff.Flat(0.1), Retention: 36},
		"kafka": {Requests: diff.Rate{{Upto: 1, Price: 0}, {Upto: 2e6, Price: 0.01}, {Price: 0.001}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got  %+v\nwant %+v", got, want)
	}
	for _, tc := range []struct{ in, err string }{
		{"ingest:1", `--exporter-cost "ingest:1": want <exporter>=`},
		{"=1", `--exporter-cost "=1"`},
		{"a=cheap,b=1", `--exporter-cost a: "cheap"`},
		{"a=ingest:1,oops", `--exporter-cost a: "oops": want`},
		{"a=ingest:1,ingest:2", "--exporter-cost a: ingest is given twice"},
		{"a=ingest:1,unit:TB", `unit "TB": want GB or GiB`},
		{"a=storage:1,retention:soon", `retention "soon": want a duration`},
		{"a=storage:1,retention:0d", `retention "0d"`},
		{"a=storage:1,retention:-1h", `retention "-1h"`},
		{"a=storage:1", "storage needs retention"},
		{"a=retention:30d", "retention needs a storage price"},
		{"a=egress:x", `--exporter-cost a: egress: "x": want a price, or tiers`},
		{"a=ingest:1/10TB", `ingest: tier "10TB": want <limit>:<price>`},
		{"a=ingest:1/lots:0.5", `tier "lots:0.5"`},
		{"a=ingest:1/10TB:x", `tier "10TB:x"`},
		{"a=ingest:1/10TB:0.5/5TB:0.2", `tier "5TB:0.2": limits must grow`},
		{"a=series:1/many:0.5", `series: tier "many:0.5"`},
		{"a=series:1/-5:0.5", `tier "-5:0.5"`},
		{"a=cpu:1", `unknown part "cpu"`},
		{"a=NaN", `a: "NaN"`},
		{"a=ingest:Inf", "ingest"},
		{"a=storage:1,retention:Infd", `retention "Infd"`},
		{"a=series:1/Inf:0.5", `tier "Inf:0.5"`},
	} {
		if _, err := exporterPrices([]string{tc.in}); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: %v, want %q", tc.in, err, tc.err)
		}
	}
}

// Prices and volumes are finite and non-negative: NaN or Inf would break
// every cost and the JSON report, and a negative one turn the model off.
func TestDiffBadNumbers(t *testing.T) {
	dir := example(t)
	common := []string{
		"diff", "--config", filepath.Join(dir, "collector.yaml"), "--base-config", filepath.Join(dir, "collector.yaml"),
		"--fixtures", filepath.Join(dir, "fixtures", "*.otlp.json"), "--format", "json",
	}
	for _, tc := range [][]string{
		{"--cost-per-gb", "Inf"},
		{"--cost-per-gb", "NaN"},
		{"--cost-per-gb", "-1"},
		{"--volume-factor", "NaN"},
		{"--volume-factor", "-2"},
		{"--volume-factor", "Inf"},
	} {
		otelsight(t, append(append([]string{}, common...), tc...)...).want(t, 2, tc[0], "want a finite, non-negative number")
	}
}
