package config

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"

	"go.yaml.in/yaml/v4"

	"github.com/otelsight/otelsight/internal/fixture"
)

// DefaultTestFile is the test file `otelsight run` reads without an argument.
const DefaultTestFile = "otelsight.yaml"

// File is a otelsight test file.
type File struct {
	Dir    string   `yaml:"-"` // directory of the file; relative paths start here
	Config string   `yaml:"config"`
	Set    []string `yaml:"set"`
	// CollectorVersion is the release the config runs on: a version, or a
	// builder manifest path. otelsight warns when its own release differs.
	CollectorVersion string `yaml:"collector_version"`
	Tests            []Test `yaml:"tests"`
}

// Test is one test: a fixture through a pipeline, then expectations and/or a snapshot.
type Test struct {
	Name     string           `yaml:"name"`
	Pipeline string           `yaml:"pipeline"`
	Input    string           `yaml:"input"`
	Data     *fixture.Compact `yaml:"data"` // an inline compact fixture, instead of input
	Output   string           `yaml:"output"`
	Expect   *Expect          `yaml:"expect"`
	Snapshot string           `yaml:"snapshot"`
}

// Expect holds the assertions of a test.
type Expect struct {
	Count *Count     `yaml:"count"`
	All   Conditions `yaml:"all"`
	Any   Conditions `yaml:"any"`
	None  Conditions `yaml:"none"`
}

// Conditions are OTTL boolean conditions, written as a string or a list.
type Conditions []string

// UnmarshalYAML accepts a string or a list of strings.
func (c *Conditions) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		*c = Conditions{n.Value}
		return nil
	}
	var l []string
	if err := n.Decode(&l); err != nil {
		return fmt.Errorf("line %d: a condition is a string or a list of strings", n.Line)
	}
	*c = l
	return nil
}

// Count bounds the number of output records. An exact count sets both.
type Count struct {
	Min *int
	Max *int
}

// UnmarshalYAML accepts an int or {min, max}.
func (c *Count) UnmarshalYAML(n *yaml.Node) error {
	if n.Kind == yaml.ScalarNode {
		var v int
		if err := n.Decode(&v); err != nil {
			return fmt.Errorf("line %d: count is an int or {min, max}", n.Line)
		}
		if v < 0 {
			return fmt.Errorf("line %d: count must be 0 or more", n.Line)
		}
		c.Min, c.Max = &v, &v
		return nil
	}
	if n.Kind != yaml.MappingNode {
		return fmt.Errorf("line %d: count is an int or {min, max}", n.Line)
	}
	for i := 0; i+1 < len(n.Content); i += 2 {
		k, v := n.Content[i], n.Content[i+1]
		var x int
		if err := v.Decode(&x); err != nil {
			return fmt.Errorf("line %d: count.%s must be an int", v.Line, k.Value)
		}
		if x < 0 {
			return fmt.Errorf("line %d: count.%s must be 0 or more", v.Line, k.Value)
		}
		switch k.Value {
		case "min":
			c.Min = &x
		case "max":
			c.Max = &x
		default:
			return fmt.Errorf("line %d: unknown key %q in count (allowed: min, max)", k.Line, k.Value)
		}
	}
	if c.Min == nil && c.Max == nil {
		return fmt.Errorf("line %d: count needs min and/or max", n.Line)
	}
	if c.Min != nil && c.Max != nil && *c.Min > *c.Max {
		return fmt.Errorf("line %d: count min %d is more than max %d: no output can pass", n.Line, *c.Min, *c.Max)
	}
	return nil
}

// String renders the bound for reports.
func (c Count) String() string {
	switch {
	case c.Min != nil && c.Max != nil && *c.Min == *c.Max:
		return fmt.Sprintf("%d", *c.Min)
	case c.Min != nil && c.Max != nil:
		return fmt.Sprintf("between %d and %d", *c.Min, *c.Max)
	case c.Min != nil:
		return fmt.Sprintf("at least %d", *c.Min)
	default:
		return fmt.Sprintf("at most %d", *c.Max)
	}
}

// Allows reports whether n is within the bound.
func (c Count) Allows(n int) bool {
	return (c.Min == nil || n >= *c.Min) && (c.Max == nil || n <= *c.Max)
}

