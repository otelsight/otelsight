package upgrade

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otelsight/otelsight/internal/diff"
	"github.com/otelsight/otelsight/internal/version"
)

func errContains(err error, want string) bool {
	return err != nil && strings.Contains(err.Error(), want)
}

func TestExec(t *testing.T) {
	out, err := Exec(t.Context(), t.TempDir(), "echo", "hi")
	if err != nil || string(out) != "hi\n" {
		t.Errorf("echo = %q, %v", out, err)
	}
	if _, err := Exec(t.Context(), t.TempDir(), "sh", "-c", "echo oops; exit 3"); !errContains(err, "sh -c echo oops; exit 3: exit status 3: oops") {
		t.Errorf("failing command: %v", err)
	}
}

const goModJSON = `{"Require":[
{"Path":"go.opentelemetry.io/collector/processor/batchprocessor","Version":"v0.166.0"},
{"Path":"go.opentelemetry.io/collector/pdata","Version":"v1.72.0"},
{"Path":"github.com/open-telemetry/opentelemetry-collector-contrib/processor/filterprocessor","Version":"v0.166.0"},
{"Path":"github.com/open-telemetry/opentelemetry-collector-contrib/pkg/x","Version":"v0.166.0","Indirect":true},
{"Path":"github.com/spf13/cobra","Version":"v1.10.2"}]}`

// fakeGo answers go commands; fail names a step that errors.
type fakeGo struct {
	fail, modJSON, download string
	calls                   []string
}

func (f *fakeGo) run(_ context.Context, _, name string, args ...string) ([]byte, error) {
	call := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, call)
	if f.fail != "" && strings.HasPrefix(call, f.fail) {
		return nil, errors.New(f.fail + " failed")
	}
	switch {
	case strings.HasPrefix(call, "go mod download"):
		return []byte(f.download), nil
	case strings.HasPrefix(call, "go mod edit"):
		return []byte(f.modJSON), nil
	}
	return nil, nil
}

func source(t *testing.T) string {
	t.Helper()
	src := t.TempDir()
	if err := os.WriteFile(filepath.Join(src, "go.mod"), []byte("module x\n"), 0o444); err != nil {
		t.Fatal(err)
	}
	return src
}

func TestBuild(t *testing.T) {
	ctx := t.Context()
	src := source(t)
	f := &fakeGo{modJSON: goModJSON}
	work := t.TempDir()
	// A contrib-only patch release: core has no v0.167.1 tag, so core goes to the v0.167 minor.
	bin, err := Build(ctx, Options{To: "v0.167.1", Source: src, Work: work, Run: f.run})
	if err != nil {
		t.Fatal(err)
	}
	if bin != filepath.Join(work, "otelsight-v0.167.1") {
		t.Errorf("bin = %s", bin)
	}
	calls := strings.Join(f.calls, "\n")
	for _, want := range []string{
		"go get go.opentelemetry.io/collector/processor/batchprocessor@v0.167 github.com/open-telemetry/opentelemetry-collector-contrib/processor/filterprocessor@v0.167.1\n",
		"go mod tidy\n",
		"go build -ldflags -X github.com/otelsight/otelsight/internal/version.Collector=v0.167.1 -X github.com/otelsight/otelsight/internal/version.Version=dev+v0.167.1 -o " + bin + " ./cmd/otelsight",
	} {
		if !strings.Contains(calls+"\n", want) {
			t.Errorf("missing call %q in\n%s", want, calls)
		}
	}
	if _, err := os.Stat(filepath.Join(work, "src", "go.mod")); err != nil {
		t.Errorf("source not copied: %v", err)
	}
}

