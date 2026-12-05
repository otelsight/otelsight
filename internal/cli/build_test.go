package cli

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otelsight/otelsight/internal/upgrade"
)

// fakeBuild answers go commands and writes the binary go build names.
func fakeBuild(fail string) upgrade.Runner {
	return func(_ context.Context, _, name string, args ...string) ([]byte, error) {
		call := name + " " + strings.Join(args, " ")
		if fail != "" && strings.HasPrefix(call, fail) {
			return nil, errors.New(fail + " failed")
		}
		switch {
		case strings.HasPrefix(call, "go list -m -versions"):
			return []byte(args[len(args)-1] + " v0.150.0 v0.160.0 v0.166.0 v0.167.0"), nil
		case strings.HasPrefix(call, "go mod edit"):
			return []byte(`{"Require":[{"Path":"go.opentelemetry.io/collector/processor/batchprocessor","Version":"v0.166.0"}]}`), nil
		case strings.HasPrefix(call, "go build") && fail != "no binary":
			return nil, os.WriteFile(args[len(args)-2], []byte("#!/bin/sh\n"), 0o755)
		}
		return nil, nil
	}
}

func TestBuild(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "src")
	write(t, filepath.Join(src, "internal", "engine", "x.go"), "package engine\n")
	manifest := write(t, filepath.Join(dir, "builder.yaml"), `
dist: {name: otelcol-shop, otelcol_version: 0.167.0}
processors: [{gomod: example.com/shop/tagger v1.0.0}]
receivers: [{gomod: go.opentelemetry.io/collector/receiver/otlpreceiver v0.167.0}]
`)
	defer func() { runCommand, mkdirTemp, chmod = upgrade.Exec, os.MkdirTemp, os.Chmod }() //nolint:usetesting // resets the seam to the real function
	runCommand = fakeBuild("")
	out := filepath.Join(dir, "bin", "pt")
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		t.Fatal(err)
	}
	write(t, out, "old") // an existing 0644 file keeps its mode through os.WriteFile
	if err := os.Chmod(out, 0o600); err != nil {
		t.Fatal(err)
	}
	otelsight(t, "build", "--manifest", manifest, "--source", src, "-o", out, "--keep").want(t, 0,
		"info: scratch directory", "against Collector v0.167.0 with 1 processors and connectors", "(1 receivers, exporters and extensions are replaced in tests)", "wrote "+out)
	if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0o755 {
		t.Errorf("binary: %v %v", fi, err)
	}

	t.Chdir(dir)
	otelsight(t, "build", "--manifest", manifest, "--source", src).want(t, 0, "wrote otelsight-otelcol-shop")
	write(t, filepath.Join(dir, "release.yaml"), "dist: {otelcol_version: 0.150.0}\n")
	otelsight(t, "build", "--manifest", "release.yaml", "--source", src).want(t, 0, "wrote otelsight-v0.150.0")
	// --to: the standard components at another release.
	otelsight(t, "build", "--to", "v0.160.0", "--source", src).want(t, 0, "against Collector v0.160.0 with the standard components",
		"wrote otelsight-v0.160.0", "set collector_version: v0.160.0")

	boom := errors.New("boom")
	for _, tc := range []struct {
		name string
		args []string
		set  func()
		want string
	}{
		{"no manifest", nil, nil, "pass --manifest <builder-config.yaml> or --to <release>"},
		{"both", []string{"--manifest", manifest, "--to", "v0.160.0"}, nil, "pass --manifest"},
		{"bad release", []string{"--to", "1.0"}, nil, `--to "1.0": want a v0.x.y Collector release`},
		{"missing", []string{"--manifest", "nope.yaml"}, nil, "nope.yaml"},
		{"bad", []string{"--manifest", write(t, filepath.Join(dir, "bad.yaml"), "dist: {}\n")}, nil, "bad.yaml: builder manifest"},
		{"tempdir", []string{"--manifest", manifest}, func() { mkdirTemp = func(string, string) (string, error) { return "", boom } }, "boom"},
		{"go build", []string{"--manifest", manifest, "--source", src}, func() { runCommand = fakeBuild("go build") }, "go build failed"},
		{"no binary", []string{"--manifest", manifest, "--source", src}, func() { runCommand = fakeBuild("no binary") }, "otelsight-otelcol-shop: no such file"},
		{"write", []string{"--manifest", manifest, "--source", src, "-o", filepath.Join(dir, "missing", "pt")}, nil, "missing/pt"},
		{"chmod", []string{"--manifest", manifest, "--source", src}, func() { chmod = func(string, os.FileMode) error { return boom } }, "boom"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runCommand, mkdirTemp, chmod = fakeBuild(""), os.MkdirTemp, os.Chmod //nolint:usetesting // resets the seam to the real function
			if tc.set != nil {
				tc.set()
			}
			otelsight(t, append([]string{"build"}, tc.args...)...).want(t, 2, tc.want)
		})
	}
}
