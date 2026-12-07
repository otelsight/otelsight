package config

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"slices"
	"sort"
	"strings"

	"go.yaml.in/yaml/v4"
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
	name   string // the selector that picks it: a resource or collector name, qualified when it repeats
	base   string // the resource or collector name, also a selector when it is unique
	ns     string // the resource's metadata.namespace
	key    string // the ConfigMap key
	kind   string // one of the Kind constants
	source string // where it came from, for the info line
	config map[string]any
}

// Where a config came from: the Kind of Collector.Origin.
const (
	KindPlain         = ""               // a Collector config file
	KindConfigMap     = "configmap"      // a ConfigMap key
	KindOperator      = "operator"       // an OpenTelemetryCollector resource
	KindHelmConfig    = "helm-config"    // opentelemetry-collector values: config
	KindHelmAlt       = "helm-alternate" // opentelemetry-collector values: alternateConfig
	KindHelmCollector = "helm-collector" // opentelemetry-kube-stack values: collectors.<name>.config
)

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
func extract(b []byte, selector string) (candidate, error) {
	var docs []map[string]any
	dec := yaml.NewDecoder(bytes.NewReader(b))
	for {
		var d map[string]any
		err := dec.Decode(&d)
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return candidate{}, err
		}
		if d != nil {
			docs = append(docs, d)
		}
	}
	if len(docs) == 1 && selector == "" && plain(docs[0]) {
		return candidate{}, nil
	}
	found, err := extractAll(b)
	if err != nil {
		return candidate{}, err
	}
	var picked []candidate
	var names []string
	for _, c := range found {
		names = append(names, c.name)
		if selector == "" || c.name == selector || c.base == selector {
			picked = append(picked, c)
		}
	}
	sort.Strings(names)
	var pickedNames []string
	for _, c := range picked {
		pickedNames = append(pickedNames, c.name)
	}
	sort.Strings(pickedNames)
	switch {
	case len(found) == 0:
		return candidate{}, errors.New("no Collector config found: want a config with service::pipelines, a ConfigMap or OpenTelemetryCollector manifest, or Helm values (config, alternateConfig, collectors)")
	case len(picked) == 0:
		return candidate{}, fmt.Errorf("no Collector config named %q (have %s)", selector, strings.Join(names, ", "))
	case len(picked) > 1:
		return candidate{}, fmt.Errorf("%d Collector configs (%s): pick one with <file>#<name>", len(picked), strings.Join(pickedNames, ", "))
	}
	return picked[0], nil
}