func TestBuildFromModuleCache(t *testing.T) {
	ctx := t.Context()
	defer func(v string) { version.Version = v }(version.Version)
	if _, err := Build(ctx, Options{To: "v0.167.0", Work: t.TempDir()}); !errContains(err, "pass --source") {
		t.Errorf("dev build: %v", err)
	}
	version.Version = "v0.1.0"
	src := source(t)
	f := &fakeGo{modJSON: goModJSON, download: `{"Dir":"` + src + `"}`}
	if _, err := Build(ctx, Options{To: "v0.167.0", Work: t.TempDir(), Run: f.run}); err != nil {
		t.Fatal(err)
	}
	if f.calls[0] != "go mod download -json github.com/otelsight/otelsight@v0.1.0" {
		t.Errorf("first call = %s", f.calls[0])
	}
	for _, tc := range []struct{ name, download, fail, err string }{
		{"download fails", "", "go mod download", "go mod download failed"},
		{"no dir", `{}`, "", "no source directory"},
		{"bad json", `nope`, "", "no source directory"},
	} {
		f := &fakeGo{modJSON: goModJSON, download: tc.download, fail: tc.fail}
		if _, err := Build(ctx, Options{To: "v0.167.0", Work: t.TempDir(), Run: f.run}); !errContains(err, tc.err) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

func TestBuildErrors(t *testing.T) {
	ctx := t.Context()
	src := source(t)
	if _, err := Build(ctx, Options{To: "1.0", Source: src}); !errContains(err, "want a v0.x.y") {
		t.Errorf("bad --to: %v", err)
	}
	work := t.TempDir()
	if err := os.WriteFile(filepath.Join(work, "src"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Build(ctx, Options{To: "v0.1.0", Source: src, Work: work, Run: (&fakeGo{}).run}); !errContains(err, "copy "+src) {
		t.Errorf("copy: %v", err)
	}
	for _, tc := range []struct{ name, modJSON, fail, err string }{
		{"mod edit", goModJSON, "go mod edit", "go mod edit failed"},
		{"mod json", "nope", "", "go mod edit -json:"},
		{"no collector", `{"Require":[{"Path":"github.com/spf13/cobra","Version":"v1.10.2"}]}`, "", "requires no v0 Collector module"},
		{"get", goModJSON, "go get", "go get failed"},
		{"tidy", goModJSON, "go mod tidy", "go mod tidy failed"},
		{"build", goModJSON, "go build", "go build failed"},
	} {
		f := &fakeGo{modJSON: tc.modJSON, fail: tc.fail}
		if _, err := Build(ctx, Options{To: "v0.167.0", Source: src, Work: t.TempDir(), Run: f.run}); !errContains(err, tc.err) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
}

const (
	logsDoc  = `{"resourceLogs":[{"resource":{},"scopeLogs":[{"scope":{},"logRecords":[{"timeUnixNano":"1","body":{"stringValue":"a"}}]}]}]}`
	logsDoc2 = `{"resourceLogs":[{"resource":{},"scopeLogs":[{"scope":{},"logRecords":[{"timeUnixNano":"1","body":{"stringValue":"b"}}]}]}]}`
)

func outputsDir(t *testing.T, body string) (string, []Entry) {
	t.Helper()
	dir := t.TempDir()
	es := []Entry{{Name: "t", Signal: "logs", RecordsIn: 1, File: "001.json"}}
	if err := os.WriteFile(filepath.Join(dir, "001.json"), []byte(body+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := WriteManifest(dir, es); err != nil {
		t.Fatal(err)
	}
	return dir, es
}

func TestOutputs(t *testing.T) {
	ctx := t.Context()
	src, _ := outputsDir(t, logsDoc)
	copyManifest := func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		b, err := os.ReadFile(filepath.Join(src, ManifestName))
		if err != nil {
			return nil, err
		}
		return nil, os.WriteFile(filepath.Join(args[3], ManifestName), b, 0o644)
	}
	dir := filepath.Join(t.TempDir(), "out")
	es, err := Outputs(ctx, copyManifest, "bin", "/x/otelsight.yaml", dir)
	if err != nil || len(es) != 1 || es[0].Name != "t" {
		t.Fatalf("Outputs = %v, %v", es, err)
	}
	blocker := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(blocker, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Outputs(ctx, copyManifest, "bin", "x", filepath.Join(blocker, "out")); err == nil {
		t.Error("mkdir under a file")
	}
	failing := func(context.Context, string, string, ...string) ([]byte, error) { return nil, errors.New("run failed") }
	if _, err := Outputs(ctx, failing, "bin", "x", t.TempDir()); !errContains(err, "run failed") {
		t.Errorf("run: %v", err)
	}
	nothing := func(context.Context, string, string, ...string) ([]byte, error) { return nil, nil }
	if _, err := Outputs(ctx, nothing, "bin", "x", t.TempDir()); err == nil {
		t.Error("missing manifest accepted")
	}
	garbage := func(_ context.Context, _, _ string, args ...string) ([]byte, error) {
		return nil, os.WriteFile(filepath.Join(args[3], ManifestName), []byte("nope"), 0o644)
	}
	if _, err := Outputs(ctx, garbage, "bin", "x", t.TempDir()); !errContains(err, ManifestName) {
		t.Errorf("bad manifest: %v", err)
	}
}

func TestCompare(t *testing.T) {
	bd, be := outputsDir(t, logsDoc)
	hd, he := outputsDir(t, logsDoc2)
	rep, err := Compare(bd, be, hd, he, diff.Cost{})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Title != "otelsight upgrade" || len(rep.Pipelines) != 1 || rep.Pipelines[0].Changed != 1 {
		t.Errorf("report = %+v", rep)
	}
	for _, tc := range []struct {
		name   string
		head   []Entry
		base   []Entry
		baseAt string
		err    string
	}{
		{"missing", nil, be, bd, "missing from the target build"},
		{"errored", []Entry{{Name: "t", Error: "boom"}}, be, bd, `target: "boom"`},
		{"base file", he, []Entry{{Name: "t", Signal: "logs", File: "nope.json"}}, bd, `test "t"`},
		{"head file", []Entry{{Name: "t", Signal: "logs", File: "nope.json"}}, be, bd, `test "t"`},
		{"bad doc", he, []Entry{{Name: "t", Signal: "profiles", File: "001.json"}}, bd, "unknown signal"},
	} {
		if _, err := Compare(tc.baseAt, tc.base, hd, tc.head, diff.Cost{}); !errContains(err, tc.err) {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	if collector("go.opentelemetry.io/collectorx/y") || !collector("go.opentelemetry.io/collector/y") {
		t.Error("collector prefix match")
	}
}
