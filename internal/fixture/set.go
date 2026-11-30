package fixture

import (
	"fmt"
	"path/filepath"
	"sort"
	"strings"
)

// Named is a parsed fixture file.
type Named struct {
	Name     string
	Signal   Signal
	Payloads []Payload
	Volume   *Volume // measured by otelsight record, when the fixture has a volume file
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
		out = append(out, Named{Name: p, Signal: ps[0].Signal, Payloads: ps, Volume: v})
	}
	return out, nil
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