// plain reports whether a document reads as a Collector config, complete or
// not: parse then names what is missing.
func plain(d map[string]any) bool {
	if isConfig(d) {
		return true
	}
	if cs, err := candidates(d); d["kind"] != nil || err != nil || len(cs) > 0 {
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

func candidates(d map[string]any) ([]candidate, error) {
	meta, _ := d["metadata"].(map[string]any)
	name, _ := meta["name"].(string)
	ns, _ := meta["namespace"].(string)
	switch d["kind"] {
	case "ConfigMap":
		data, _ := d["data"].(map[string]any)
		var out []candidate
		for _, key := range sortedKeys(data) {
			text, _ := data[key].(string)
			var cfg map[string]any
			if yaml.Unmarshal([]byte(text), &cfg) == nil && cfg != nil && isConfig(cfg) {
				out = append(out, candidate{name: name, base: name, ns: ns, key: key, kind: KindConfigMap, source: fmt.Sprintf("ConfigMap %s, key %s", name, key), config: cfg})
			}
		}
		return out, nil
	case "OpenTelemetryCollector":
		spec, _ := d["spec"].(map[string]any)
		cfg, _ := spec["config"].(map[string]any)
		if text, ok := spec["config"].(string); ok { // v1alpha1: the config as a string
			if err := yaml.Unmarshal([]byte(text), &cfg); err != nil {
				return nil, fmt.Errorf("OpenTelemetryCollector %s: spec.config: %w", name, err)
			}
		}
		if cfg != nil && isConfig(cfg) {
			return []candidate{{name: name, base: name, ns: ns, kind: KindOperator, source: "OpenTelemetryCollector " + name, config: cfg}}, nil
		}
		return nil, nil
	}
	if alt, ok := d["alternateConfig"].(map[string]any); ok && isConfig(alt) {
		return []candidate{{name: "alternateConfig", base: "alternateConfig", kind: KindHelmAlt, source: "Helm values alternateConfig", config: alt}}, nil
	}
	if cfg, ok := d["config"].(map[string]any); ok && isConfig(cfg) {
		return []candidate{{name: "config", base: "config", kind: KindHelmConfig, source: "Helm values config, with the chart's default memory_limiter and batch", config: withChartDefaults(cfg)}}, nil
	}
	collectors, _ := d["collectors"].(map[string]any)
	var out []candidate
	for _, key := range sortedKeys(collectors) {
		c, _ := collectors[key].(map[string]any)
		if cfg, ok := c["config"].(map[string]any); ok && isConfig(cfg) {
			out = append(out, candidate{name: key, base: key, kind: KindHelmCollector, source: "Helm values collectors." + key + ".config", config: cfg})
		}
	}
	return out, nil
}

// withChartDefaults adds the chart's default processors and debug exporter
// a values file did not define.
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
	// The chart defines the debug exporter: a values file can name it alone.
	exps, _ := cfg["exporters"].(map[string]any)
	if exps == nil {
		exps = map[string]any{}
	}
	if _, ok := exps["debug"]; !ok {
		exps["debug"] = map[string]any{}
	}
	cfg["exporters"] = exps
	// The chart's default logs, metrics and traces pipelines merge under the
	// ones of the same name: a pipeline that names no receivers keeps the
	// chart's.
	service, _ := cfg["service"].(map[string]any)
	pipes, _ := service["pipelines"].(map[string]any)
	for name, v := range pipes {
		p, _ := v.(map[string]any)
		def, ok := chartReceivers[name]
		if _, set := p["receivers"]; !ok || set || p == nil {
			continue
		}
		p["receivers"] = def
	}
	return cfg
}

// chartReceivers are the receivers of the chart's default pipelines.
var chartReceivers = map[string][]any{
	"logs":    {"otlp"},
	"metrics": {"otlp", "prometheus"},
	"traces":  {"otlp", "jaeger", "zipkin"},
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// Names expands a config path to one path per Collector config it holds:
// path#name for each ConfigMap, OpenTelemetryCollector or kube-stack
// collector of a file that holds several, else path itself (also when the
// path has a selector or cannot be read: loading it reports the error).
func Names(path string) []string {
	file, selector := Split(path)
	b, err := os.ReadFile(file)
	if selector != "" || err != nil {
		return []string{path}
	}
	c, err := extractAll(b)
	if err != nil || len(c) < 2 {
		return []string{path}
	}
	out := make([]string, len(c))
	for i, x := range c {
		out[i] = path + "#" + x.name
	}
	return out
}

// extractAll lists the candidates of every document of a file.
func extractAll(b []byte) ([]candidate, error) {
	var found []candidate
	dec := yaml.NewDecoder(bytes.NewReader(b))
	for {
		var d map[string]any
		err := dec.Decode(&d)
		if errors.Is(err, io.EOF) {
			return qualify(found), nil
		}
		if err != nil {
			return nil, err
		}
		if d != nil {
			cs, err := candidates(d)
			if err != nil {
				return nil, err
			}
			found = append(found, cs...)
		}
	}
}

// qualify gives the configs that share a name a selector each: the first of
// name/key, namespace/name and namespace/name/key that tells them apart from
// each other and from the other configs. Configs no form tells apart (the
// same resource twice) keep the name, and picking them stays an error.
func qualify(found []candidate) []candidate {
	group := map[string][]int{}
	for i, c := range found {
		group[c.name] = append(group[c.name], i)
	}
	forms := []func(c candidate) string{
		func(c candidate) string { return join(c.base, c.key) },
		func(c candidate) string { return join(c.ns, c.base) },
		func(c candidate) string { return join(c.ns, c.base, c.key) },
	}
	for _, name := range slices.Sorted(maps.Keys(group)) {
		idx := group[name]
		if len(idx) < 2 {
			continue
		}
		for _, form := range forms {
			seen := map[string]bool{}
			ok := true
			for _, i := range idx {
				n := form(found[i])
				if seen[n] || (n != name && len(group[n]) > 0) {
					ok = false
					break
				}
				seen[n] = true
			}
			if ok {
				for _, i := range idx {
					found[i].name = form(found[i])
				}
				break
			}
		}
	}
	return found
}

// join joins the parts of a selector that are set with a slash.
func join(parts ...string) string {
	var set []string
	for _, p := range parts {
		if p != "" {
			set = append(set, p)
		}
	}
	return strings.Join(set, "/")
}
