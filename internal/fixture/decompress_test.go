package fixture

import (
	"bytes"
	"encoding/binary"
	"strings"
	"testing"

	"go.opentelemetry.io/collector/pdata/pmetric"
	"go.opentelemetry.io/collector/pdata/ptrace"
)

func frame(msgs ...[]byte) []byte {
	var out []byte
	for _, m := range msgs {
		p := make([]byte, 4)
		binary.BigEndian.PutUint32(p, uint32(len(m)))
		out = append(append(out, p...), m...)
	}
	return out
}

func TestCompressedFixtures(t *testing.T) {
	plain := []byte(logsLine + "\n" + logsLine + "\n")
	zline := Compress("x.zst", []byte(logsLine))
	for _, tc := range []struct {
		name string
		in   []byte
	}{
		{"plain", plain},
		{"gzip file", Compress("a.otlp.json.gz", plain)},
		{"zstd file", Compress("a.otlp.json.zst", plain)},
		{"file exporter json + zstd: framed zstd messages", frame(zline, zline)},
		{"framed plain JSON messages", frame([]byte(logsLine), []byte(logsLine))},
	} {
		ps, err := Parse(tc.in)
		if err != nil || len(ps) != 2 || ps[0].Signal != Logs {
			t.Errorf("%s: %d payloads, %v", tc.name, len(ps), err)
		}
	}
	if !bytes.Equal(Compress("a.otlp.json", plain), plain) {
		t.Error("plain path compressed")
	}
}

func TestCompressedErrors(t *testing.T) {
	gz := Compress("a.gz", []byte(logsLine))
	for _, tc := range []struct {
		name string
		in   []byte
		err  string
	}{
		{"bad gzip header", append([]byte{0x1f, 0x8b}, 0, 0), "gzip:"},
		{"truncated gzip", gz[:len(gz)-6], "gzip:"},
		{"corrupt zstd", append(append([]byte{}, zstdMagic...), 1, 2, 3, 4, 5, 6), "zstd:"},
		{"truncated prefix", []byte{0, 0}, "message 1: truncated length prefix"},
		{"length past end", []byte{0, 0, 0, 9, 1}, "message 1: length 9 is past the end"},
		{"protobuf frame", frame([]byte{0x0a, 0x02, 0x08, 0x01}), "message 1: binary protobuf (file exporter format: proto)"},
		{"bad zstd frame", frame(append(append([]byte{}, zstdMagic...), 9, 9)), "message 1: zstd:"},
	} {
		if _, err := Parse(tc.in); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.err)
		}
	}
}

func TestDecompressionLimit(t *testing.T) {
	defer func(n int64) { MaxDecompressed = n }(MaxDecompressed)
	MaxDecompressed = 100
	big := []byte(strings.Repeat(logsLine+"\n", 3))
	for _, tc := range []struct {
		name string
		in   []byte
		err  string
	}{
		{"gzip", Compress("a.gz", big), "gzip: decompresses to more than 100 bytes"},
		{"frames", frame([]byte(logsLine)), "messages decompress to more than 100 bytes"},
	} {
		if _, err := Parse(tc.in); err == nil || !strings.Contains(err.Error(), tc.err) {
			t.Errorf("%s: %v, want %q", tc.name, err, tc.err)
		}
	}
}

func TestWireSize(t *testing.T) {
	d, err := Decode(Logs, []byte(`{"resourceLogs":[{"resource":{},"scopeLogs":[{"scope":{},"logRecords":[`+
		strings.Repeat(`{"body":{"stringValue":"GET /api/orders 200 in 12 ms"}},`, 50)+`{"body":{"stringValue":"end"}}]}]}]}`))
	if err != nil {
		t.Fatal(err)
	}
	b := d.Proto()
	if len(b) != d.ProtoSize() {
		t.Fatalf("Proto is %d bytes, ProtoSize %d", len(b), d.ProtoSize())
	}
	for _, codec := range []string{"gzip", "zstd", "snappy", "deflate", "zlib"} {
		if n, ok := WireSize(b, codec); !ok || n <= 0 || n >= len(b) {
			t.Errorf("%s: %d of %d, %v", codec, n, len(b), ok)
		}
	}
	for _, codec := range []string{"", "none"} {
		if n, ok := WireSize(b, codec); !ok || n != len(b) {
			t.Errorf("%q: %d", codec, n)
		}
	}
	if n, ok := WireSize(b, "lz4"); ok || n != len(b) {
		t.Errorf("lz4: %d %v", n, ok)
	}
	for _, d := range []Data{{Signal: Traces, Traces: ptrace.NewTraces()}, {Signal: Metrics, Metrics: pmetric.NewMetrics()}} {
		if len(d.Proto()) != 0 {
			t.Errorf("empty %s", d.Signal)
		}
	}
}
