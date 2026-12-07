package fixture

import (
	"fmt"
	"strings"
	"testing"
)

// BenchmarkParse splits 100 JSON lines of 100 log records each.
func BenchmarkParse(b *testing.B) {
	recs := make([]string, 100)
	for i := range recs {
		recs[i] = fmt.Sprintf(`{"timeUnixNano":"%d","body":{"stringValue":"GET /p%d"},"attributes":[{"key":"url.path","value":{"stringValue":"/p%d"}}]}`, i+1, i, i)
	}
	line := `{"resourceLogs":[{"resource":{"attributes":[{"key":"service.name","value":{"stringValue":"checkout"}}]},"scopeLogs":[{"scope":{"name":"s"},"logRecords":[` + strings.Join(recs, ",") + `]}]}]}`
	data := []byte(strings.Repeat(line+"\n", 100))
	for b.Loop() {
		if _, err := Parse(data); err != nil {
			b.Fatal(err)
		}
	}
}
