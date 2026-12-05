package diff

import (
	"fmt"
	"sort"
	"strings"

	"go.opentelemetry.io/collector/component"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/fixture"
	"github.com/otelsight/otelsight/internal/human"
)

// Cost estimates what a pipeline's output costs to ship and store.
type Cost struct {
	// PerGB is the price of one GB (10^9 bytes) of OTLP output, for every
	// exporter without a price of its own.
	PerGB float64 `json:"per_gb"`
	// VolumeFactor is how many times a month of production traffic is larger
	// than the fixtures. Zero means: the volume `otelsight record` measured
	// for each fixture, or 1 for fixtures without one.
	VolumeFactor float64 `json:"volume_factor"`
	// MonthlyInput is how many bytes of OTLP the pipelines receive a month.
	// When set (and VolumeFactor is not), the fixtures stand for that traffic:
	// the factor is MonthlyInput over the fixtures' own input bytes.
	MonthlyInput float64 `json:"monthly_input_bytes,omitempty"`
	// MonthlyInputBy is MonthlyInput per signal (logs, traces, metrics): each
	// signal's fixtures stand for that signal's traffic.
	MonthlyInputBy map[string]float64 `json:"monthly_input_bytes_by_signal,omitempty"`
	// SignalFactors are the volume factors MonthlyInputBy gives, per signal.
	SignalFactors map[string]float64 `json:"signal_factors,omitempty"`
	// Exporters prices some exporters differently from PerGB, by ID
	// (`awss3/archive`) or type (`awss3`); the ID wins.
	Exporters map[string]Price `json:"exporter_prices,omitempty"`
	// Basis says where the volume came from, for reports.
	Basis string `json:"basis,omitempty"`
	// InputBytes is the OTLP size of every fixture's input: the sample the
	// volume scales.
	InputBytes int `json:"input_bytes,omitempty"`
}

// Price is how one exporter's destination bills: each component is a rate
// times a monthly quantity, and components without a rate cost nothing.
type Price struct {
	Ingest Rate `json:"ingest,omitempty"` // per GB of OTLP shipped (protobuf, uncompressed)
	// Storage is per GB-month stored: a month of output kept Retention hours.
	Storage   Rate    `json:"storage,omitempty"`
	Retention float64 `json:"retention_hours,omitempty"`
	// Egress is per GB on the wire: the output compressed with the
	// exporter's compression.
	Egress   Rate `json:"egress,omitempty"`
	Requests Rate `json:"requests,omitempty"` // per 1,000 export requests
	Series   Rate `json:"series,omitempty"`   // per 1,000 metric series out
	GiB      bool `json:"gib,omitempty"`      // the GB above are GiB (2^30 bytes)
}

// Tier is one band of a tiered rate: Price per unit up to Upto units a month
// (counted from zero, not from the band before). Upto is 0 on the last band.
type Tier struct {
	Upto  float64 `json:"up_to,omitempty"`
	Price float64 `json:"price"`
}

// Rate is a unit price: one tier for a flat price, several for volume tiers
// (a first tier at 0 is a free allowance).
type Rate []Tier

// Flat is a rate without tiers.
func Flat(price float64) Rate { return Rate{{Price: price}} }

// of is the monthly amount for quantity q at this rate.
func (r Rate) of(q float64) float64 {
	total, from := 0.0, 0.0
	for i, t := range r {
		if i == len(r)-1 || q <= t.Upto {
			return total + (q-from)*t.Price
		}
		total += (t.Upto - from) * t.Price
		from = t.Upto
	}
	return 0
}

// Component is one priced part of a pipeline's monthly cost.
type Component struct {
	Exporter string  `json:"exporter,omitempty"` // empty: a pipeline without exporters
	Name     string  `json:"name"`               // ingest, storage, egress, requests or series
	Quantity float64 `json:"quantity"`
	Unit     string  `json:"unit"` // GB, GiB, GB-month, GiB-month, 1k requests, 1k series
	Monthly  float64 `json:"cost_per_month"`
}

