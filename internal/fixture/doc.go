package fixture

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
)

// Doc is telemetry of one signal as a generic OTLP JSON tree. Normalization,
// diffs and capture work on this tree, so one implementation serves every signal.
type Doc struct {
	Signal Signal
	Root   map[string]any
}

// Options control normalization.
type Options struct {
	// IgnoreObservedTime removes log records' observedTimeUnixNano.
	IgnoreObservedTime bool
	// MaskAttributes replaces these record attribute values with "<masked>":
	// values that components derive from the wall clock.
	MaskAttributes []string
	// ZeroRecordTimes removes record timestamps (timeUnixNano,
	// observedTimeUnixNano, startTimeUnixNano).
	ZeroRecordTimes bool
}

// Masked is the value written in place of a masked attribute.
const Masked = "<masked>"

// NewDoc merges OTLP JSON requests of one signal into one tree.
func NewDoc(sig Signal, payloads ...[]byte) (Doc, error) {
	sh, ok := shapes[sig]
	if !ok {
		return Doc{}, fmt.Errorf("unknown signal %q", sig)
	}
	var resources []any
	for i, p := range payloads {
		obj, err := decodeTree(p)
		if err != nil {
			return Doc{}, fmt.Errorf("object %d: %w", i+1, err)
		}
		resources = append(resources, list(obj[sh.resource])...)
	}
	return Doc{Signal: sig, Root: map[string]any{sh.resource: resources}}, nil
}

// FromData converts pdata batches to one tree.
func FromData(sig Signal, ds ...Data) Doc {
	ps := make([][]byte, len(ds))
	for i, d := range ds {
		ps[i] = d.JSON()
	}
	doc, _ := NewDoc(sig, ps...) // pdata JSON always decodes
	return doc
}

func decodeTree(b []byte) (map[string]any, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var obj map[string]any
	if err := dec.Decode(&obj); err != nil {
		return nil, err
	}
	return obj, nil
}

// Data converts the tree back to pdata.
func (d Doc) Data() (Data, error) {
	return Decode(d.Signal, d.Compact())
}

// marshal encodes v with sorted map keys and without HTML escaping, so
// values like "<masked>" stay readable. A tree decoded from JSON always encodes.
func marshal(v any, indent string) []byte {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	_ = enc.Encode(v)
	return bytes.TrimSuffix(buf.Bytes(), []byte("\n"))
}

// Compact is the tree as one line of JSON, map keys sorted.
func (d Doc) Compact() []byte {
	return marshal(d.Root, "")
}

// Pretty is the tree as indented JSON with a trailing newline: the golden file format.
func (d Doc) Pretty() []byte {
	return append(marshal(d.Root, "  "), '\n')
}

// Lines is the tree as JSON lines, one request per resource: the fixture format.
func (d Doc) Lines() []byte {
	sh := shapes[d.Signal]
	var buf bytes.Buffer
	for _, r := range list(d.Root[sh.resource]) {
		buf.Write(marshal(map[string]any{sh.resource: []any{r}}, ""))
		buf.WriteByte('\n')
	}
	return buf.Bytes()
}

// Normalize merges equal resources and scopes, sorts every level and every
// attribute list by stable keys, drops empty resources and scopes, and applies opts.
func (d Doc) Normalize(opts Options) Doc {
	sh := shapes[d.Signal]
	sortAttributeLists(d.Root)
	resources := mergeBy(list(d.Root[sh.resource]), "resource", sh.scope)
	var kept []any
	for _, r := range resources {
		rm := r.(map[string]any)
		scopes := mergeBy(list(rm[sh.scope]), "scope", sh.leaf)
		var keptScopes []any
		for _, s := range scopes {
			sm := s.(map[string]any)
			leaves := list(sm[sh.leaf])
			if d.Signal == Metrics {
				leaves = normalizeMetrics(leaves, opts)
			} else {
				for _, it := range leaves {
					normalizeItem(it.(map[string]any), opts)
				}
				sortItems(leaves)
			}
			if len(leaves) == 0 {
				continue
			}
			sm[sh.leaf] = leaves
			keptScopes = append(keptScopes, sm)
		}
		if len(keptScopes) == 0 {
			continue
		}
		rm[sh.scope] = keptScopes
		kept = append(kept, rm)
	}
	if kept == nil {
		kept = []any{}
	}
	d.Root = map[string]any{sh.resource: kept}
	return d
}

