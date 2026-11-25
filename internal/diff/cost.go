package diff

// Cost estimates what a pipeline's output costs to ship and store.
type Cost struct {
	// PerGB is the price of one GB (10^9 bytes) of OTLP output. Zero turns
	// the cost model off.
	PerGB float64 `json:"per_gb"`
	// VolumeFactor is how many times a month of production traffic is
	// larger than the fixtures.
	VolumeFactor float64 `json:"volume_factor"`
}

// Enabled reports whether a price is set.
func (c Cost) Enabled() bool { return c.PerGB > 0 }

// Monthly is the estimated monthly cost of bytes of fixture output.
func (c Cost) Monthly(bytes int) float64 {
	if !c.Enabled() {
		return 0
	}
	return float64(bytes) * c.VolumeFactor / 1e9 * c.PerGB
}
