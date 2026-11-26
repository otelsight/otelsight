package diff

import "github.com/paulojmdias/pipetest/internal/fixture"

// Cost estimates what a pipeline's output costs to ship and store.
type Cost struct {
	// PerGB is the price of one GB (10^9 bytes) of OTLP output. Zero turns
	// the cost model off.
	PerGB float64 `json:"per_gb"`
	// VolumeFactor is how many times a month of production traffic is larger
	// than the fixtures. Zero means: the volume `pipetest record` measured
	// for each fixture, or 1 for fixtures without one.
	VolumeFactor float64 `json:"volume_factor"`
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
