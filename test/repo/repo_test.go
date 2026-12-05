// Package repo checks repository rules that are not code: AGENTS.md (its
// budget and links, CLAUDE.md pointing at it), the no-dash style rule and the test file schema.
package repo

import (
	"encoding/json"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"go.yaml.in/yaml/v4"

	"github.com/otelsight/otelsight/internal/cli"
	"github.com/otelsight/otelsight/internal/config"
	"github.com/otelsight/otelsight/internal/fixture"
)

const root = "../.."

// budget is the byte budget of AGENTS.md, loaded into every agent session.
// Raise it only with a reason in the PR; detail belongs in docs/ or CONTRIBUTING.md.
const budget = 8 * 1024

func TestAgentsMD(t *testing.T) {
	if b, err := os.ReadFile(filepath.Join(root, "CLAUDE.md")); err != nil || string(b) != "@AGENTS.md\n" {
		t.Errorf("CLAUDE.md must be the single line @AGENTS.md (err %v)", err)
	}
	b, err := os.ReadFile(filepath.Join(root, "AGENTS.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > budget {
		t.Errorf("AGENTS.md is %d bytes, over the %d byte budget: move detail to docs/", len(b), budget)
	}
	for _, m := range regexp.MustCompile(`\]\(([^)\s]+)\)`).FindAllStringSubmatch(string(b), -1) {
		target, _, _ := strings.Cut(m[1], "#")
		if target == "" || regexp.MustCompile(`^[a-z]+:`).MatchString(target) {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, target)); err != nil {
			t.Errorf("AGENTS.md links to missing %s", target)
		}
	}
}

