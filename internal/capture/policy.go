package capture

import (
	"bytes"
	"fmt"
	"os"
	"path"
	"strings"

	"go.yaml.in/yaml/v4"
)

// Policy is a team's redaction policy, committed next to the fixtures so
// every capture and recording applies the same rules:
//
//	rules: [ "hash:user.id", "key:user.email", "regex:ord-[0-9]+" ]
//	default_rules: true     # also the built-in rules (default true)
//	keep_keys: [ service.name, "k8s.*", "http.*" ]   # optional allowlist
type Policy struct {
	Rules        []string `yaml:"rules"`
	DefaultRules *bool    `yaml:"default_rules"`
	KeepKeys     []string `yaml:"keep_keys"`
}

// LoadPolicy reads a policy file. Unknown keys fail.
func LoadPolicy(p string) (Policy, error) {
	var pol Policy
	b, err := os.ReadFile(p)
	if err != nil {
		return pol, fmt.Errorf("redact config: %w", err)
	}
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	if err := dec.Decode(&pol); err != nil {
		return pol, fmt.Errorf("redact config %s: %w", p, err)
	}
	return pol, nil
}

// Defaults reports whether the built-in rules apply.
func (p Policy) Defaults() bool { return p.DefaultRules == nil || *p.DefaultRules }

// ParseKeepKeys checks allowlist patterns (path.Match syntax). Blank lines
// and lines starting with # are skipped, so a file's lines can be passed in.
func ParseKeepKeys(lines []string) ([]string, error) {
	var out []string
	for _, l := range lines {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "#") {
			continue
		}
		if _, err := path.Match(l, ""); err != nil {
			return nil, fmt.Errorf("keep key %q: %w", l, err)
		}
		out = append(out, l)
	}
	return out, nil
}
