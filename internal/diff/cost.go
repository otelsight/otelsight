package diff

import (
	"sort"
	"strings"

	"github.com/paulojmdias/pipetest/internal/config"
	"github.com/paulojmdias/pipetest/internal/fixture"
	"github.com/paulojmdias/pipetest/internal/human"
)

// Cost estimates what a pipeline's output costs to ship and store.
type Cost struct {
	// PerGB is the price of one GB (10^9 bytes) of OTLP output. Zero turns
	// the cost model off.
	PerGB float64 `json:"per_gb"`
	// VolumeFactor is how many times a month of production traffic is larger
	// than the fixtures. Zero means: the volume `pipetest record` measured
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
	Exporters map[string]float64 `json:"exporter_prices,omitempty"`
	// Basis says where the volume came from, for reports.
	Basis string `json:"basis,omitempty"`
	// InputBytes is the OTLP size of every fixture's input: the sample the
	// volume scales.
	InputBytes int `json:"input_bytes,omitempty"`
}

// Enabled reports whether a price is set.
func (c Cost) Enabled() bool { return c.PerGB > 0 }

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

// Monthly is the estimated monthly cost of bytes of fixture output.
func (c Cost) Monthly(bytes int) float64 { return c.MonthlyFor(bytes, "", nil) }

// MonthlyFor is Monthly for the output of a fixture of a signal, with its
// measured volume if any.
func (c Cost) MonthlyFor(bytes int, sig fixture.Signal, v *fixture.Volume) float64 {
	if !c.Enabled() {
		return 0
	}
	return c.monthlyBytes(bytes, sig, v) / 1e9 * c.PerGB
}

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
		c.Basis = "the traffic volume pipetest record measured"
	default:
		c.Basis = "the volume pipetest record measured where recorded, 1x the fixture elsewhere"
	}
	return c
}

// pricing is the price per GB of a pipeline's output, summed over the
// exporters that ship it (each sends its own copy), and their names.
// Connectors ship nothing: their output is priced in the pipelines they
// feed. A pipeline with no exporters at all (a partial config) counts once.
func (c Cost) pricing(cfg *config.Collector, p config.Pipeline) (float64, []string) {
	if len(p.Exporters) == 0 {
		return c.PerGB, nil
	}
	price := 0.0
	var names []string
	for _, id := range p.Exporters {
		if _, ok := cfg.Connectors[id]; ok {
			continue
		}
		names = append(names, id.String())
		if !c.Enabled() {
			continue
		}
		switch v, ok := c.Exporters[id.String()]; {
		case ok:
			price += v
		default:
			if v, ok := c.Exporters[id.Type().String()]; ok {
				price += v
			} else {
				price += c.PerGB
			}
		}
	}
	sort.Strings(names)
	return price, names
}

// joinAnd lists words as prose: a, b and c.
func joinAnd(words []string) string {
	if len(words) == 1 {
		return words[0]
	}
	return strings.Join(words[:len(words)-1], ", ") + " and " + words[len(words)-1]
}
