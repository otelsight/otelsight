package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestFanout(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	dir := t.TempDir()
	cfg := write(t, filepath.Join(dir, "collector.yaml"), "receivers: {otlp: {protocols: {grpc: {}}}}\nservice: {pipelines: {logs: {receivers: [otlp]}, traces/x: {}}}\n")
	otelsight(t, "fanout", "--config", cfg, "--endpoint", "rec.observability.svc:4317", "--insecure").
		want(t, 0, "logs/otelsight-record:", "endpoint: rec.observability.svc:4317", "--config otelsight-fanout.yaml", "insecure: true")
	out := filepath.Join(dir, "otelsight-fanout.yaml")
	otelsight(t, "fanout", "--config", cfg, "-o", out).want(t, 0, "wrote "+out+": a config to load as one more --config")
	if b, _ := os.ReadFile(out); !strings.Contains(string(b), "otlp_grpc/otelsight-record") {
		t.Errorf("file:\n%s", b)
	}
	values := write(t, filepath.Join(dir, "values.yaml"), "config: {service: {pipelines: {logs: {}}}}\n")
	otelsight(t, "fanout", "--config", values).want(t, 0, "info: config from Helm values config", "config:\n  exporters:", "- otlp\n")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{nil, "--config is required"},
		{[]string{"--config", filepath.Join(dir, "nope.yaml")}, "nope.yaml"},
		{[]string{"--config", cfg, "--pipeline", "traces/x"}, "takes data from a receiver"},
		{[]string{"--config", cfg, "-o", filepath.Join(dir, "missing", "f.yaml")}, "missing"},
	} {
		otelsight(t, append([]string{"fanout"}, tc.args...)...).want(t, 2, tc.want)
	}
}
