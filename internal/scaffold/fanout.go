package scaffold

import (
	"bytes"
	"fmt"
	"sort"
	"strings"

	"go.opentelemetry.io/collector/pipeline"
	"go.yaml.in/yaml/v3"

	"github.com/otelsight/otelsight/internal/config"
)

// FanoutExporter names the exporter the overlay adds.
const FanoutExporter = "otlp_grpc/otelsight-record"

// Fanout writes a config overlay that copies what enters the processors of
// the selected pipelines (default: every entry pipeline) to otelsight record
// at endpoint. Per signal it adds one pipeline with the same receivers and
// no processors: a receiver feeds every pipeline that lists it, so the
// recorder gets the receivers' output, untouched. The overlay is loaded next
// to the config (a second --config, or a second Helm values file), so the
// config itself is never edited.
//
// The exporter keeps TLS on, its default; insecure turns it off, for a
// recorder reached inside the cluster without TLS.
func Fanout(cfg *config.Collector, configPath, endpoint string, pipelines []string, insecure bool) ([]byte, error) {
	names := pipelines
	if len(names) == 0 {
		names = cfg.PipelineNames()
	}
	receivers := map[pipeline.Signal]map[string]bool{}
	for _, name := range names {
		p, err := cfg.Pipeline(name)
		if err != nil {
			return nil, err
		}
		if len(pipelines) == 0 && !entry(cfg, p) {
			continue
		}
		sig := p.ID.Signal()
		for _, id := range p.Receivers {
			if _, ok := cfg.Connectors[id]; ok {
				continue
			}
			if receivers[sig] == nil {
				receivers[sig] = map[string]bool{}
			}
			receivers[sig][id.String()] = true
		}
	}
	if len(receivers) == 0 {
		return nil, fmt.Errorf("no pipeline of %s takes data from a receiver", configPath)
	}
	pipes := map[string]any{}
	for sig, rs := range receivers {
		list := make([]string, 0, len(rs))
		for r := range rs {
			list = append(list, r)
		}
		sort.Strings(list)
		pipes[sig.String()+"/otelsight-record"] = map[string]any{"receivers": list, "exporters": []string{FanoutExporter}}
	}
	exporter := map[string]any{
		"endpoint": endpoint,
		// Recording must never slow the Collector down: no retries, a small queue.
		"retry_on_failure": map[string]any{"enabled": false},
		"sending_queue":    map[string]any{"queue_size": 100},
	}
	if insecure {
		exporter["tls"] = map[string]any{"insecure": true}
	}
	overlay := map[string]any{
		"exporters": map[string]any{FanoutExporter: exporter},
		"service":   map[string]any{"pipelines": pipes},
	}
	var doc any = overlay
	var how string
	switch cfg.Origin.Kind {
	case config.KindHelmConfig:
		doc = map[string]any{"config": overlay}
		how = "helm upgrade <release> open-telemetry/opentelemetry-collector -f " + strip(configPath) + " -f otelsight-fanout.yaml"
	case config.KindHelmAlt:
		doc = map[string]any{"alternateConfig": overlay}
		how = "helm upgrade <release> open-telemetry/opentelemetry-collector -f " + strip(configPath) + " -f otelsight-fanout.yaml"
	case config.KindHelmCollector:
		doc = map[string]any{"collectors": map[string]any{cfg.Origin.Name: map[string]any{"config": overlay}}}
		how = "helm upgrade <release> open-telemetry/opentelemetry-kube-stack -f " + strip(configPath) + " -f otelsight-fanout.yaml"
	case config.KindConfigMap, config.KindOperator:
		how = "merge it into " + cfg.Source + " (a manifest has no overlay file), and take it out again after recording"
	default:
		how = "otelcol --config " + configPath + " --config otelsight-fanout.yaml"
	}
	var b bytes.Buffer
	fmt.Fprintf(&b, "# otelsight fanout: copies what enters the processors of %s to otelsight record at %s.\n", strip(configPath), endpoint)
	fmt.Fprintf(&b, "# Load it next to the config, on ONE replica, only while recording:\n#   %s\n", how)
	b.WriteString("# Each pipeline below has the same receivers as yours and no processors, so the\n")
	b.WriteString("# recorder sees the data your processors receive. Your own pipelines are unchanged.\n")
	if insecure {
		b.WriteString("# TLS is off (--insecure): for a recorder inside the cluster only.\n")
	}
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	_ = enc.Encode(doc) // plain maps and strings always encode
	return b.Bytes(), nil
}

// strip drops a #name selector from a config path.
func strip(path string) string {
	file, _ := config.Split(path)
	return file
}

// FanoutHint describes the overlay for a reader, like the CLI's info line.
func FanoutHint(cfg *config.Collector) string {
	if strings.HasPrefix(cfg.Origin.Kind, "helm-") {
		return "a Helm values file to pass as one more -f"
	}
	if cfg.Origin.Kind == config.KindPlain {
		return "a config to load as one more --config"
	}
	return "a snippet to merge into the manifest"
}
