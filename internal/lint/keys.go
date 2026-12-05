package lint

import (
	"regexp"
	"slices"
	"sort"

	"go.opentelemetry.io/collector/component"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/fixture"
)

// Key is an attribute a pipeline reads, with the values its conditions
// compare it to ("example" when none is a literal).
type Key struct {
	Level  fixture.Level
	Key    string
	Values []string
}

// Example is the value of a key no condition compares to a literal.
const Example = "example"

var literalRef = regexp.MustCompile(`(?:\b(resource|scope|log|span|datapoint)\.)?\battributes\["([^"]+)"\]\s*==\s*"((?:[^"\\]|\\.)*)"`)

// readers are the actions of the attributes and resource processors that
// act on a key already present.
var readers = []string{"update", "delete", "hash", "extract", "convert"}

// Keys lists the resource and record attributes the processors of a
// pipeline and the connectors it feeds read: OTTL conditions and statements
// (filter, transform, routing), attributes and resource actions on an
// existing key, spanmetrics dimensions. Pipelines a connector feeds with the
// same signal are followed. Sorted by level and key; nil when cfg lacks it.
func Keys(cfg *config.Collector, name string) []Key {
	found := map[[2]string]*Key{}
	add := func(level fixture.Level, key, value string) {
		k := found[[2]string{string(level), key}]
		if k == nil {
			k = &Key{Level: level, Key: key}
			found[[2]string{string(level), key}] = k
		}
		if !slices.Contains(k.Values, value) {
			k.Values = append(k.Values, value)
		}
	}
	seen := map[string]bool{}
	var walk func(name string)
	walk = func(name string) {
		p, err := cfg.Pipeline(name)
		if err != nil || seen[name] {
			return
		}
		seen[name] = true
		for _, id := range p.Processors {
			readKeys(id, cfg.Processors[id], add)
		}
		for _, id := range p.Exporters {
			raw, ok := cfg.Connectors[id]
			if !ok {
				continue
			}
			readKeys(id, raw, add)
			for _, q := range cfg.PipelineNames() {
				down, _ := cfg.Pipeline(q) // a listed name resolves
				if down.ID.Signal() == p.ID.Signal() && slices.Contains(down.Receivers, id) {
					walk(q)
				}
			}
		}
	}
	walk(name)
	out := make([]Key, 0, len(found))
	for _, k := range found {
		// A literal is the useful value; "example" only when there is none.
		if len(k.Values) > 1 {
			k.Values = slices.DeleteFunc(k.Values, func(v string) bool { return v == Example })
		}
		out = append(out, *k)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Level != out[j].Level {
			return out[i].Level < out[j].Level
		}
		return out[i].Key < out[j].Key
	})
	if len(out) == 0 {
		return nil
	}
	return out
}

// readKeys reports the keys one component reads to add.
func readKeys(id component.ID, raw map[string]any, add func(fixture.Level, string, string)) {
	switch id.Type().String() {
	case "filter", "transform", "routing":
		ottlKeys(raw, fixture.RecordLevel, add)
	case "attributes", "resource":
		level, field := fixture.RecordLevel, "actions"
		if id.Type().String() == "resource" {
			level, field = fixture.ResourceLevel, "attributes"
		}
		actions, _ := raw[field].([]any)
		for _, a := range actions {
			m, _ := a.(map[string]any)
			key, _ := m["key"].(string)
			act, _ := m["action"].(string)
			if key != "" && slices.Contains(readers, act) {
				add(level, key, Example)
			}
		}
	case "spanmetrics":
		dims, _ := raw["dimensions"].([]any)
		for _, d := range dims {
			m, _ := d.(map[string]any)
			if key, _ := m["name"].(string); key != "" {
				add(fixture.RecordLevel, key, Example)
			}
		}
	}
}

// ottlKeys walks a config value for OTTL strings. A map with a context sets
// the level of bare attributes["k"] references below it (resource or scope).
func ottlKeys(v any, level fixture.Level, add func(fixture.Level, string, string)) {
	switch v := v.(type) {
	case map[string]any:
		switch v["context"] {
		case "resource":
			level = fixture.ResourceLevel
		case "scope", "instrumentation_scope":
			level = fixture.ScopeLevel
		}
		for _, e := range v {
			ottlKeys(e, level, add)
		}
	case []any:
		for _, e := range v {
			ottlKeys(e, level, add)
		}
	case string:
		literal := map[string]bool{}
		for _, m := range literalRef.FindAllStringSubmatch(v, -1) {
			l := refLevel(m[1], level)
			add(l, m[2], m[3])
			literal[string(l)+"\x00"+m[2]] = true
		}
		for _, m := range attrRef.FindAllStringSubmatch(v, -1) {
			if l := refLevel(m[1], level); !literal[string(l)+"\x00"+m[2]] {
				add(l, m[2], Example)
			}
		}
	}
}

// refLevel is the level of an attributes reference: its prefix, else the
// level of its context.
func refLevel(prefix string, level fixture.Level) fixture.Level {
	switch prefix {
	case "resource":
		return fixture.ResourceLevel
	case "scope":
		return fixture.ScopeLevel
	case "":
		return level
	}
	return fixture.RecordLevel
}