// mergeBy merges entries whose identity (the object under idKey plus
// schemaUrl) is equal, concatenating their childKey lists, and sorts them.
func mergeBy(entries []any, idKey, childKey string) []any {
	byKey := map[string]map[string]any{}
	var keys []string
	for _, e := range entries {
		em := e.(map[string]any)
		k := canonical(map[string]any{"id": em[idKey], "schemaUrl": em["schemaUrl"]})
		if prev, ok := byKey[k]; ok {
			prev[childKey] = append(list(prev[childKey]), list(em[childKey])...)
			continue
		}
		merged := map[string]any{}
		for key, v := range em {
			merged[key] = v
		}
		merged[childKey] = list(em[childKey])
		byKey[k] = merged
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]any, len(keys))
	for i, k := range keys {
		out[i] = byKey[k]
	}
	return out
}

// normalizeMetrics merges metrics with the same identity (everything but the
// data points) and sorts metrics and data points.
func normalizeMetrics(metrics []any, opts Options) []any {
	byKey := map[string]map[string]any{}
	var keys []string
	for _, m := range metrics {
		mm := m.(map[string]any)
		typ, data := metricData(mm)
		points := list(data["dataPoints"])
		ident := map[string]any{}
		for k, v := range mm {
			ident[k] = v
		}
		header := map[string]any{}
		for k, v := range data {
			if k != "dataPoints" {
				header[k] = v
			}
		}
		ident[typ] = header
		k := canonical(ident)
		if prev, ok := byKey[k]; ok {
			_, pdata := metricData(prev)
			pdata["dataPoints"] = append(list(pdata["dataPoints"]), points...)
			continue
		}
		header["dataPoints"] = points
		byKey[k] = ident
		keys = append(keys, k)
	}
	sort.Strings(keys)
	out := make([]any, 0, len(keys))
	for _, k := range keys {
		m := byKey[k]
		_, data := metricData(m)
		points := list(data["dataPoints"])
		if len(points) == 0 {
			continue
		}
		for _, p := range points {
			normalizeItem(p.(map[string]any), opts)
		}
		sortItems(points)
		data["dataPoints"] = points
		out = append(out, m)
	}
	return out
}

// metricData returns the type key and the data object of a metric. A metric
// without data gets an empty gauge, which normalization then drops.
func metricData(m map[string]any) (string, map[string]any) {
	for _, t := range metricTypes {
		if v, ok := m[t].(map[string]any); ok {
			return t, v
		}
	}
	g := map[string]any{}
	m["gauge"] = g
	return "gauge", g
}

func normalizeItem(it map[string]any, opts Options) {
	if opts.IgnoreObservedTime || opts.ZeroRecordTimes {
		delete(it, "observedTimeUnixNano")
	}
	if opts.ZeroRecordTimes {
		delete(it, "timeUnixNano")
		delete(it, "startTimeUnixNano")
	}
	if len(opts.MaskAttributes) == 0 {
		return
	}
	mask := map[string]bool{}
	for _, k := range opts.MaskAttributes {
		mask[k] = true
	}
	for _, a := range list(it["attributes"]) {
		am := a.(map[string]any)
		if k, _ := am["key"].(string); mask[k] {
			am["value"] = map[string]any{"stringValue": Masked}
		}
	}
}

// sortAttributeLists sorts, anywhere in the tree, every list of
// {key, value} objects by key: attributes, kvlist values.
func sortAttributeLists(v any) {
	switch t := v.(type) {
	case map[string]any:
		for _, c := range t {
			sortAttributeLists(c)
		}
	case []any:
		for _, c := range t {
			sortAttributeLists(c)
		}
		if isAttributeList(t) {
			sort.SliceStable(t, func(i, j int) bool {
				return t[i].(map[string]any)["key"].(string) < t[j].(map[string]any)["key"].(string)
			})
		}
	}
}

func isAttributeList(l []any) bool {
	if len(l) == 0 {
		return false
	}
	for _, e := range l {
		m, ok := e.(map[string]any)
		if !ok {
			return false
		}
		if _, ok := m["key"].(string); !ok {
			return false
		}
	}
	return true
}

// sortItems sorts records by timestamp, then start time, then content, so
// golden files read in time order.
func sortItems(l []any) {
	keys := make([]string, len(l))
	for i, e := range l {
		m := e.(map[string]any)
		keys[i] = fmt.Sprintf("%020s|%020s|%s", stamp(m["timeUnixNano"]), stamp(m["startTimeUnixNano"]), canonical(e))
	}
	idx := make([]int, len(l))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool { return keys[idx[a]] < keys[idx[b]] })
	cp := append([]any(nil), l...)
	for i, j := range idx {
		l[i] = cp[j]
	}
}

func stamp(v any) string {
	if v == nil {
		return ""
	}
	return fmt.Sprint(v)
}

// canonical is the compact JSON of v with sorted map keys.
func canonical(v any) string {
	return string(marshal(v, ""))
}

// Canonical exposes canonical for other packages.
func Canonical(v any) string { return canonical(v) }

func list(v any) []any {
	l, _ := v.([]any)
	return l
}
