// Package config loads Collector configs and otelsight test files.
package config

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"go.opentelemetry.io/collector/component"
	"go.opentelemetry.io/collector/confmap"
	"go.opentelemetry.io/collector/confmap/provider/envprovider"
	"go.opentelemetry.io/collector/confmap/provider/fileprovider"
	"go.opentelemetry.io/collector/confmap/provider/yamlprovider"
	"go.opentelemetry.io/collector/pipeline"
	"go.uber.org/zap"
	"go.yaml.in/yaml/v4"
)

// Collector is the part of a Collector config that otelsight replays:
// processor and connector configs, and the pipelines that wire them.
type Collector struct {
	Processors map[component.ID]map[string]any
	Connectors map[component.ID]map[string]any
	Exporters  map[component.ID]map[string]any // what prices an export: compression, batch size
	Pipelines  map[pipeline.ID]Pipeline
	Source     string // where the config came from when the file is not a Collector config itself
	Origin     Origin
}

// Origin says what kind of file held the config, and under which name.
type Origin struct {
	Kind string // KindPlain, KindConfigMap, KindOperator, KindHelmConfig, KindHelmAlt or KindHelmCollector
	Name string // the resource or collector name
}

// Pipeline is one entry of service::pipelines.
type Pipeline struct {
	ID         pipeline.ID
	Receivers  []component.ID
	Processors []component.ID
	Exporters  []component.ID
}

// Seams for errors the standard library and confmap only return on a broken host.
var (
	absPath     = filepath.Abs
	newResolver = confmap.NewResolver
)

// SetURI converts an otelcol-style --set value (key.path=value or
// key::path=value) to the yaml provider URI otelcol builds for it.
func SetURI(s string) (string, error) {
	before, after, ok := strings.Cut(s, "=")
	if !ok {
		return "", fmt.Errorf("--set %q: missing equal sign", s)
	}
	return "yaml:" + strings.TrimSpace(strings.ReplaceAll(before, ".", "::")) + ": " + strings.TrimSpace(after), nil
}

// Load resolves a Collector config file with ${env:VAR} expansion and --set
// overrides, like otelcol does.
//
// The file may also be a Helm values file or Kubernetes manifests that hold
// a Collector config (see extract); `path#name` picks one of several.
func Load(ctx context.Context, path string, sets []string) (*Collector, error) {
	file, selector := Split(path)
	abs, err := absPath(file)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	b, err := os.ReadFile(abs)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	found, err := extract(b, selector)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	uris := []string{"file:" + abs}
	if found.config != nil {
		out, _ := yaml.Marshal(found.config) // a decoded YAML tree always encodes
		uris[0] = "yaml:" + string(out)
	}
	for _, s := range sets {
		u, setErr := SetURI(s)
		if setErr != nil {
			return nil, setErr
		}
		uris = append(uris, u)
	}
	res, err := newResolver(confmap.ResolverSettings{
		URIs:              uris,
		ProviderFactories: []confmap.ProviderFactory{fileprovider.NewFactory(), envprovider.NewFactory(), yamlprovider.NewFactory()},
		DefaultScheme:     "env",
		ProviderSettings:  confmap.ProviderSettings{Logger: zap.NewNop()},
	})
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	conf, err := res.Resolve(ctx)
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	c, err := parse(conf.ToStringMap())
	if err != nil {
		return nil, fmt.Errorf("config %s: %w", path, err)
	}
	c.Source = found.source
	c.Origin = Origin{Kind: found.kind, Name: found.name}
	return c, nil
}

