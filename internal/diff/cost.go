package diff

import (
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
	// Basis says where the volume came from, for reports.
	Basis string `json:"basis,omitempty"`
}

// Enabled reports whether a price is set.
func (c Cost) Enabled() bool { return c.PerGB > 0 }

// factor is the volume factor for a fixture: the explicit one, else the
// measured one, else 1.
func (c Cost) factor(v *fixture.Volume) float64 {
	if c.VolumeFactor > 0 {
		return c.VolumeFactor
	}
	if v != nil && v.Factor() > 0 {
		return v.Factor()
	}
	return 1
}

// Monthly is the estimated monthly cost of bytes of fixture output.
func (c Cost) Monthly(bytes int) float64 { return c.MonthlyFor(bytes, nil) }

// MonthlyFor is Monthly for the output of a fixture with a measured volume.
func (c Cost) MonthlyFor(bytes int, v *fixture.Volume) float64 {
	if !c.Enabled() {
		return 0
	}
	return float64(bytes) * c.factor(v) / 1e9 * c.PerGB
}

// basis describes the volume for reports.
func (c Cost) basis() string {
	if c.Basis != "" {
		return c.Basis
	}
	return times(c.factor(nil)) + " the fixture volume"
}

// withBasis sets Basis from the fixtures when the volume is not explicit.
func (c Cost) withBasis(fixtures []fixture.Named) Cost {
	if c.VolumeFactor > 0 {
		return c
	}
	if c.MonthlyInput > 0 {
		in := 0
		for _, f := range fixtures {
			ds, _ := fixture.DecodeAll(f.Payloads) // payloads came from Parse, so they decode
			for _, d := range ds {
				in += d.ProtoSize()
			}
		}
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