// usage is what one exporter of a pipeline ships a month: the quantities
// its Price applies to.
type usage struct {
	exporter string
	price    Price
	bytes    float64 // OTLP protobuf
	wire     float64 // compressed as the exporter sends it
	requests float64
	series   int
}

// DefaultBatch is the exporter batch size when sending_queue::batch does not
// set min_size: the Collector's default, 8192 items.
const DefaultBatch = 8192

// Enabled reports whether a price is set.
func (c Cost) Enabled() bool { return c.PerGB > 0 || len(c.Exporters) > 0 }

// factor is the volume factor for a fixture of a signal: the explicit one,
// else its signal's, else the measured one, else 1.
func (c Cost) factor(sig fixture.Signal, v *fixture.Volume) float64 {
	if c.VolumeFactor > 0 {
		return c.VolumeFactor
	}
	if f, ok := c.SignalFactors[string(sig)]; ok {
		return f
	}
	if v != nil && v.Factor() > 0 {
		return v.Factor()
	}
	return 1
}

// monthlyBytes is how many bytes a month bytes of a fixture's output stand
// for.
func (c Cost) monthlyBytes(bytes int, sig fixture.Signal, v *fixture.Volume) float64 {
	return float64(bytes) * c.factor(sig, v)
}

// Monthly is the estimated monthly cost of bytes of fixture output at PerGB.
func (c Cost) Monthly(bytes int) float64 { return c.monthlyBytes(bytes, "", nil) / 1e9 * c.PerGB }

// basis describes the volume for reports.
func (c Cost) basis() string {
	if c.Basis != "" {
		return c.Basis
	}
	return times(c.factor("", nil)) + " the fixture volume"
}

// withBasis sets Basis from the fixtures when the volume is not explicit.
func (c Cost) withBasis(fixtures []fixture.Named) Cost {
	in := map[string]int{}
	total := 0
	for _, f := range fixtures {
		ds, _ := fixture.DecodeAll(f.Payloads) // payloads came from Parse, so they decode
		for _, d := range ds {
			in[string(f.Signal)] += d.ProtoSize()
			total += d.ProtoSize()
		}
	}
	c.InputBytes = total
	if c.VolumeFactor > 0 {
		return c
	}
	if len(c.MonthlyInputBy) > 0 {
		c.SignalFactors = map[string]float64{}
		var parts, rest []string
		for _, sig := range []string{"logs", "traces", "metrics"} {
			v, set := c.MonthlyInputBy[sig]
			switch {
			case set && in[sig] > 0:
				c.SignalFactors[sig] = v / float64(in[sig])
				parts = append(parts, human.Bytes(v)+" of OTLP "+sig)
			case in[sig] > 0:
				rest = append(rest, sig)
			}
		}
		if len(parts) > 0 {
			c.Basis = joinAnd(parts) + " received a month"
			if len(rest) > 0 {
				c.Basis += " (" + joinAnd(rest) + ": the measured volume, else 1x the fixtures)"
			}
			return c
		}
		c.SignalFactors = nil // no fixture of a signal with a volume: as if none were given
	}
	if c.MonthlyInput > 0 {
		in := total
		if in > 0 {
			c.VolumeFactor = c.MonthlyInput / float64(in)
			c.Basis = human.Bytes(c.MonthlyInput) + " of OTLP input a month"
			return c
		}
	}
	measured := 0
	for _, f := range fixtures {
		if f.Volume != nil && f.Volume.Factor() > 0 {
			measured++
		}
	}
	switch {
	case measured == 0:
	case measured == len(fixtures):
		c.Basis = "the traffic volume otelsight record measured"
	default:
		c.Basis = "the volume otelsight record measured where recorded, 1x the fixture elsewhere"
	}
	return c
}

// shippers are the exporters that ship a pipeline's output, each its own
// copy, sorted. Connectors ship nothing: their output is priced in the
// pipelines they feed.
func shippers(cfg *config.Collector, p config.Pipeline) []component.ID {
	var out []component.ID
	for _, id := range p.Exporters {
		if _, ok := cfg.Connectors[id]; !ok {
			out = append(out, id)
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].String() < out[j].String() })
	return out
}