func parse(raw map[string]any) (*Collector, error) {
	c := &Collector{Pipelines: map[pipeline.ID]Pipeline{}}
	var err error
	if c.Processors, err = components(raw, "processors"); err != nil {
		return nil, err
	}
	if c.Connectors, err = components(raw, "connectors"); err != nil {
		return nil, err
	}
	if c.Exporters, err = components(raw, "exporters"); err != nil {
		return nil, err
	}
	service, _ := raw["service"].(map[string]any)
	pipes, ok := service["pipelines"].(map[string]any)
	if !ok {
		return nil, errors.New("service::pipelines is missing")
	}
	for name, v := range pipes {
		var id pipeline.ID
		if err = id.UnmarshalText([]byte(name)); err != nil {
			return nil, fmt.Errorf("pipeline %q: %w", name, err)
		}
		body, ok := v.(map[string]any)
		if !ok && v != nil {
			return nil, fmt.Errorf("pipeline %s: want a map of receivers, processors and exporters", name)
		}
		p := Pipeline{ID: id}
		for key, dst := range map[string]*[]component.ID{"receivers": &p.Receivers, "processors": &p.Processors, "exporters": &p.Exporters} {
			if *dst, err = ids(body[key]); err != nil {
				return nil, fmt.Errorf("pipeline %s %s: %w", name, key, err)
			}
		}
		c.Pipelines[id] = p
	}
	if err := c.defined(); err != nil {
		return nil, err
	}
	return c, nil
}

// defined checks that every exporter a pipeline references is configured,
// as an exporter or a connector, like the Collector: a typo in a connector
// name must not leave the pipelines behind it unbuilt. Receivers are not
// checked: the Helm charts and their presets define receivers a values
// file only names, and otelsight feeds fixtures in their place.
func (c *Collector) defined() error {
	for _, name := range c.PipelineNames() {
		p, _ := c.Pipeline(name)
		for _, id := range p.Exporters {
			_, isExp := c.Exporters[id]
			_, isConn := c.Connectors[id]
			if !isExp && !isConn {
				return fmt.Errorf("pipeline %s: references exporter %q which is not configured", name, id)
			}
		}
	}
	return nil
}

func components(raw map[string]any, section string) (map[component.ID]map[string]any, error) {
	out := map[component.ID]map[string]any{}
	m, ok := raw[section].(map[string]any)
	if !ok && raw[section] != nil {
		return nil, fmt.Errorf("%s: want a map of component IDs", section)
	}
	for name, v := range m {
		var id component.ID
		if err := id.UnmarshalText([]byte(name)); err != nil {
			return nil, fmt.Errorf("%s %q: %w", section, name, err)
		}
		cfg, ok := v.(map[string]any)
		if !ok && v != nil {
			return nil, fmt.Errorf("%s %s: want a map of settings", section, name)
		}
		out[id] = cfg
	}
	return out, nil
}

func ids(v any) ([]component.ID, error) {
	l, ok := v.([]any)
	if !ok && v != nil {
		return nil, errors.New("want a list of component IDs")
	}
	out := make([]component.ID, 0, len(l))
	for _, e := range l {
		s := fmt.Sprint(e)
		var id component.ID
		if err := id.UnmarshalText([]byte(s)); err != nil {
			return nil, fmt.Errorf("%q: %w", s, err)
		}
		out = append(out, id)
	}
	return out, nil
}

// Pipeline returns one pipeline by ID text, for example "logs/app".
func (c *Collector) Pipeline(name string) (Pipeline, error) {
	var id pipeline.ID
	if err := id.UnmarshalText([]byte(name)); err != nil {
		return Pipeline{}, fmt.Errorf("pipeline %q: %w", name, err)
	}
	p, ok := c.Pipelines[id]
	if !ok {
		return Pipeline{}, fmt.Errorf("pipeline %q is not in service::pipelines (have %s)", name, strings.Join(c.PipelineNames(), ", "))
	}
	return p, nil
}

// PipelineNames lists every pipeline ID, sorted.
func (c *Collector) PipelineNames() []string {
	out := make([]string, 0, len(c.Pipelines))
	for id := range c.Pipelines {
		out = append(out, id.String())
	}
	sort.Strings(out)
	return out
}

// Empty is a config without components or pipelines: the base of a config
// that is new.
func Empty() *Collector {
	return &Collector{Processors: map[component.ID]map[string]any{}, Connectors: map[component.ID]map[string]any{}, Exporters: map[component.ID]map[string]any{}, Pipelines: map[pipeline.ID]Pipeline{}}
}
