package fixture

import (
	"fmt"

	"go.opentelemetry.io/collector/pdata/plog"
	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

// Data is one batch of pdata telemetry of a single signal.
type Data struct {
	Signal  Signal
	Logs    plog.Logs
	Traces  ptrace.Traces
	Metrics pmetric.Metrics
}

// Decode converts one OTLP JSON request to pdata.
func Decode(sig Signal, b []byte) (Data, error) {
	d := Data{Signal: sig}
	var err error
	switch sig {
	case Logs:
		d.Logs, err = (&plog.JSONUnmarshaler{}).UnmarshalLogs(b)
	case Traces:
		d.Traces, err = (&ptrace.JSONUnmarshaler{}).UnmarshalTraces(b)
	case Metrics:
		d.Metrics, err = (&pmetric.JSONUnmarshaler{}).UnmarshalMetrics(b)
	default:
		return d, fmt.Errorf("unknown signal %q", sig)
	}
	if err != nil {
		return d, fmt.Errorf("decode %s: %w", sig, err)
	}
	return d, nil
}

// DecodeAll decodes every payload.
func DecodeAll(ps []Payload) ([]Data, error) {
	out := make([]Data, 0, len(ps))
	for i, p := range ps {
		d, err := Decode(p.Signal, p.JSON)
		if err != nil {
			return nil, fmt.Errorf("object %d: %w", i+1, err)
		}
		out = append(out, d)
	}
	return out, nil
}

// JSON encodes the batch as one OTLP JSON request. Marshaling valid pdata
// to JSON does not fail, so the marshaler's error is not surfaced.
func (d Data) JSON() []byte {
	var b []byte
	switch d.Signal {
	case Logs:
		b, _ = (&plog.JSONMarshaler{}).MarshalLogs(d.Logs)
	case Traces:
		b, _ = (&ptrace.JSONMarshaler{}).MarshalTraces(d.Traces)
	default:
		b, _ = (&pmetric.JSONMarshaler{}).MarshalMetrics(d.Metrics)
	}
	return b
}

// ProtoSize is the OTLP protobuf size of the batch, in bytes.
func (d Data) ProtoSize() int {
	switch d.Signal {
	case Logs:
		return (&plog.ProtoMarshaler{}).LogsSize(d.Logs)
	case Traces:
		return (&ptrace.ProtoMarshaler{}).TracesSize(d.Traces)
	default:
		return (&pmetric.ProtoMarshaler{}).MetricsSize(d.Metrics)
	}
}

// Proto encodes the batch as one OTLP protobuf request. Marshaling valid
// pdata does not fail, so the marshaler's error is not surfaced.
func (d Data) Proto() []byte {
	var b []byte
	switch d.Signal {
	case Logs:
		b, _ = (&plog.ProtoMarshaler{}).MarshalLogs(d.Logs)
	case Traces:
		b, _ = (&ptrace.ProtoMarshaler{}).MarshalTraces(d.Traces)
	default:
		b, _ = (&pmetric.ProtoMarshaler{}).MarshalMetrics(d.Metrics)
	}
	return b
}

// Count is the number of records: log records, spans or metric data points.
func (d Data) Count() int {
	switch d.Signal {
	case Logs:
		return d.Logs.LogRecordCount()
	case Traces:
		return d.Traces.SpanCount()
	default:
		return d.Metrics.DataPointCount()
	}
}
