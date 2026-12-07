// Package fixture reads OTLP JSON fixtures, converts them to and from pdata,
// and normalizes telemetry so that snapshots and diffs are byte-stable.
package fixture

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
)

// Signal is a telemetry signal otelsight can replay.
type Signal string

// The supported signals.
const (
	Logs    Signal = "logs"
	Traces  Signal = "traces"
	Metrics Signal = "metrics"
)

// shape names the OTLP JSON keys of one signal, from the request down to an item.
type shape struct {
	resource string // resourceLogs
	scope    string // scopeLogs
	leaf     string // logRecords (for metrics: the metrics list)
}

var shapes = map[Signal]shape{
	Logs:    {resource: "resourceLogs", scope: "scopeLogs", leaf: "logRecords"},
	Traces:  {resource: "resourceSpans", scope: "scopeSpans", leaf: "spans"},
	Metrics: {resource: "resourceMetrics", scope: "scopeMetrics", leaf: "metrics"},
}

// metricTypes are the OTLP JSON keys that hold a metric's data points.
var metricTypes = []string{"gauge", "sum", "histogram", "exponentialHistogram", "summary"}

// Payload is one OTLP JSON export request (one line of `file` exporter output).
type Payload struct {
	Signal Signal
	JSON   []byte
}

// Detect returns the signal of one decoded OTLP JSON request.
func Detect(obj map[string]any) (Signal, error) {
	var found []Signal
	for _, s := range []Signal{Logs, Traces, Metrics} {
		if _, ok := obj[shapes[s].resource]; ok {
			found = append(found, s)
		}
	}
	switch len(found) {
	case 1:
		return found[0], nil
	case 0:
		return "", errors.New("not an OTLP JSON request: no resourceLogs, resourceSpans or resourceMetrics key")
	default:
		return "", fmt.Errorf("OTLP JSON request mixes signals %v", found)
	}
}

// Parse splits data into OTLP JSON requests. It accepts JSON lines (the `file`
// exporter with `format: json`) and pretty-printed objects, one after another,
// plain or compressed (see unwrap). Every request must carry the same signal.
func Parse(data []byte) ([]Payload, error) {
	data, err := unwrap(data)
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	var out []Payload
	for n := 1; ; n++ {
		var raw json.RawMessage
		if err := dec.Decode(&raw); err == io.EOF {
			break
		} else if err != nil {
			return nil, fmt.Errorf("object %d: %w", n, err)
		}
		// The signal is in the top-level keys: leave the values undecoded.
		var top map[string]json.RawMessage
		if err := json.Unmarshal(raw, &top); err != nil {
			return nil, fmt.Errorf("object %d: %w", n, err)
		}
		obj := make(map[string]any, len(top))
		for k := range top {
			obj[k] = nil
		}
		sig, err := Detect(obj)
		if err != nil {
			return nil, fmt.Errorf("object %d: %w", n, err)
		}
		if len(out) > 0 && out[0].Signal != sig {
			return nil, fmt.Errorf("object %d: signal %s differs from the first object's %s", n, sig, out[0].Signal)
		}
		out = append(out, Payload{Signal: sig, JSON: raw})
	}
	if len(out) == 0 {
		return nil, errors.New("no OTLP JSON objects")
	}
	return out, nil
}

// ReadFile parses a fixture file with Parse and checks each object is OTLP
// (valid JSON is not yet valid OTLP: every reader of a fixture relies on it).
// Parse alone stays lenient, for capture input.
func ReadFile(path string) ([]Payload, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("fixture: %w", err)
	}
	parse := Parse
	if IsCompact(path) {
		parse = parseCompactPayloads
	}
	p, err := parse(b)
	if err != nil {
		return nil, fmt.Errorf("fixture %s: %w", path, err)
	}
	for i, pl := range p {
		if _, err := Decode(pl.Signal, pl.JSON); err != nil {
			return nil, fmt.Errorf("fixture %s: object %d: %w", path, i+1, err)
		}
		// pdata reads a null as an empty object; the tree walks need objects.
		// A null is spelled null: most fixtures have none, and skip the walk.
		if bytes.Contains(pl.JSON, []byte("null")) {
			tree, _ := decodeTree(pl.JSON) // it just decoded
			if at := firstNull(tree, ""); at != "" {
				return nil, fmt.Errorf("fixture %s: object %d: %s is null", path, i+1, at)
			}
		}
	}
	return p, nil
}

// firstNull returns the path of the first null in a list under v, map keys
// in order, or "" when there is none. No OTLP list holds a null.
func firstNull(v any, path string) string {
	switch v := v.(type) {
	case map[string]any:
		keys := make([]string, 0, len(v))
		for k := range v {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			p := k
			if path != "" {
				p = path + "." + k
			}
			if at := firstNull(v[k], p); at != "" {
				return at
			}
		}
	case []any:
		for i, e := range v {
			p := fmt.Sprintf("%s[%d]", path, i)
			if e == nil {
				return p
			}
			if at := firstNull(e, p); at != "" {
				return at
			}
		}
	}
	return ""
}

// ReadDoc reads a fixture file into one tree.
func ReadDoc(path string) (Doc, error) {
	ps, err := ReadFile(path)
	if err != nil {
		return Doc{}, err
	}
	raw := make([][]byte, len(ps))
	for i, p := range ps {
		raw[i] = p.JSON
	}
	doc, _ := NewDoc(ps[0].Signal, raw...) // parsed payloads always decode
	return doc, nil
}
