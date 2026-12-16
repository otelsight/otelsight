package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otelsight/otelsight/internal/version"
)

func TestCollectorVersionDrift(t *testing.T) {
	dir := example(t)
	pf := filepath.Join(dir, "otelsight.yaml")
	b, _ := os.ReadFile(pf)
	write(t, pf, strings.Replace(string(b), "config: collector.yaml\n", "config: collector.yaml\ncollector_version: builder.yaml\n", 1))
	write(t, filepath.Join(dir, "builder.yaml"), "dist: {otelcol_version: 0.150.0}\n")
	otelsight(t, "run", pf).want(t, 0, "warning: the config targets Collector v0.150.0 but otelsight runs "+version.Collector, "9 passed")

	// A later patch of the running minor does not warn.
	minor := strings.TrimPrefix(version.Collector[:strings.LastIndex(version.Collector, ".")], "v")
	write(t, filepath.Join(dir, "builder.yaml"), "dist: {otelcol_version: "+minor+".99}\n")
	if r := otelsight(t, "run", pf); r.code != 0 || strings.Contains(r.stderr, "warning:") {
		t.Errorf("same minor warned: %+v", r)
	}
	write(t, filepath.Join(dir, "builder.yaml"), "dist: {}\n")
	otelsight(t, "run", pf).want(t, 2, "builder.yaml: builder manifest")

	cfg, fx := filepath.Join(dir, "collector.yaml"), filepath.Join(dir, "fixtures", "*.otlp.json")
	for format, want := range map[string]string{"markdown": "> [!NOTE]\n> the config targets Collector v0.150.0", "text": "note: the config targets Collector v0.150.0", "json": `"notes": [`} {
		r := otelsight(t, "diff", "--config", cfg, "--base-config", cfg, "--fixtures", fx, "--format", format, "--collector-version", "v0.150.0")
		r.want(t, 0, want)
	}
	otelsight(t, "diff", "--config", cfg, "--base-config", cfg, "--fixtures", fx, "--collector-version", "latest").want(t, 2, `collector version "latest"`)
	if r := otelsight(t, "diff", "--config", cfg, "--base-config", cfg, "--fixtures", fx, "--collector-version", version.Collector, "--format", "markdown"); strings.Contains(r.stdout, "[!NOTE]") {
		t.Error("note without drift")
	}
}
