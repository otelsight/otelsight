// Package repo checks repository rules that are not code: the CLAUDE.md
// budget and links, the no-dash style rule and the test file schema.
package repo

import (
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"sort"
	"strings"
	"testing"

	"github.com/paulojmdias/pipetest/internal/config"
)

const root = "../.."

// budget is the byte budget of CLAUDE.md, loaded into every agent session.
// Raise it only with a reason in the PR; detail belongs in docs/.
const budget = 8 * 1024

func TestClaudeMD(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "CLAUDE.md"))
	if err != nil {
		t.Fatal(err)
	}
	if len(b) > budget {
		t.Errorf("CLAUDE.md is %d bytes, over the %d byte budget: move detail to docs/", len(b), budget)
	}
	for _, m := range regexp.MustCompile(`\]\(([^)\s]+)\)`).FindAllStringSubmatch(string(b), -1) {
		target := strings.SplitN(m[1], "#", 2)[0]
		if target == "" || regexp.MustCompile(`^[a-z]+:`).MatchString(target) {
			continue
		}
		if _, err := os.Stat(filepath.Join(root, target)); err != nil {
			t.Errorf("CLAUDE.md links to missing %s", target)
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
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "dist") {
			return filepath.SkipDir
		}
		switch filepath.Ext(p) {
		case ".go", ".md", ".yaml", ".yml", ".json", ".txt", ".sh":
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
	for i := 0; i < typ.NumField(); i++ {
		if k := strings.Split(typ.Field(i).Tag.Get("yaml"), ",")[0]; k != "" && k != "-" {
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

// TestSchemaMatchesTestFile keeps schema/pipetest.schema.json and the Go
// types of the test file in step.
func TestSchemaMatchesTestFile(t *testing.T) {
	b, err := os.ReadFile(filepath.Join(root, "schema", "pipetest.schema.json"))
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
	} {
		if got, want := schemaKeys(t, tc.schema), yamlKeys(tc.goType); !reflect.DeepEqual(got, want) {
			t.Errorf("%s: schema keys %v, Go keys %v", tc.name, got, want)
		}
	}
}