// price is an exporter's Price: by ID, else by type, else PerGB of ingest.
func (c Cost) price(id component.ID) Price {
	if p, ok := c.Exporters[id.String()]; ok {
		return p
	}
	if p, ok := c.Exporters[id.Type().String()]; ok {
		return p
	}
	return Price{Ingest: Flat(c.PerGB)}
}

// compression is the codec an exporter sends with: its `compression`, else
// gzip for the OTLP exporters (their default), else none.
func compression(id component.ID, cfg map[string]any) string {
	if v, ok := cfg["compression"].(string); ok {
		return v
	}
	switch id.Type().String() {
	case "otlp", "otlp_grpc", "otlphttp", "otlp_http":
		return "gzip"
	}
	return "none"
}

// batch is an exporter's batch size and whether it counts bytes:
// sending_queue::batch::min_size with its sizer (the queue's, else items).
func batch(cfg map[string]any) (size float64, bytes bool) {
	q, _ := cfg["sending_queue"].(map[string]any)
	b, _ := q["batch"].(map[string]any)
	sizer, _ := b["sizer"].(string)
	if sizer == "" {
		sizer, _ = q["sizer"].(string)
	}
	switch n := b["min_size"].(type) {
	case int:
		size = float64(n)
	case int64:
		size = float64(n)
	case uint64:
		size = float64(n)
	case float64:
		size = n
	}
	if size <= 0 {
		return DefaultBatch, false
	}
	return size, sizer == "bytes"
}

// quantities are the components a usage is billed on, with their units.
func (u *usage) quantities() []Component {
	gb, unit := 1e9, "GB"
	if u.price.GiB {
		gb, unit = 1<<30, "GiB"
	}
	var out []Component
	add := func(name string, r Rate, q float64, unit string) {
		if len(r) > 0 {
			out = append(out, Component{Exporter: u.exporter, Name: name, Quantity: q, Unit: unit})
		}
	}
	add("ingest", u.price.Ingest, u.bytes/gb, unit)
	add("storage", u.price.Storage, u.bytes/gb*u.price.Retention/fixture.Month.Hours(), unit+"-month")
	add("egress", u.price.Egress, u.wire/gb, unit)
	add("requests", u.price.Requests, u.requests/1000, "1k requests")
	add("series", u.price.Series, float64(u.series)/1000, "1k series")
	return out
}

func (r Price) rate(name string) Rate {
	return map[string]Rate{"ingest": r.Ingest, "storage": r.Storage, "egress": r.Egress, "requests": r.Requests, "series": r.Series}[name]
}

// settle prices the usage of every side together: an exporter's tiers apply
// to its quantity over all pipelines, and each pipeline pays its share at the
// blended rate. It sets each side's Cost and Components.
func settle(sides []*Side) {
	key := func(c Component) string { return c.Exporter + "\x00" + c.Name }
	totals := map[string]float64{}
	rates := map[string]Rate{}
	for _, s := range sides {
		for i := range s.usage {
			u := &s.usage[i]
			for _, c := range u.quantities() {
				totals[key(c)] += c.Quantity
				rates[key(c)] = u.price.rate(c.Name)
			}
		}
	}
	for _, s := range sides {
		s.Cost, s.Components = 0, nil
		for i := range s.usage {
			for _, c := range s.usage[i].quantities() {
				if t := totals[key(c)]; t > 0 {
					c.Monthly = c.Quantity * rates[key(c)].of(t) / t
				}
				s.Cost += c.Monthly
				s.Components = append(s.Components, c)
			}
		}
	}
}

// joinAnd lists words as prose: a, b and c.
func joinAnd(words []string) string {
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}

// unmeasured is the note for an exporter whose compression otelsight cannot
// reproduce: its egress is priced on uncompressed bytes.
func unmeasured(id component.ID, codec string) string {
	return fmt.Sprintf("exporter %s: compression %q is not measured; its egress is priced on uncompressed bytes", id, codec)
}