// keyed are the test file types, for unknown key errors.
var keyed = map[string]reflect.Type{
	"config.File": reflect.TypeFor[File](), "config.Test": reflect.TypeFor[Test](), "config.Expect": reflect.TypeFor[Expect](),
	"fixture.Compact": reflect.TypeFor[fixture.Compact](), "fixture.CompactScope": reflect.TypeFor[fixture.CompactScope](),
	"fixture.CompactLog": reflect.TypeFor[fixture.CompactLog](), "fixture.CompactSpan": reflect.TypeFor[fixture.CompactSpan](),
	"fixture.CompactEvent": reflect.TypeFor[fixture.CompactEvent](), "fixture.CompactMetric": reflect.TypeFor[fixture.CompactMetric](),
	"fixture.CompactPoint": reflect.TypeFor[fixture.CompactPoint](),
}

// allowed lists the YAML keys of a type, in field order.
func allowed(t reflect.Type) string {
	var keys []string
	for f := range t.Fields() {
		if k, _, _ := strings.Cut(f.Tag.Get("yaml"), ","); k != "-" {
			keys = append(keys, k)
		}
	}
	return strings.Join(keys, ", ")
}

// names a type for people: config.Test is "test", fixture.CompactLog is "data log".
func typeName(t string) string {
	t = strings.ToLower(t[strings.Index(t, ".")+1:])
	if rest, ok := strings.CutPrefix(t, "compact"); ok {
		return strings.TrimSpace("data " + rest)
	}
	return t
}

var unknownField = regexp.MustCompile(`^line (\d+): field (\S+) not found in type (\w+\.\w+)$`)

// ReadTestFile reads and validates a test file. Unknown keys fail.
func ReadTestFile(path string) (*File, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("test file: %w", err)
	}
	f, err := ParseTestFile(b)
	if err != nil {
		return nil, fmt.Errorf("test file %s: %w", path, err)
	}
	abs, err := absPath(path)
	if err != nil {
		return nil, fmt.Errorf("test file %s: %w", path, err)
	}
	f.Dir = filepath.Dir(abs)
	return f, nil
}

// ParseTestFile decodes and validates test file content.
func ParseTestFile(b []byte) (*File, error) {
	dec := yaml.NewDecoder(bytes.NewReader(b))
	dec.KnownFields(true)
	var f File
	if err := dec.Decode(&f); err != nil {
		return nil, friendly(err)
	}
	if err := f.validate(); err != nil {
		return nil, err
	}
	return &f, nil
}

func friendly(err error) error {
	var le *yaml.LoadErrors
	if !errors.As(err, &le) {
		return err
	}
	msgs := make([]string, len(le.Errors))
	for i, le := range le.Errors {
		e := strings.TrimPrefix(le.Error(), "yaml: ")
		if m := unknownField.FindStringSubmatch(e); len(m) == 4 && keyed[m[3]] != nil {
			e = fmt.Sprintf("line %s: unknown key %q in %s (allowed: %s)", m[1], m[2], typeName(m[3]), allowed(keyed[m[3]]))
		}
		msgs[i] = e
	}
	return errors.New(strings.Join(msgs, "; "))
}

func (f *File) validate() error {
	if f.Config == "" {
		return errors.New("config is required: the path to the Collector config")
	}
	if len(f.Tests) == 0 {
		return errors.New("tests is empty")
	}
	seen := map[string]bool{}
	for i, t := range f.Tests {
		if t.Name == "" {
			return fmt.Errorf("tests[%d]: name is required", i)
		}
		if seen[t.Name] {
			return fmt.Errorf("test %q: name is used twice", t.Name)
		}
		seen[t.Name] = true
		switch {
		case t.Pipeline == "":
			return fmt.Errorf("test %q: pipeline is required", t.Name)
		case t.Input == "" && t.Data == nil:
			return fmt.Errorf("test %q: input or data is required", t.Name)
		case t.Input != "" && t.Data != nil:
			return fmt.Errorf("test %q: set input or data, not both", t.Name)
		case t.Expect == nil && t.Snapshot == "":
			return fmt.Errorf("test %q: needs expect and/or snapshot", t.Name)
		case t.Expect != nil && t.Expect.Count == nil && len(t.Expect.All)+len(t.Expect.Any)+len(t.Expect.None) == 0:
			return fmt.Errorf("test %q: expect checks nothing: set count, all, any or none", t.Name)
		}
	}
	return nil
}

// Path resolves p relative to the test file's directory.
func (f *File) Path(p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(f.Dir, p)
}
