package scaffold

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/otelsight/otelsight/internal/config"
)

func load(t *testing.T, name, content string) (*config.Collector, string) {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	c, err := config.Load(context.Background(), p, nil)
	if err != nil {
		t.Fatal(err)
	}
	return c, p
}

const plainConfig = `
receivers: {otlp: {protocols: {grpc: {}}}, filelog: {include: [/var/log/*.log]}}
connectors: {forward: {}}
service:
  pipelines:
    logs: {receivers: [otlp, filelog], exporters: [forward]}
    logs/files: {receivers: [filelog]}
    logs/after: {receivers: [forward]}
    traces: {receivers: [otlp]}
`

func TestFanout(t *testing.T) {
	c, path := load(t, "collector.yaml", plainConfig)
	b, err := Fanout(c, path, "rec:4317", nil, false)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Exporters map[string]map[string]any `yaml:"exporters"`
		Service   struct {
			Pipelines map[string]struct{ Receivers, Exporters []string } `yaml:"pipelines"`
		} `yaml:"service"`
	}
	if err := yaml.Unmarshal(b, &got); err != nil {
		t.Fatal(err)
	}
	if got.Exporters[FanoutExporter]["endpoint"] != "rec:4317" || len(got.Service.Pipelines) != 2 ||
		strings.Join(got.Service.Pipelines["logs/otelsight-record"].Receivers, ",") != "filelog,otlp" ||
		strings.Join(got.Service.Pipelines["traces/otelsight-record"].Receivers, ",") != "otlp" {
		t.Errorf("overlay:\n%s", b)
	}
	if strings.Contains(string(b), "insecure") || !strings.Contains(string(b), "#   otelcol --config "+path+" --config otelsight-fanout.yaml") || FanoutHint(c) != "a config to load as one more --config" {
		t.Errorf("header:\n%s", b)
	}
	// --pipeline picks the input of one pipeline, even one fed by a connector.
	b, _ = Fanout(c, path, "rec:4317", []string{"logs/files"}, true)
	if strings.Contains(string(b), "traces/otelsight-record") || strings.Contains(string(b), "- otlp\n") || !strings.Contains(string(b), "insecure: true") || !strings.Contains(string(b), "TLS is off (--insecure)") {
		t.Errorf("one pipeline:\n%s", b)
	}
	if b, err := Fanout(c, path, "rec:4317", []string{"logs/after"}, false); err == nil || !strings.Contains(err.Error(), "takes data from a receiver") {
		t.Errorf("connector-fed only: %s %v", b, err)
	}
	if _, err := Fanout(c, path, "rec:4317", []string{"nope"}, false); err == nil {
		t.Error("unknown pipeline accepted")
	}
}

func TestFanoutWrapping(t *testing.T) {
	pipes := "service: {pipelines: {logs: {receivers: [otlp]}}}"
	for _, tc := range []struct{ file, content, sel, prefix, how, hint string }{
		{"values.yaml", "config: {" + pipes + "}", "", "config:\n  exporters:", "open-telemetry/opentelemetry-collector -f VALUES -f otelsight-fanout.yaml", "a Helm values file"},
		{"values.yaml", "alternateConfig: {" + pipes + "}", "", "alternateConfig:\n  exporters:", "open-telemetry/opentelemetry-collector -f VALUES", "a Helm values file"},
		{"values.yaml", "collectors: {daemon: {config: {" + pipes + "}}}", "#daemon", "collectors:\n  daemon:\n    config:\n      exporters:", "open-telemetry/opentelemetry-kube-stack -f VALUES -f", "a Helm values file"},
		{"cr.yaml", "kind: OpenTelemetryCollector\nmetadata: {name: gw}\nspec: {config: {" + pipes + "}}", "", "exporters:", "merge it into OpenTelemetryCollector gw", "a snippet to merge"},
	} {
		c, path := load(t, tc.file, tc.content)
		if tc.sel != "" {
			var err error
			if c, err = config.Load(context.Background(), path+tc.sel, nil); err != nil {
				t.Fatal(err)
			}
		}
		b, err := Fanout(c, path+tc.sel, "rec:4317", nil, false)
		if err != nil {
			t.Fatal(err)
		}
		body := string(b)
		if !strings.Contains(body, "\n"+tc.prefix) || !strings.Contains(body, strings.ReplaceAll(tc.how, "VALUES", path)) || !strings.HasPrefix(FanoutHint(c), tc.hint) {
			t.Errorf("%s%s:\n%s", tc.file, tc.sel, body)
		}
	}
}
