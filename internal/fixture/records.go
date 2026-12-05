package fixture

import (
	"encoding/json"
)

// Level is where an attribute lives.
type Level string

// The attribute levels otelsight reports on.
const (
	ResourceLevel Level = "resource"
	ScopeLevel    Level = "scope"
	RecordLevel   Level = "record"
)

// Record is one log record, span or metric data point with its parents.
type Record struct {
	Resource map[string]any // the "resource" object
	Scope    map[string]any // the "scope" object
	Metric   map[string]any // metrics only: the metric, data points included
	Item     map[string]any // the log record, span or data point
}

// Records lists the doc's records in tree order.
func (d Doc) Records() []Record {
	sh := shapes[d.Signal]
	var out []Record
	for _, r := range list(d.Root[sh.resource]) {
		rm := r.(map[string]any)
		res, _ := rm["resource"].(map[string]any)
		for _, s := range list(rm[sh.scope]) {
			sm := s.(map[string]any)
			sc, _ := sm["scope"].(map[string]any)
			for _, l := range list(sm[sh.leaf]) {
				lm := l.(map[string]any)
				if d.Signal != Metrics {
					out = append(out, Record{Resource: res, Scope: sc, Item: lm})
					continue
				}
				_, data := metricData(lm)
				for _, p := range list(data["dataPoints"]) {
					out = append(out, Record{Resource: res, Scope: sc, Metric: lm, Item: p.(map[string]any)})
				}
			}
		}
	}
	return out
}

// Attrs returns the attributes at a level, rendered as strings.
func (r Record) Attrs(l Level) map[string]string {
	switch l {
	case ResourceLevel:
		return Attributes(r.Resource)
	case ScopeLevel:
		return Attributes(r.Scope)
	default:
		return Attributes(r.Item)
	}
}

// JSON is a compact JSON rendering of the record for reports.
func (r Record) JSON() string {
	m := map[string]any{"resource": r.Resource, "record": r.Item}
	if r.Scope != nil {
		m["scope"] = r.Scope
	}
	if r.Metric != nil {
		m["metric"] = r.Metric["name"]
	}
	return canonical(m)
}

// Attributes renders an object's "attributes" list as key to value strings.
func Attributes(obj map[string]any) map[string]string {
	out := map[string]string{}
	for _, a := range list(obj["attributes"]) {
		am, ok := a.(map[string]any)
		if !ok {
			continue
		}
		k, _ := am["key"].(string)
		out[k] = ValueString(am["value"])
	}
	return out
}

// ValueString renders an OTLP JSON AnyValue: a string as itself, anything else as JSON.
func ValueString(v any) string {
	m, ok := v.(map[string]any)
	if !ok {
		return canonical(v)
	}
	if s, ok := m["stringValue"].(string); ok && len(m) == 1 {
		return s
	}
	for _, k := range []string{"intValue", "doubleValue", "boolValue"} {
		if x, ok := m[k]; ok && len(m) == 1 {
			if n, ok := x.(json.Number); ok {
				return n.String()
			}
			if s, ok := x.(string); ok {
				return s
			}
			return canonical(x)
		}
	}
	return canonical(m)
}

// Series identifies a metric data point's time series: the metric name and
// type, the resource, the scope and the point's attributes. A metrics
// backend stores one series per key, and stateful components
// (delta_to_cumulative, interval, spanmetrics) keep one entry per key. It is
// empty for logs and spans.
func (r Record) Series() string {
	if r.Metric == nil {
		return ""
	}
	typ, _ := metricData(r.Metric)
	return canonical([]any{r.Metric["name"], typ, Attributes(r.Resource), r.Scope["name"], r.Scope["version"], Attributes(r.Item)})
}

// MetricType is the data type of a metric record (gauge, sum, histogram,
// exponentialHistogram, summary); empty for logs and spans.
func (r Record) MetricType() string {
	if r.Metric == nil {
		return ""
	}
	typ, _ := metricData(r.Metric)
	return typ
}
