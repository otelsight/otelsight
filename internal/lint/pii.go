package lint

import (
	"fmt"
	"strings"

	"github.com/otelsight/otelsight/internal/capture"
	"github.com/otelsight/otelsight/internal/fixture"
)

// PII scans fixtures with redaction rules and reports, per fixture, values
// the rules would still redact: data that should not be committed. Values
// already redacted or hashed pass.
func PII(fixtures []fixture.Named, rules []capture.Rule) []Finding {
	var out []Finding
	for _, f := range fixtures {
		raw := make([][]byte, len(f.Payloads))
		for i, p := range f.Payloads {
			raw[i] = p.JSON
		}
		doc, _ := fixture.NewDoc(f.Signal, raw...) // parsed payloads always decode
		hits := capture.Scan(doc, rules)
		if len(hits) == 0 {
			continue
		}
		var parts []string
		n := 0
		for _, h := range hits {
			parts = append(parts, fmt.Sprintf("%s %d", h.Rule, h.N))
			n += h.N
		}
		out = append(out, Finding{
			Rule: "pii", Severity: Error, Component: f.Name,
			Message: fmt.Sprintf("%d values look like personal or secret data (%s): redact with otelsight capture, or add a rule", n, strings.Join(parts, ", ")),
		})
	}
	return out
}