// TestNoDashes enforces the style rule: no em or en dashes in docs,
// comments or output text.
func TestNoDashes(t *testing.T) {
	err := filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Generated or installed, not ours: git, release and site output, the
		// make tools, the site's packages and cache, coverage data.
		switch d.Name() {
		case ".git", "dist", ".tools", "node_modules", ".astro", ".cover", "bin":
			if d.IsDir() {
				return filepath.SkipDir
			}
		}
		switch filepath.Ext(p) {
		case ".go", ".md", ".yaml", ".yml", ".json", ".txt", ".sh", ".html", ".css", ".astro", ".mjs", ".ts":
		default:
			return nil
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for i, line := range strings.Split(string(b), "\n") {
			if strings.ContainsAny(line, "\u2013\u2014") {
				t.Errorf("%s:%d has an em or en dash", p, i+1)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

func yamlKeys(v any) []string {
	var out []string
	typ := reflect.TypeOf(v)
	for field := range typ.Fields() {
		if k, _, _ := strings.Cut(field.Tag.Get("yaml"), ","); k != "" && k != "-" {
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

func schemaKeys(t *testing.T, obj map[string]any) []string {
	t.Helper()
	props, _ := obj["properties"].(map[string]any)
	var out []string
	for k := range props {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// TestSchemaMatchesTestFile keeps schema/otelsight.schema.json and the Go
// types of the test file in step.
func TestSchemaMatchesTestFile(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "schema", "otelsight.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s map[string]any
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	defs := s["$defs"].(map[string]any)
	for _, tc := range []struct {
		name   string
		schema map[string]any
		goType any
	}{
		{"file", s, config.File{}},
		{"test", defs["test"].(map[string]any), config.Test{}},
		{"expect", defs["expect"].(map[string]any), config.Expect{}},
		{"data", defs["data"].(map[string]any), fixture.Compact{}},
		{"scope", defs["data"].(map[string]any)["properties"].(map[string]any)["scope"].(map[string]any), fixture.CompactScope{}},
		{"log", defs["log"].(map[string]any), fixture.CompactLog{}},
		{"span", defs["span"].(map[string]any), fixture.CompactSpan{}},
		{"event", defs["event"].(map[string]any), fixture.CompactEvent{}},
		{"metric", defs["metric"].(map[string]any), fixture.CompactMetric{}},
		{"point", defs["point"].(map[string]any), fixture.CompactPoint{}},
	} {
		if got, want := schemaKeys(t, tc.schema), yamlKeys(tc.goType); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: schema keys %v, Go keys %v", tc.name, got, want)
		}
	}
}

// TestBinaryLinksCodecs checks the otelsight binary itself, not a test
// binary: a Collector's otlp exporter sends gzip by default, and a codec
// registered only by a test file would hide a recorder that rejects it.
func TestBinaryLinksCodecs(t *testing.T) {
	out, err := exec.Command("go", "list", "-deps", "../../cmd/otelsight").Output()
	if err != nil {
		t.Fatal(err)
	}
	deps := map[string]bool{}
	for l := range strings.SplitSeq(string(out), "\n") {
		deps[l] = true
	}
	for _, pkg := range []string{
		"google.golang.org/grpc/encoding/gzip",
		"go.opentelemetry.io/collector/config/configgrpc/internal/grpccompression/zstd",
		"go.opentelemetry.io/collector/config/configgrpc/internal/grpccompression/snappy",
	} {
		if !deps[pkg] {
			t.Errorf("cmd/otelsight does not link %s", pkg)
		}
	}
}

// TestDocsLinks checks every docs link: relative ones resolve inside docs/,
// and GitHub links to this repository's main branch name existing paths.
func TestDocsLinks(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	link := regexp.MustCompile(`\]\(([^)\s]+)\)`)
	gh := regexp.MustCompile(`^https://github\.com/otelsight/otelsight/(?:blob|tree)/main/(.+)$`)
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for _, m := range link.FindAllStringSubmatch(string(b), -1) {
			target, _, _ := strings.Cut(m[1], "#")
			var p string
			switch {
			case target == "":
				continue
			case gh.MatchString(target):
				p = filepath.Join(root, gh.FindStringSubmatch(target)[1])
			case regexp.MustCompile(`^[a-z]+:`).MatchString(target):
				continue
			default:
				p = filepath.Join(filepath.Dir(f), target)
				if rel, _ := filepath.Rel(filepath.Join(root, "docs"), p); strings.HasPrefix(rel, "..") {
					t.Errorf("%s: %s leaves docs/ (the site would break it): link to GitHub instead", f, m[1])
					continue
				}
			}
			if _, err := os.Stat(p); err != nil {
				t.Errorf("%s links to missing %s", f, m[1])
			}
		}
	}
}

// TestDocsSEO keeps every page of the site findable: a search title that fits a
// results page and a description of its own, both in the page's front matter.
func TestDocsSEO(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join(root, "docs", "*.md"))
	seen := map[string]string{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		parts := strings.SplitN(string(b), "---\n", 3)
		if len(parts) != 3 || parts[0] != "" {
			t.Errorf("%s: no front matter: add a title and a description", f)
			continue
		}
		var meta struct{ Title, Description string }
		if err := yaml.Unmarshal([]byte(parts[1]), &meta); err != nil {
			t.Errorf("%s: front matter: %v", f, err)
			continue
		}
		// The rendered title gets " | otelsight" unless it names otelsight (scripts/sync-docs.mjs in otelsight.io).
		title := meta.Title
		if !strings.Contains(title, "otelsight") {
			title += " | otelsight"
		}
		if meta.Title == "" || len(title) > 60 {
			t.Errorf("%s: the search title %q must be set and fit 60 characters (%d)", f, title, len(title))
		}
		if n := len(meta.Description); n < 110 || n > 160 {
			t.Errorf("%s: the description must be 110 to 160 characters, it is %d", f, n)
		}
		if other, ok := seen[meta.Description]; ok {
			t.Errorf("%s: same description as %s", f, other)
		}
		seen[meta.Description] = f
	}
}

// TestSettingsSchemaMatchesFlags keeps schema/otelsight.settings.schema.json
// in step with the CLI: a section per command holding its flags, and every
// flag at the top level.
func TestSettingsSchemaMatchesFlags(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "schema", "otelsight.settings.schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Properties map[string]struct {
			Properties map[string]any `json:"properties"`
		} `json:"properties"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		t.Fatal(err)
	}
	want := map[string]bool{}
	for cmd, flags := range cli.SettingsKeys() {
		want[cmd] = true
		got := make([]string, 0, len(s.Properties[cmd].Properties))
		for k := range s.Properties[cmd].Properties {
			got = append(got, k)
		}
		sort.Strings(got)
		if !reflect.DeepEqual(got, flags) {
			t.Errorf("section %s: schema %v, flags %v", cmd, got, flags)
		}
		for _, f := range flags {
			want[f] = true
		}
	}
	for k := range s.Properties {
		if !want[k] {
			t.Errorf("schema has %q, which is no command or flag", k)
		}
		delete(want, k)
	}
	for k := range want {
		t.Errorf("schema lacks %q", k)
	}
}

// TestActionYAML parses action.yml (the e2e tests run its scripts, not the
// file) and checks every input is handed to a step.
func TestActionYAML(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var a struct {
		Inputs map[string]any `yaml:"inputs"`
	}
	if err := yaml.Unmarshal(b, &a); err != nil {
		t.Fatalf("action.yml: %v", err)
	}
	for name := range a.Inputs {
		if !regexp.MustCompile(`inputs\.` + regexp.QuoteMeta(name) + `[^A-Za-z0-9_-]`).Match(b) {
			t.Errorf("input %s is not used by any step", name)
		}
	}
}
