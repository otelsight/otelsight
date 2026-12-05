package fixture

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// Named is a parsed fixture file.
type Named struct {
	Name     string
	Signal   Signal
	Payloads []Payload
	Volume   *Volume // measured by otelsight record, when the fixture has a volume file
	// Synthetic marks a sample otelsight init wrote: made-up data, to be
	// replaced with real traffic.
	Synthetic bool
}

// SyntheticMarker starts every sample fixture otelsight init writes.
const SyntheticMarker = "# otelsight: synthetic sample"

// Provenance says where a fixture's data came from: a synthetic sample,
// recorded or captured (with the day, when known), or curated by hand.
func (n Named) Provenance() string {
	switch {
	case n.Synthetic:
		return "synthetic"
	case n.Volume == nil:
		return "curated"
	}
	s := "recorded"
	if n.Volume.Source == "capture" {
		s = "captured"
	}
	if n.Volume.RecordedAt != "" {
		s += " " + n.Volume.RecordedAt
	}
	return s
}

// Age is how many whole days before today the fixture was recorded or
// captured, and false when the day is unknown (curated, synthetic, or an
// older volume file).
func (n Named) Age(today time.Time) (int, bool) {
	if n.Synthetic || n.Volume == nil || n.Volume.RecordedAt == "" {
		return 0, false
	}
	at, err := time.Parse(time.DateOnly, n.Volume.RecordedAt)
	if err != nil {
		return 0, false
	}
	y, m, d := today.UTC().Date()
	days := int(time.Date(y, m, d, 0, 0, 0, 0, time.UTC).Sub(at).Hours() / 24)
	return max(days, 0), true
}

// Glob reads every fixture file matching pattern, sorted by path.
func Glob(pattern string) ([]Named, error) {
	paths, err := filepath.Glob(pattern)
	if err != nil {
		return nil, fmt.Errorf("fixtures %q: %w", pattern, err)
	}
	var kept []string
	for _, p := range paths {
		if !strings.HasSuffix(p, VolumeSuffix) { // a fixture's volume file, not a fixture
			kept = append(kept, p)
		}
	}
	paths = kept
	if len(paths) == 0 {
		return nil, fmt.Errorf("fixtures %q: no file matches", pattern)
	}
	sort.Strings(paths)
	out := make([]Named, 0, len(paths))
	for _, p := range paths {
		ps, err := ReadFile(p)
		if err != nil {
			return nil, err
		}
		v, err := ReadVolume(p)
		if err != nil {
			return nil, err
		}
		out = append(out, Named{Name: p, Signal: ps[0].Signal, Payloads: ps, Volume: v, Synthetic: synthetic(p)})
	}
	return out, nil
}

// synthetic reports whether the file at p starts with SyntheticMarker. Only
// the first bytes are read; a file that just read fine is readable.
func synthetic(p string) bool {
	f, _ := os.Open(p)
	defer f.Close()
	b := make([]byte, len(SyntheticMarker))
	n, _ := io.ReadFull(f, b)
	return string(b[:n]) == SyntheticMarker
}

// Filter keeps the records for which keep returns true, given each record's
// index in Records order. Empty scopes, metrics and resources are dropped
// by a later Normalize.
func (d Doc) Filter(keep func(i int) bool) Doc {
	sh := shapes[d.Signal]
	i := 0
	filter := func(items []any) []any {
		out := []any{}
		for _, it := range items {
			if keep(i) {
				out = append(out, it)
			}
			i++
		}
		return out
	}
	for _, r := range list(d.Root[sh.resource]) {
		for _, s := range list(r.(map[string]any)[sh.scope]) {
			sm := s.(map[string]any)
			if d.Signal != Metrics {
				sm[sh.leaf] = filter(list(sm[sh.leaf]))
				continue
			}
			for _, m := range list(sm[sh.leaf]) {
				_, data := metricData(m.(map[string]any))
				data["dataPoints"] = filter(list(data["dataPoints"]))
			}
		}
	}
	return d
}

// Concat merges docs of one signal into one doc, without normalizing.
func Concat(sig Signal, docs ...Doc) Doc {
	sh := shapes[sig]
	var all []any
	for _, d := range docs {
		all = append(all, list(d.Root[sh.resource])...)
	}
	if all == nil {
		all = []any{}
	}
	return Doc{Signal: sig, Root: map[string]any{sh.resource: all}}
}

// Empty is a doc without records.
func Empty(sig Signal) Doc { return Concat(sig) }
