package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"
	"strings"

	"go.yaml.in/yaml/v3"
)

// chartProcessors are the processors the opentelemetry-collector Helm chart
// defines in its default config. A values file's `config` is merged over
// that default, so its pipelines may name them without defining them.
func chartProcessors() map[string]any {
	return map[string]any{
		"batch":          map[string]any{},
		"memory_limiter": map[string]any{"check_interval": "5s", "limit_percentage": 80, "spike_limit_percentage": 25},
	}
}

// candidate is one Collector config found in a file.
type candidate struct {
	name   string // the selector that picks it: a resource or collector name
	source string // where it came from, for the info line
	config map[string]any
}

// Split separates a config path from its `#name` selector. A path that
// exists as written has no selector, even with a # in it.
func Split(path string) (file, selector string) {
	if _, err := os.Stat(path); err == nil {
		return path, ""
	}
	if i := strings.LastIndex(path, "#"); i > 0 {
		return path[:i], path[i+1:]
	}
	return path, ""
}

// extract finds the Collector config in a file. It returns nil for a plain
// Collector config, which otelcol's own file provider reads. Otherwise it
// looks for, in this order of documents:
//   - a Kubernetes ConfigMap whose data holds a config (the Helm chart's `relay` key);
//   - an OpenTelemetryCollector resource of the operator (spec.config);
//   - Helm values: `alternateConfig`, or `config` (opentelemetry-collector chart,
//     merged over the chart's default processors), or `collectors.<name>.config`
//     (opentelemetry-kube-stack).
//
// selector picks one by name when the file holds several.
func extract(b []byte, selector string) (map[string]any, string, error) {
	var docs []map[string]any
	dec := yaml.NewDecoder(bytes.NewReader(b))
	for {
		var d map[string]any
		err := dec.Decode(&d)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return nil, "", err
		}
		if d != nil {
			docs = append(docs, d)
		}
	}
	if len(docs) == 1 && selector == "" && plain(docs[0]) {
		return nil, "", nil
	}
	var found []candidate
	for _, d := range docs {
		found = append(found, candidates(d)...)
	}
	var picked []candidate
	var names []string
	for _, c := range found {
		names = append(names, c.name)
		if selector == "" || c.name == selector {
			picked = append(picked, c)
		}
	}
	sort.Strings(names)
	switch {
	case len(found) == 0:
		return nil, "", errors.New("no Collector config found: want a config with service::pipelines, a ConfigMap or OpenTelemetryCollector manifest, or Helm values (config, alternateConfig, collectors)")
	case len(picked) == 0:
		return nil, "", fmt.Errorf("no Collector config named %q (have %s)", selector, strings.Join(names, ", "))
	case len(picked) > 1:
		return nil, "", fmt.Errorf("%d Collector configs (%s): pick one with <file>#<name>", len(picked), strings.Join(names, ", "))
	}
	return picked[0].config, picked[0].source, nil
}

// plain reports whether a document reads as a Collector config, complete or
// not: parse then names what is missing.
func plain(d map[string]any) bool {
	if isConfig(d) {
		return true
	}
	if d["kind"] != nil || len(candidates(d)) > 0 {
		return false
	}
	for _, k := range []string{"service", "receivers", "processors", "exporters", "connectors", "extensions"} {
		if _, ok := d[k]; ok {
			return true
		}
	}
	return false
}

// isConfig reports whether a document is a Collector config itself.
func isConfig(d map[string]any) bool {
	service, ok := d["service"].(map[string]any)
	if !ok {
		return false
	}
	_, ok = service["pipelines"]
	return ok
}

func candidates(d map[string]any) []candidate {
	meta, _ := d["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	switch d["kind"] {
	case "ConfigMap":
		data, _ := d["data"].(map[string]any)
		var out []candidate
		for _, key := range sortedKeys(data) {
			text, _ := data[key].(string)
			var cfg map[string]any
			if yaml.Unmarshal([]byte(text), &cfg) == nil && cfg != nil && isConfig(cfg) {
				out = append(out, candidate{name: name, source: fmt.Sprintf("ConfigMap %s, key %s", name, key), config: cfg})
			}
		}
		return out
	case "OpenTelemetryCollector":
		spec, _ := d["spec"].(map[string]any)
		cfg, _ := spec["config"].(map[string]any)
		if text, ok := spec["config"].(string); ok { // v1alpha1: the config as a string
			_ = yaml.Unmarshal([]byte(text), &cfg)
		}
		if cfg != nil && isConfig(cfg) {
			return []candidate{{name: name, source: "OpenTelemetryCollector " + name, config: cfg}}
		}
		return nil
	}
	if alt, ok := d["alternateConfig"].(map[string]any); ok && isConfig(alt) {
		return []candidate{{name: "alternateConfig", source: "Helm values alternateConfig", config: alt}}
	}
	if cfg, ok := d["config"].(map[string]any); ok && isConfig(cfg) {
		return []candidate{{name: "config", source: "Helm values config, with the chart's default memory_limiter and batch", config: withChartDefaults(cfg)}}
	}
	collectors, _ := d["collectors"].(map[string]any)
	var out []candidate
	for _, key := range sortedKeys(collectors) {
		c, _ := collectors[key].(map[string]any)
		if cfg, ok := c["config"].(map[string]any); ok && isConfig(cfg) {
			out = append(out, candidate{name: key, source: "Helm values collectors." + key + ".config", config: cfg})
		}
	}
	return out
}

// withChartDefaults adds the chart's default processors a values file did
// not define.
func withChartDefaults(cfg map[string]any) map[string]any {
	procs, _ := cfg["processors"].(map[string]any)
	if procs == nil {
		procs = map[string]any{}
	}
	for k, v := range chartProcessors() {
		if _, ok := procs[k]; !ok {
			procs[k] = v
		}
	}
	cfg["processors"] = procs
	return cfg
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
