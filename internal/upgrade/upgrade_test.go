package upgrade

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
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

// fakeGo answers go commands; fail names a step that errors. versions holds, per
// Collector module set, the releases go list -m -versions reports (default below);
// paths overrides it per module. commits maps module@version to the commit go list -m
// -json reports, default stableCommits, else the version itself (each v0 release its own commit).
type fakeGo struct {
	fail, modJSON, download string
	versions, paths         map[string]string
	commits                 map[string]string
	calls                   []string
}

const pdata = "go.opentelemetry.io/collector/pdata"

// stableCommits: goModJSON's stable core module, tagged with each core release.
var stableCommits = map[string]string{pdata + "@v1.73.0": "v0.167.0", pdata + "@v1.73.1": "v0.167.1"}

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
	case strings.HasPrefix(call, "go list -m -versions"):
		path := args[len(args)-1]
		v, ok := f.paths[path]
		if !ok && path == pdata {
			v, ok = "v1.72.0 v1.73.0 v1.73.1", true
		}
		if !ok {
			v, ok = f.versions[set(path)]
		}
		if !ok {
			v = "v0.166.0 v0.167.0"
		}
		return []byte(path + " " + v + "\n"), nil
	case strings.HasPrefix(call, "go list -m -json"):
		mv := args[len(args)-1]
		c, ok := f.commits[mv]
		if !ok {
			c, ok = stableCommits[mv]
		}
		if !ok {
			_, c, _ = strings.Cut(mv, "@")
		}
		return []byte(`{"Origin":{"Hash":"` + c + `"}}`), nil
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

const (
	core    = "go.opentelemetry.io/collector"
	contrib = "github.com/open-telemetry/opentelemetry-collector-contrib"
)

