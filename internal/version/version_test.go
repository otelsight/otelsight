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
	// Any v0 module of each set will do: single modules can leave the v0 set
	// (contrib v0.167.0 shipped transformprocessor as v1.6.0).
	for _, set := range []string{
		"github.com/open-telemetry/opentelemetry-collector-contrib/",
		"go.opentelemetry.io/collector/",
	} {
		pinned := false
		for line := range strings.Lines(string(b)) {
			path, ver, _ := strings.Cut(strings.TrimSpace(line), " ")
			pinned = pinned || strings.HasPrefix(path, set) && strings.TrimSpace(ver) == Collector
		}
		if !pinned {
			t.Errorf("go.mod pins no %s module at %s", set, Collector)
		}
	}
}
