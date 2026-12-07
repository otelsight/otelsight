package diff

import (
	"strings"
	"testing"
	"time"

	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/fixture"
)

// BenchmarkCompare diffs 2,000 log records through a filter and a transform
// whose where clause the head changes (a new condition) or not (same
// conditions, another statement changed).
func BenchmarkCompare(b *testing.B) {
	cfg := `
processors:
  filter:
    logs:
      log_record: ['attributes["user.id"] == "u0"']
  transform:
    log_statements:
      - context: log
        statements:
          - set(attributes["env"], "ENV") where attributes["url.path"] == "PATH"
service:
  pipelines:
    logs: {processors: [filter, transform]}
`
	at := func(env, path string) string { return strings.NewReplacer("ENV", env, "PATH", path).Replace(cfg) }
	base := load(b, at("prod", "/p0"))
	fx := []fixture.Named{named(b, "l.json", logRecords(2000, 50, ""))}
	for name, head := range map[string]string{
		"same-conditions": at("staging", "/p0"),
		"new-condition":   at("prod", "/p1"),
	} {
		h := load(b, head)
		b.Run(name, func(b *testing.B) {
			for b.Loop() {
				if _, err := Compare(b.Context(), base, h, fx, Options{Registry: engine.Default(), Today: time.Now()}); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}
