package snapshot

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "golden", "golden", "a.json")

	r, err := Check(p, "golden", []byte("a\n"), false)
	if err != nil || !r.Missing || r.OK() {
		t.Fatalf("missing: %+v %v", r, err)
	}
	r, err = Check(p, "golden", []byte("a\n"), true)
	if err != nil || !r.Updated || !r.OK() {
		t.Fatalf("create: %+v %v", r, err)
	}
	r, err = Check(p, "golden", []byte("a\n"), true)
	if err != nil || r.Updated || !r.OK() {
		t.Fatalf("unchanged update: %+v %v", r, err)
	}
	r, err = Check(p, "golden", []byte("a\n"), false)
	if err != nil || !r.OK() {
		t.Fatalf("equal: %+v %v", r, err)
	}
	r, err = Check(p, "golden", []byte("b\n"), false)
	if err != nil || r.OK() || !strings.Contains(r.Diff, "-a\n+b\n") {
		t.Fatalf("differs: %+v %v", r, err)
	}
	if _, err := Check(dir, "golden", nil, false); err == nil {
		t.Error("reading a directory")
	}
	defer func() { mkdirAll, writeFile = os.MkdirAll, os.WriteFile }()
	mkdirAll = func(string, os.FileMode) error { return errors.New("no mkdir") }
	if _, err := Check(filepath.Join(dir, "new.json"), "new.json", []byte("a"), true); err == nil || !strings.Contains(err.Error(), "no mkdir") {
		t.Errorf("mkdir: %v", err)
	}
	mkdirAll = os.MkdirAll
	writeFile = func(string, []byte, os.FileMode) error { return errors.New("no write") }
	if _, err := Check(filepath.Join(dir, "new.json"), "new.json", []byte("a"), true); err == nil || !strings.Contains(err.Error(), "no write") {
		t.Errorf("write: %v", err)
	}
}

func TestTrim(t *testing.T) {
	d := strings.Repeat("x\n", 10)
	if Trim(d, 10) != d {
		t.Error("trimmed a short diff")
	}
	got := Trim(d, 3)
	if !strings.HasPrefix(got, "x\nx\nx\n... 7 more lines (run with -v for the full diff)\n") {
		t.Errorf("Trim = %q", got)
	}
}

func TestUnified(t *testing.T) {
	for _, tc := range []struct{ name, a, b, want string }{
		{"equal", "a\n", "a\n", ""},
		{"change", "a\nb\nc\n", "a\nx\nc\n", "--- A\n+++ B\n@@ -1,3 +1,3 @@\n a\n-b\n+x\n c\n"},
		{"insert at start", "", "a\n", "--- A\n+++ B\n@@ -0,0 +1 @@\n+a\n"},
		{"delete all", "a\n", "", "--- A\n+++ B\n@@ -1 +0,0 @@\n-a\n"},
		{"no newline", "a", "b", "--- A\n+++ B\n@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+b\n\\ No newline at end of file\n"},
		{
			"two hunks", lines(20), strings.Replace(strings.Replace(lines(20), "2\n", "X\n", 1), "19\n", "Y\n", 1),
			"--- A\n+++ B\n@@ -1,5 +1,5 @@\n 1\n-2\n+X\n 3\n 4\n 5\n@@ -16,5 +16,5 @@\n 16\n 17\n 18\n-19\n+Y\n 20\n",
		},
		{
			"merged hunks", lines(10), strings.Replace(strings.Replace(lines(10), "3\n", "X\n", 1), "7\n", "Y\n", 1),
			"--- A\n+++ B\n@@ -1,10 +1,10 @@\n 1\n 2\n-3\n+X\n 4\n 5\n 6\n-7\n+Y\n 8\n 9\n 10\n",
		},
		{"lcs", "a\nb\nc\nd\n", "b\nx\nd\ne\n", "--- A\n+++ B\n@@ -1,4 +1,4 @@\n-a\n b\n-c\n+x\n d\n+e\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := Unified("A", "B", tc.a, tc.b); got != tc.want {
				t.Errorf("got\n%s\nwant\n%s", got, tc.want)
			}
		})
	}
}

// lines is "1\n2\n...to\n".
func lines(to int) string {
	var sb strings.Builder
	for i := 1; i <= to; i++ {
		sb.WriteString(itoa(i) + "\n")
	}
	return sb.String()
}

func itoa(i int) string {
	if i < 10 {
		return string(rune('0' + i))
	}
	return itoa(i/10) + string(rune('0'+i%10))
}

func TestUnifiedLargeFallsBack(t *testing.T) {
	defer func(n int) { maxCells = n }(maxCells)
	maxCells = 1
	got := Unified("A", "B", "a\nb\nc\n", "a\nx\ny\nc\n")
	if got != "--- A\n+++ B\n@@ -1,3 +1,4 @@\n a\n-b\n+x\n+y\n c\n" {
		t.Errorf("got\n%s", got)
	}
}
