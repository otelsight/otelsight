package lint

import (
	"fmt"
	"testing"
)

func TestKeys(t *testing.T) {
	cfg := load(t, `
processors:
  filter/env:
    error_mode: ignore
    logs:
      log_record: ['resource.attributes["env"] == "staging"', 'attributes["url.path"] == "/healthz"', 'IsMatch(attributes["url.path"], "^/x")', 'scope.attributes["lib"] == "a\"b"']
    log_conditions:
      - context: resource
        conditions: ['attributes["team"] != nil']
      - context: scope
        conditions: ['attributes["lib"] == "a\"b"']
  attributes/drop:
    actions: [{key: user.email, action: delete}, {key: added, action: insert, value: x}, {action: delete}]
  resource/hash:
    attributes: [{key: host.name, action: hash}]
connectors:
  routing:
    table:
      - condition: 'log.attributes["tenant"] == "acme"'
        pipelines: [logs/acme]
      - condition: 'attributes["tenant"] == "globex"'
        pipelines: [logs/acme]
  spanmetrics:
    dimensions: [{name: http.route}, {default: x}]
  forward: {}
service:
  pipelines:
    logs: {processors: [filter/env, attributes/drop, resource/hash], exporters: [routing, otlp_grpc]}
    logs/acme: {receivers: [routing], exporters: [forward]}
    logs/end: {receivers: [forward]}
    traces: {exporters: [spanmetrics]}
    metrics: {receivers: [spanmetrics]}
exporters:
  otlp_grpc: {endpoint: example.com:4317}
`)
	got := fmt.Sprint(Keys(cfg, "logs"))
	want := `[{record tenant [acme globex]} {record url.path [/healthz]} {record user.email [example]} {resource env [staging]} {resource host.name [example]} {resource team [example]} {scope lib [a\"b]}]`
	if got != want {
		t.Errorf("got  %s\nwant %s", got, want)
	}
	if got := fmt.Sprint(Keys(cfg, "traces")); got != "[{record http.route [example]}]" {
		t.Errorf("traces: %s", got)
	}
	if Keys(cfg, "missing") != nil || Keys(cfg, "metrics") != nil {
		t.Error("no keys")
	}
}
