package fixture

import (
	"fmt"
	"strings"
	"testing"
)

// BenchmarkReadFile reads a fixture of 10,000 log records.
func BenchmarkReadFile(b *testing.B) {
	recs := make([]string, 10_000)
	for i := range recs {
		recs[i] = fmt.Sprintf(`{"timeUnixNano":"%d","body":{"stringValue":"GET /p%d"},"attributes":[{"key":"url.path","value":{"stringValue":"/p%d"}},{"key":"user.id","value":{"stringValue":"u%d"}}]}`, i+1, i%200, i%200, i%500)
	}
	p := write(b, b.TempDir(), "l.json", `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeLogs":[{"scope":{"name":"s"},"logRecords":[`+strings.Join(recs, ",")+`]}]}]}`)
	for b.Loop() {
		if _, err := ReadFile(p); err != nil {
			b.Fatal(err)
		}
	}
}
