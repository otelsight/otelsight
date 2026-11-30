package version

import (
	"os"
	"strings"
	"testing"
)

func TestString(t *testing.T) {
	got := String()
	for _, want := range []string{"otelsight dev", "commit none", "collector " + Collector} {
		if !strings.Contains(got, want) {
			t.Errorf("String() = %q, missing %q", got, want)
		}
	}
}

func TestCollectorMatchesGoMod(t *testing.T) {
	b, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for _, mod := range []string{
		"github.com/open-telemetry/opentelemetry-collector-contrib/processor/transformprocessor ",
		"go.opentelemetry.io/collector/processor/batchprocessor ",
	} {
		if !strings.Contains(string(b), mod+Collector) {
			t.Errorf("go.mod does not pin %s%s", mod, Collector)
		}
	}
}
