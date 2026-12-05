package version

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFromManifest(t *testing.T) {
	for in, want := range map[string]string{
		"dist: {otelcol_version: 0.160.0}\n": "v0.160.0",
		"receivers:\n  - gomod: example.com/x v1.2.3\nprocessors:\n  - gomod: github.com/open-telemetry/opentelemetry-collector-contrib/processor/filterprocessor v0.161.0\n": "v0.161.0",
		"exporters:\n  - gomod: go.opentelemetry.io/collector/exporter/debugexporter v0.162.1\n":                                                                              "v0.162.1",
		"extensions:\n  - gomod: go.opentelemetry.io/collector/extension/zpages v1.0.0\n  - gomod: go.opentelemetry.io/collector/extension/x v0.163.0\n":                      "v0.163.0",
	} {
		if got, err := FromManifest([]byte(in)); err != nil || got != want {
			t.Errorf("FromManifest(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for in, want := range map[string]string{
		"dist: [":                           "builder manifest:",
		"connectors: []\n":                  "no dist::otelcol_version",
		"dist: {otelcol_version: latest}\n": `version "latest"`,
	} {
		if _, err := FromManifest([]byte(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("FromManifest(%q) = %v, want %q", in, err, want)
		}
	}
}

func TestTarget(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "builder.yaml"), []byte("dist: {otelcol_version: 0.150.0}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "bad.yaml"), []byte("dist: {}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{"0.166.0": "v0.166.0", "v0.1.2": "v0.1.2", "builder.yaml": "v0.150.0", filepath.Join(dir, "builder.yaml"): "v0.150.0"} {
		if got, err := Target(in, dir); err != nil || got != want {
			t.Errorf("Target(%q) = %q, %v", in, got, err)
		}
	}
	if _, err := Target("nope.yaml", dir); err == nil || !strings.Contains(err.Error(), `collector version "nope.yaml": not a version`) {
		t.Errorf("missing: %v", err)
	}
	if _, err := Target("bad.yaml", dir); err == nil || !strings.HasPrefix(err.Error(), "bad.yaml: builder manifest") {
		t.Errorf("bad: %v", err)
	}
}

func TestDrift(t *testing.T) {
	defer func(c string) { Collector = c }(Collector)
	Collector = "v0.166.0"
	for in, want := range map[string]string{
		"v0.166.0": "", "v0.166.3": "", "junk": "",
		"v0.160.0": "the config targets Collector v0.160.0 but otelsight runs v0.166.0 components, so results may differ: run the image ghcr.io/otelsight/otelsight:otelcol-0.160 (published for the last six Collector minors), or build a binary with `otelsight build --to v0.160.0`; `otelsight upgrade --to v0.160.0` shows what the upgrade changes",
		"v1.166.0": "v1.166",
	} {
		got := Drift(in)
		if (want == "") != (got == "") || !strings.Contains(got, want) {
			t.Errorf("Drift(%q) = %q, want %q", in, got, want)
		}
	}
}
