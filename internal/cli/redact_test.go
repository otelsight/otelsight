package cli

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRedactOptions(t *testing.T) {
	defer func() { getenv = os.Getenv }()
	dir := t.TempDir()
	keep := write(t, filepath.Join(dir, "keep.txt"), "# team allowlist\nservice.name\nk8s.*\n")
	policy := write(t, filepath.Join(dir, "policy.yaml"), "rules: [\"hash:user.id\"]\nkeep_keys: [\"http.*\"]\n")

	var warn bytes.Buffer
	getenv = func(string) string { return "" }
	r := redactFlags{config: policy, redact: []string{"key:user.email"}, keepKeys: []string{"url.path"}, keepKeysFrom: keep}
	o, err := r.options(&warn)
	if err != nil {
		t.Fatal(err)
	}
	if len(o.Rules) < 3 || o.Rules[0].Name != "hash:user.id" || o.Rules[1].Name != "key:user.email" {
		t.Errorf("rules: policy first, then flags, then defaults: %v", o.Rules[:2])
	}
	if strings.Join(o.KeepKeys, ",") != "http.*,url.path,service.name,k8s.*" {
		t.Errorf("keep keys %v", o.KeepKeys)
	}
	if !strings.Contains(warn.String(), "hash rules without $OTELSIGHT_HASH_KEY are plain SHA-256") || o.HashKey != nil {
		t.Errorf("warning %q, key %q", warn.String(), o.HashKey)
	}

	getenv = func(string) string { return "s3cret" }
	warn.Reset()
	o, _ = r.options(&warn)
	if string(o.HashKey) != "s3cret" || warn.Len() != 0 {
		t.Errorf("key %q, warning %q", o.HashKey, warn.String())
	}

	for _, bad := range []redactFlags{
		{redact: []string{"nope"}},
		{keepKeysFrom: filepath.Join(dir, "missing")},
		{keepKeys: []string{"a["}},
		{keepKeysFrom: write(t, filepath.Join(dir, "empty.txt"), "# only a comment\n\n")},
		{keepKeys: []string{" "}},
		{keepKeys: []string{}}, // --keep-keys ''
		{config: write(t, filepath.Join(dir, "empty-keep.yaml"), "keep_keys: []\n")},
	} {
		if _, err := bad.options(&warn); err == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
}

func TestCaptureAllowlist(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "f.otlp.json")
	otelsight(t, "capture", "--input", "../../testdata/capture/file-exporter.jsonl", "--keep-keys", "service.name,http.*", "-o", out).
		want(t, 0, "attributes outside the allowlist")
	b, _ := os.ReadFile(out)
	if strings.Contains(string(b), "user.email") || !strings.Contains(string(b), "http.request.method") {
		t.Errorf("allowlist not applied:\n%s", b)
	}
	otelsight(t, "capture", "--input", "../../testdata/capture/file-exporter.jsonl", "--keep-keys", "a[", "-o", out).want(t, 2, "keep key")
	otelsight(t, "record", "--out-dir", dir, "--keep-keys", "a[").want(t, 2, "keep key")
	// An explicitly empty allowlist would keep every attribute: refused by both.
	otelsight(t, "capture", "--input", "../../testdata/capture/file-exporter.jsonl", "--keep-keys", "", "-o", out).want(t, 2, "an empty allowlist would keep every attribute")
	otelsight(t, "record", "--out-dir", dir, "--keep-keys", "").want(t, 2, "an empty allowlist would keep every attribute")
}
