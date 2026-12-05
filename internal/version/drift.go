package version

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"
)

var semver = regexp.MustCompile(`^v?(\d+)\.(\d+)\.(\d+)$`)

// collectorModules are the module prefixes whose v0 version is the release.
var collectorModules = []string{"go.opentelemetry.io/collector/", "github.com/open-telemetry/opentelemetry-collector-contrib/"}

// manifest is the part of an OpenTelemetry Collector Builder manifest
// that names the release.
type manifest struct {
	Dist struct {
		OtelcolVersion string `yaml:"otelcol_version"`
	} `yaml:"dist"`
	Receivers  []struct{ GoMod string } `yaml:"receivers"`
	Processors []struct{ GoMod string } `yaml:"processors"`
	Exporters  []struct{ GoMod string } `yaml:"exporters"`
	Connectors []struct{ GoMod string } `yaml:"connectors"`
	Extensions []struct{ GoMod string } `yaml:"extensions"`
}

// FromManifest reads the Collector release of a builder manifest: its
// dist::otelcol_version, else the version of its first core or contrib
// component.
func FromManifest(b []byte) (string, error) {
	var m manifest
	if err := yaml.NewDecoder(bytes.NewReader(b)).Decode(&m); err != nil {
		return "", fmt.Errorf("builder manifest: %w", err)
	}
	if v := m.Dist.OtelcolVersion; v != "" {
		return canonical(v)
	}
	for _, list := range [][]struct{ GoMod string }{m.Receivers, m.Processors, m.Exporters, m.Connectors, m.Extensions} {
		for _, c := range list {
			mod, ver, _ := strings.Cut(c.GoMod, " ")
			for _, p := range collectorModules {
				if strings.HasPrefix(mod, p) && strings.HasPrefix(ver, "v0.") {
					return canonical(ver)
				}
			}
		}
	}
	return "", errors.New("builder manifest: no dist::otelcol_version and no core or contrib v0 component")
}

// Target resolves a target Collector release: a version like v0.160.0, or
// the path (relative to dir) of a builder manifest.
func Target(s, dir string) (string, error) {
	if semver.MatchString(s) {
		return canonical(s)
	}
	p := s
	if !filepath.IsAbs(p) {
		p = filepath.Join(dir, p)
	}
	b, err := os.ReadFile(p)
	if err != nil {
		return "", fmt.Errorf("collector version %q: not a version like v0.166.0, and %w", s, err)
	}
	v, err := FromManifest(b)
	if err != nil {
		return "", fmt.Errorf("%s: %w", s, err)
	}
	return v, nil
}

func canonical(v string) (string, error) {
	m := semver.FindStringSubmatch(v)
	if m == nil {
		return "", fmt.Errorf("version %q: want vMAJOR.MINOR.PATCH", v)
	}
	return "v" + m[1] + "." + m[2] + "." + m[3], nil
}

// Image is the otelsight container image; its otelcol-<major>.<minor> tags
// are built on that Collector minor.
const Image = "ghcr.io/otelsight/otelsight"

// Drift explains how a target release differs from the one otelsight is
// built against, or is empty when they share major and minor: patch
// releases do not change component behavior.
func Drift(target string) string {
	t, b := semver.FindStringSubmatch(target), semver.FindStringSubmatch(Collector)
	if t == nil || b == nil || (t[1] == b[1] && t[2] == b[2]) {
		return ""
	}
	return fmt.Sprintf("the config targets Collector %s but otelsight runs %s components, so results may differ: "+
		"run the image %s:otelcol-%s.%s (published for the last six Collector minors), or build a binary with "+
		"`otelsight build --to %s`; `otelsight upgrade --to %s` shows what the upgrade changes", target, Collector, Image, t[1], t[2], target, target)
}
