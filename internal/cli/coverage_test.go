package cli

import (
	"path/filepath"
	"testing"
)

func TestCoverage(t *testing.T) {
	t.Setenv(SettingsEnv, "")
	dir := example(t)
	cfg, fx := filepath.Join(dir, "collector.yaml"), filepath.Join(dir, "fixtures", "*.otlp.json")
	otelsight(t, "coverage", "--config", cfg, "--fixtures", fx).
		want(t, 0, "logs/app: 56 records in, from 3 fixtures", "filter/health                56 -> 28 (-28)", "matches 24 of 56", "every condition and route is reached by the fixtures")
	otelsight(t, "coverage", "--config", cfg, "--fixtures", fx, "--format", "json", "--pipeline", "traces").want(t, 0, `"pipeline": "traces"`, `"matched": 4`)
	health := filepath.Join(dir, "fixtures", "health.otlp.json")
	otelsight(t, "coverage", "--config", cfg, "--fixtures", health, "--strict").want(t, 1, "GAP filter/health: no record matches", "gaps: record more traffic")
	otelsight(t, "coverage", "--config", cfg, "--fixtures", health).want(t, 0, "GAP")
	spans := write(t, filepath.Join(dir, "only.yaml"), "service: {pipelines: {metrics: {}}}\n")
	otelsight(t, "coverage", "--config", spans, "--fixtures", fx).want(t, 0, "no pipeline has fixtures of its signal")
	long := write(t, filepath.Join(dir, "long.yaml"), "processors:\n  filter:\n    error_mode: ignore\n    logs: {log_record: ['ParseJSON(body)[\"a_very_long_key_name_to_make_this_condition_longer_than_eighty_characters\"] == 1']}\nservice: {pipelines: {logs/app: {processors: [filter]}}}\n")
	otelsight(t, "coverage", "--config", long, "--fixtures", fx).want(t, 0, "...  not evaluated:")
	conn := "../../examples/connectors/"
	otelsight(t, "coverage", "--config", conn+"collector.yaml", "--fixtures", conn+"fixtures/*", "--pipeline", "logs/in").
		want(t, 0, "  -> logs/payments             3 records")
	otelsight(t, "run", "../../examples/helm/otelsight.yaml").want(t, 0, "info: config from Helm values config", "2 passed")
	for _, tc := range []struct {
		args []string
		want string
	}{
		{[]string{"--config", cfg}, "--config and --fixtures are required"},
		{[]string{"--config", cfg, "--fixtures", fx, "--format", "html"}, `--format "html"`},
		{[]string{"--config", filepath.Join(dir, "nope.yaml"), "--fixtures", fx}, "nope.yaml"},
		{[]string{"--config", cfg, "--fixtures", filepath.Join(dir, "none*")}, "no file matches"},
		{[]string{"--config", cfg, "--fixtures", fx, "--pipeline", "logs/x"}, `pipeline "logs/x"`},
	} {
		otelsight(t, append([]string{"coverage"}, tc.args...)...).want(t, 2, tc.want)
	}
}
