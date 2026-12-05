package differential

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/engine"
	"github.com/otelsight/otelsight/internal/version"
)

// externals are passthroughs without a factory, so not in the registry.
var externals = []string{"k8s_attributes", "k8sattributes"}

// TestCompatibilityMatrix keeps docs/compatibility.md honest: every
// registered processor and connector has a row, every row names a known
// type, and "parity verified" is claimed exactly for the types the differential
// cases run (a type they run may also be "simulated", when otelsight swaps
// it for a passthrough).
func TestCompatibilityMatrix(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "docs", "compatibility.md"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Statuses are for Collector **" + version.Collector + "**"; !strings.Contains(string(b), want) {
		t.Errorf("docs/compatibility.md lacks %q (scripts/bump-collector.sh writes it)", want)
	}
	status := map[string]string{} // type -> status, aliases included
	names := regexp.MustCompile("`([a-z0-9_]+)`")
	for line := range strings.SplitSeq(string(b), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 4 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`") {
			continue
		}
		for _, m := range names.FindAllStringSubmatch(cells[1], -1) {
			if _, dup := status[m[1]]; dup {
				t.Errorf("%s has two rows", m[1])
			}
			status[m[1]] = strings.TrimSpace(cells[2])
		}
	}
	procs, conns := engine.Default().Names()
	known := slices.Concat(procs, conns, externals)
	for _, n := range known {
		if status[n] == "" {
			t.Errorf("%s is registered but has no row in docs/compatibility.md", n)
		}
	}
	for n, s := range status {
		if !slices.Contains(known, n) {
			t.Errorf("docs/compatibility.md lists %s, which otelsight does not register", n)
		}
		if !slices.Contains([]string{"parity verified", "supported", "simulated"}, s) {
			t.Errorf("%s: status %q, want parity verified, supported or simulated", n, s)
		}
	}
	ran := map[string]bool{}
	for _, c := range cases {
		cfg, err := config.Load(t.Context(), filepath.Join(root, c.config), nil)
		if err != nil {
			t.Fatal(err)
		}
		for id := range cfg.Processors {
			ran[id.Type().String()] = true
		}
		for id := range cfg.Connectors {
			ran[id.Type().String()] = true
		}
	}
	for n := range ran {
		if slices.Contains(excluded, n) {
			continue
		}
		if s := status[n]; s != "parity verified" && s != "simulated" {
			t.Errorf("%s runs in the differential cases: mark it parity verified (or simulated), not %q", n, s)
		}
	}
	// An alias shares its row, so a parity verified row needs one of its names run.
	for line := range strings.SplitSeq(string(b), "\n") {
		cells := strings.Split(line, "|")
		if len(cells) < 4 || strings.TrimSpace(cells[2]) != "parity verified" {
			continue
		}
		run := false
		for _, m := range names.FindAllStringSubmatch(cells[1], -1) {
			run = run || (ran[m[1]] && !slices.Contains(excluded, m[1]))
		}
		if !run {
			t.Errorf("%s is marked parity verified, but no differential case runs it", strings.TrimSpace(cells[1]))
		}
	}
}