func TestBuild(t *testing.T) {
	ctx := t.Context()
	src := source(t)
	// A contrib-only patch release: core has no v0.167.1, so core stays at v0.167.0.
	f := &fakeGo{modJSON: goModJSON, versions: map[string]string{core: "v0.166.0 v0.167.0 v0.168.0", contrib: "v0.167.0 v0.167.1"}}
	work := t.TempDir()
	bin, err := Build(ctx, Options{To: "v0.167.1", Source: src, Work: work, Run: f.run})
	if err != nil {
		t.Fatal(err)
	}
	if bin != filepath.Join(work, "otelsight-v0.167.1") {
		t.Errorf("bin = %s", bin)
	}
	calls := strings.Join(f.calls, "\n")
	for _, want := range []string{
		"go list -m -versions go.opentelemetry.io/collector/processor/batchprocessor\n",
		"go get go.opentelemetry.io/collector/processor/batchprocessor@v0.167.0 go.opentelemetry.io/collector/pdata@v1.73.0 github.com/open-telemetry/opentelemetry-collector-contrib/processor/filterprocessor@v0.167.1\n",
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

	// A core-only patch release: contrib stays at v0.167.0.
	f = &fakeGo{modJSON: goModJSON, versions: map[string]string{core: "v0.167.0 v0.167.1", contrib: "v0.167.0"}}
	if _, err := Build(ctx, Options{To: "v0.167.1", Source: src, Work: t.TempDir(), Run: f.run}); err != nil {
		t.Fatal(err)
	}
	if want := "go get go.opentelemetry.io/collector/processor/batchprocessor@v0.167.1 go.opentelemetry.io/collector/pdata@v1.73.1 github.com/open-telemetry/opentelemetry-collector-contrib/processor/filterprocessor@v0.167.0"; !strings.Contains(strings.Join(f.calls, "\n"), want) {
		t.Errorf("core-only patch: missing %q in\n%s", want, strings.Join(f.calls, "\n"))
	}
}

// TestBuildGraduated covers modules that leave the v0 set: contrib v0.167.0 shipped
// transformprocessor as v1.6.0 on the release commit, with no v0.167.0 tag.
func TestBuildGraduated(t *testing.T) {
	const (
		transform = contrib + "/processor/transformprocessor"
		filter    = contrib + "/processor/filterprocessor"
	)
	for _, tc := range []struct{ name, required, to, versions, want string }{
		// Listed first, still at v0: the set's version comes from filterprocessor.
		{"moves to v1", "v0.166.0", "v0.167.0", "v0.166.0 v1.6.0", "v1.6.0"},
		// Already at v1: still bumped, not left to go mod tidy.
		{"stays on v1", "v1.6.0", "v0.168.0", "v0.166.0 v1.6.0 v1.7.0 v1.8.0", "v1.7.0"},
	} {
		modJSON := `{"Require":[{"Path":"` + transform + `","Version":"` + tc.required + `"},{"Path":"` + filter + `","Version":"v0.166.0"}]}`
		f := &fakeGo{
			modJSON:  modJSON,
			versions: map[string]string{contrib: "v0.166.0 v0.167.0 v0.168.0 v0.169.0"},
			paths:    map[string]string{transform: tc.versions},
			commits:  map[string]string{transform + "@v1.6.0": "v0.167.0", transform + "@v1.7.0": "v0.168.0", transform + "@v1.8.0": "v0.169.0"},
		}
		if _, err := Build(t.Context(), Options{To: tc.to, Source: source(t), Work: t.TempDir(), Run: f.run}); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if want := "go get " + transform + "@" + tc.want + " " + filter + "@" + tc.to; !slices.Contains(f.calls, want) {
			t.Errorf("%s: missing %q in\n%s", tc.name, want, strings.Join(f.calls, "\n"))
		}
	}
}

func TestPick(t *testing.T) {
	versions := []string{"v0.164.0", "v0.165.0", "v0.165.1-rc.1", "v0.165.2", "v0.166.0"}
	for _, tc := range []struct{ to, want string }{
		{"v0.165.2", "v0.165.2"}, // the release itself
		{"v0.165.3", "v0.165.2"}, // the highest earlier patch
		{"v0.165.1", "v0.165.0"}, // pre-releases never match
		{"v0.166.0", "v0.166.0"},
		{"v0.167.0", ""}, // no release in that minor
		{"v0.163.5", ""},
		{"v0.165.x", ""}, // not a release
	} {
		if got, ok := pick(versions, tc.to); got != tc.want || ok != (tc.want != "") {
			t.Errorf("pick(%s) = %q, %v; want %q", tc.to, got, ok, tc.want)
		}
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
		{"no collector", `{"Require":[{"Path":"github.com/spf13/cobra","Version":"v1.10.2"}]}`, "", "requires no Collector module"},
		{"versions", goModJSON, "go list", "go list failed"},
		{"get", goModJSON, "go get", "go get failed"},
		{"tidy", goModJSON, "go mod tidy", "go mod tidy failed"},
		{"build", goModJSON, "go build", "go build failed"},
	} {
		f := &fakeGo{modJSON: tc.modJSON, fail: tc.fail}
		if _, err := Build(ctx, Options{To: "v0.167.0", Source: src, Work: t.TempDir(), Run: f.run}); !errContains(err, tc.err) {
			t.Errorf("%s: %v", tc.name, err)
		}
	} // The release does not exist for core: neither it nor an earlier patch of its minor.
	f := &fakeGo{modJSON: goModJSON, versions: map[string]string{core: "v0.166.0"}}
	if _, err := Build(ctx, Options{To: "v0.167.0", Source: src, Work: t.TempDir(), Run: f.run}); !errContains(err, "collector release v0.167.0: go.opentelemetry.io/collector has no release in v0.167") {
		t.Errorf("no release: %v", err)
	}
	// go list reporting no versions at all.
	f = &fakeGo{modJSON: goModJSON, versions: map[string]string{core: ""}, paths: map[string]string{pdata: ""}}
	if _, err := Build(ctx, Options{To: "v0.167.0", Source: src, Work: t.TempDir(), Run: f.run}); !errContains(err, "has no release in v0.167") {
		t.Errorf("empty go list: %v", err)
	}
	// A stable module with no tag on the release commit.
	f = &fakeGo{modJSON: goModJSON, commits: map[string]string{pdata + "@v1.73.0": "other"}}
	if _, err := Build(ctx, Options{To: "v0.167.0", Source: src, Work: t.TempDir(), Run: f.run}); !errContains(err, pdata+" has neither v0.167.0 nor a stable release") {
		t.Errorf("no stable tag: %v", err)
	}
	for _, fail := range []string{"go list -m -json " + core, "go list -m -json " + pdata} {
		f = &fakeGo{modJSON: goModJSON, fail: fail}
		if _, err := Build(ctx, Options{To: "v0.167.0", Source: src, Work: t.TempDir(), Run: f.run}); !errContains(err, fail+" failed") {
			t.Errorf("%s: %v", fail, err)
		}
	}
	if _, err := commit(ctx, func(context.Context, string, string, ...string) ([]byte, error) { return []byte("{}"), nil }, "", "m@v1.0.0"); !errContains(err, "no commit") {
		t.Errorf("no commit: %v", err)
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
