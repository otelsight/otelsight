package cli

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"go.yaml.in/yaml/v4"
)

// SettingsFile is the CLI settings file otelsight finds in the working
// directory or a parent, up to the repository root.
const SettingsFile = "otelsight.settings.yaml"

// SettingsEnv names a settings file explicitly, like --settings.
const SettingsEnv = "OTELSIGHT_SETTINGS"

// pathFlags take a path: a relative one in the settings file is relative to
// the file's folder, wherever otelsight runs.
var pathFlags = map[string]bool{
	"base-config": true, "config": true, "fixtures": true, "input": true, "json-out": true, "keep-keys-from": true, "manifest": true, "path": true,
	"out": true, "out-dir": true, "test-file": true, "output": true, "redact-config": true, "source": true, "dir": true, "collector-version": true,
}

var versionLike = regexp.MustCompile(`^v?\d+\.\d+\.\d+$`)

// getwd is a seam for a working directory that is gone, which a test cannot
// provoke portably.
var getwd = os.Getwd

// findSettings returns the settings file to use: --settings, else
// $OTELSIGHT_SETTINGS, else the nearest otelsight.settings.yaml from the
// working directory up to the directory holding .git. Empty: none.
func findSettings(explicit string) (string, error) {
	if explicit != "" {
		return explicit, nil
	}
	if env := os.Getenv(SettingsEnv); env != "" {
		return env, nil
	}
	dir, err := getwd()
	if err != nil {
		return "", err
	}
	for {
		p := filepath.Join(dir, SettingsFile)
		if _, err := os.Stat(p); err == nil {
			return p, nil
		}
		if _, err := os.Stat(filepath.Join(dir, ".git")); err == nil {
			return "", nil
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

// applySettings sets every flag of cmd that the command line left unset
// from the settings file: the command's own section first, then the top
// level. report runs diff, so the flags it passes on to diff also read the
// diff section, between its own and the top level. Unknown keys fail, so a
// typo never goes unnoticed.
func applySettings(cmd *cobra.Command, path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("settings: %w", err)
	}
	var raw map[string]any
	if err := yaml.Unmarshal(b, &raw); err != nil {
		return fmt.Errorf("settings %s: %w", path, err)
	}
	if err := validate(cmd.Root(), raw); err != nil {
		return fmt.Errorf("settings %s: %w", path, err)
	}
	section, _ := raw[cmd.Name()].(map[string]any)
	var diffSection map[string]any
	if cmd.Name() == "report" {
		diffSection, _ = raw["diff"].(map[string]any)
	}
	sections := map[string]bool{}
	for _, c := range cmd.Root().Commands() {
		sections[c.Name()] = true
	}
	dir := filepath.Dir(path)
	var errs []error
	cmd.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Changed || f.Name == "help" || f.Name == "settings" {
			return
		}
		v, ok := section[f.Name]
		if !ok && (f.Name == "config" || slices.Contains(reportForward, f.Name)) {
			v, ok = diffSection[f.Name]
		}
		if !ok {
			// A top-level key that names a command is its section, never a
			// value: run: holds the run command's flags, not --run.
			if sections[f.Name] {
				return
			}
			if v, ok = raw[f.Name]; !ok {
				return
			}
		}
		vals := values(v)
		if len(vals) == 0 {
			return // an empty value or list sets nothing, like a missing key
		}
		single := f.Value.Type() != "stringSlice" && f.Value.Type() != "stringArray"
		if f.Name == "config" && single && (len(vals) > 1 || strings.ContainsAny(vals[0], "*?[")) {
			errs = append(errs, fmt.Errorf("config: several configs are for otelsight report (the Action, the GitLab include): pass --config to pick one"))
			return
		}
		if single && len(vals) > 1 {
			vals = []string{strings.Join(vals, ",")} // a list for a comma-separated flag, like fail-on
		}
		for _, s := range vals {
			if pathFlags[f.Name] && !filepath.IsAbs(s) && !versionLike.MatchString(s) {
				s = filepath.Join(dir, s)
			}
			if err := cmd.Flags().Set(f.Name, s); err != nil {
				errs = append(errs, fmt.Errorf("%s: %w", f.Name, err))
			}
		}
	})
	if len(errs) > 0 {
		return fmt.Errorf("settings %s: %w", path, errors.Join(errs...))
	}
	return nil
}

// values renders a YAML value as flag arguments: a list gives one per item,
// an empty value none.
func values(v any) []string {
	if v == nil {
		return nil
	}
	if l, ok := v.([]any); ok {
		out := make([]string, len(l))
		for i, x := range l {
			out[i] = fmt.Sprint(x)
		}
		return out
	}
	return []string{fmt.Sprint(v)}
}

// validate checks every key: a top-level key is a command section or a flag
// some command has; a key in a section is a flag of that command.
func validate(root *cobra.Command, raw map[string]any) error {
	commands := map[string]*cobra.Command{}
	known := map[string]bool{}
	for _, c := range root.Commands() {
		if c.Hidden || c.Name() == "help" || c.Name() == "completion" {
			continue
		}
		commands[c.Name()] = c
		c.Flags().VisitAll(func(f *pflag.Flag) { known[f.Name] = true })
	}
	for _, k := range sortedKeys(raw) {
		c, isCmd := commands[k]
		switch {
		case isCmd:
			section, ok := raw[k].(map[string]any)
			if !ok && raw[k] != nil {
				return fmt.Errorf("%s: want a map of %s flags", k, k)
			}
			for _, f := range sortedKeys(section) {
				if c.Flags().Lookup(f) == nil || f == "help" {
					return fmt.Errorf("unknown key %q in %s (flags: %s)", f, k, flagNames(c))
				}
			}
		case !known[k] || k == "help" || k == "settings":
			return fmt.Errorf("unknown key %q: want a command (%s) or a flag name", k, strings.Join(sortedKeys(toAny(commands)), ", "))
		}
	}
	return nil
}

func flagNames(c *cobra.Command) string {
	var names []string
	c.Flags().VisitAll(func(f *pflag.Flag) {
		if f.Name != "help" && f.Name != "settings" && !f.Hidden {
			names = append(names, f.Name)
		}
	})
	sort.Strings(names)
	return strings.Join(names, ", ")
}

func toAny(m map[string]*cobra.Command) map[string]any {
	out := make(map[string]any, len(m))
	for k := range m {
		out[k] = nil
	}
	return out
}

func sortedKeys(m map[string]any) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}
