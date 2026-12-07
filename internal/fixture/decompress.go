package fixture

import (
	"bytes"
	"compress/flate"
	"compress/gzip"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"github.com/klauspost/compress/s2"
	"github.com/klauspost/compress/zstd"
)

// MaxDecompressed bounds what one fixture may decompress to, so a small
// malicious file cannot exhaust memory.
var MaxDecompressed int64 = 1 << 30

var (
	gzipMagic = []byte{0x1f, 0x8b}
	zstdMagic = []byte{0x28, 0xb5, 0x2f, 0xfd}
	// utf8BOM starts text that some editors (on Windows) save as UTF-8.
	utf8BOM = []byte{0xef, 0xbb, 0xbf}
)

// unwrap returns the JSON text of a fixture file. It accepts:
//   - JSON lines or pretty JSON (as is);
//   - a gzip or zstd compressed file (.otlp.json.gz, .otlp.json.zst, or the
//     file exporter's native compression), decompressed;
//   - the file exporter's `format: json` with `compression: zstd`: one
//     length prefixed (4 bytes, big endian), zstd compressed message each.
func unwrap(data []byte) ([]byte, error) {
	data = bytes.TrimPrefix(data, utf8BOM) // a text editor's byte order mark is not JSON
	switch {
	case bytes.HasPrefix(data, gzipMagic):
		r, err := gzip.NewReader(bytes.NewReader(data))
		if err != nil {
			return nil, fmt.Errorf("gzip: %w", err)
		}
		return readAllLimited(r, "gzip")
	case bytes.HasPrefix(data, zstdMagic):
		d, _ := zstd.NewReader(bytes.NewReader(data), zstd.WithDecoderMaxMemory(uint64(MaxDecompressed))) // no options that can fail
		defer d.Close()
		return readAllLimited(d, "zstd")
	}
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 || trimmed[0] == '{' || trimmed[0] == '[' || trimmed[0] == '"' {
		return data, nil // JSON, or for Parse to reject with a JSON error
	}
	return frames(data)
}

func readAllLimited(r io.Reader, codec string) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxDecompressed+1))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", codec, err)
	}
	if int64(len(b)) > MaxDecompressed {
		return nil, fmt.Errorf("%s: decompresses to more than %d bytes", codec, MaxDecompressed)
	}
	return b, nil
}

// frames decodes length prefixed messages into JSON lines.
func frames(data []byte) ([]byte, error) {
	var out bytes.Buffer
	for n := 1; len(data) > 0; n++ {
		if len(data) < 4 {
			return nil, fmt.Errorf("message %d: truncated length prefix", n)
		}
		size := binary.BigEndian.Uint32(data)
		data = data[4:]
		if uint64(size) > uint64(len(data)) {
			return nil, fmt.Errorf("message %d: length %d is past the end of the file: not OTLP JSON, gzip, zstd or length prefixed messages", n, size)
		}
		msg := data[:size]
		data = data[size:]
		if bytes.HasPrefix(msg, zstdMagic) {
			b, err := unwrap(msg)
			if err != nil {
				return nil, fmt.Errorf("message %d: %w", n, err)
			}
			msg = b
		}
		if t := bytes.TrimSpace(msg); len(t) == 0 || t[0] != '{' {
			return nil, fmt.Errorf("message %d: %w", n, errProto)
		}
		out.Write(msg)
		out.WriteByte('\n')
		if int64(out.Len()) > MaxDecompressed {
			return nil, fmt.Errorf("messages decompress to more than %d bytes", MaxDecompressed)
		}
	}
	return out.Bytes(), nil
}

var errProto = errors.New("binary protobuf (file exporter format: proto) does not say which signal it holds: export with format: json")

// Compress encodes fixture bytes for a path ending in .gz or .zst, and
// returns them as they are for any other path.
func Compress(path string, b []byte) []byte {
	switch {
	case hasSuffix(path, ".gz"):
		var buf bytes.Buffer
		w := gzip.NewWriter(&buf)
		_, _ = w.Write(b) // writes to a bytes.Buffer do not fail
		_ = w.Close()
		return buf.Bytes()
	case hasSuffix(path, ".zst"):
		e, _ := zstd.NewWriter(nil) // no options that can fail
		defer e.Close()
		return e.EncodeAll(b, nil)
	}
	return b
}

func hasSuffix(s, suffix string) bool {
	return len(s) >= len(suffix) && s[len(s)-len(suffix):] == suffix
}

// WireSize is how many bytes b takes on the wire with a Collector exporter's
// compression (configcompression names): gzip, zstd, snappy, deflate, zlib,
// or none. ok is false for a codec it cannot measure (lz4, or unknown).
func WireSize(b []byte, codec string) (n int, ok bool) {
	switch codec {
	case "", "none":
		return len(b), true
	case "gzip", "deflate", "zlib":
		var buf bytes.Buffer
		var w io.WriteCloser
		switch codec {
		case "gzip":
			w = gzip.NewWriter(&buf)
		case "deflate":
			w, _ = flate.NewWriter(&buf, flate.DefaultCompression) // the default level is valid
		default:
			w = zlib.NewWriter(&buf)
		}
		_, _ = w.Write(b) // writes to a bytes.Buffer do not fail
		_ = w.Close()
		return buf.Len(), true
	case "zstd":
		e, _ := zstd.NewWriter(nil) // no options that can fail
		defer e.Close()
		return len(e.EncodeAll(b, nil)), true
	case "snappy":
		return len(s2.EncodeSnappy(nil, b)), true
	}
	return len(b), false
}
