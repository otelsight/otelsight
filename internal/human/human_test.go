package human

import (
	"strings"
	"testing"
)

func TestBytes(t *testing.T) {
	for in, want := range map[float64]string{0: "0 B", 999: "999 B", 1000: "1.0 kB", 6100: "6.1 kB", 2.5e6: "2.5 MB", 7e9: "7.0 GB", 3e12: "3.0 TB", 4e15: "4000.0 TB"} {
		if got := Bytes(in); got != want {
			t.Errorf("Bytes(%g) = %q, want %q", in, got, want)
		}
	}
}

func TestCount(t *testing.T) {
	for in, want := range map[int64]string{0: "0", 999: "999", 1000: "1,000", 43200: "43,200", 1234567: "1,234,567"} {
		if got := Count(in); got != want {
			t.Errorf("Count(%d) = %q, want %q", in, got, want)
		}
	}
}

func TestParseBytes(t *testing.T) {
	for in, want := range map[string]float64{
		"50TB": 50e12, "1.5 PB": 1.5e15, "800GiB": 800 << 30, "12kb": 12e3, "1e12": 1e12, "2.5e3MB": 2.5e9, "7 b": 7, " 3 tib ": 3 << 40,
	} {
		if got, err := ParseBytes(in); err != nil || got != want {
			t.Errorf("ParseBytes(%q) = %v, %v; want %v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "TB", "50XB", "-1TB", "0", "1e999", "1e308TB", "five GB"} {
		if _, err := ParseBytes(in); err == nil || !strings.Contains(err.Error(), "want a positive number") {
			t.Errorf("ParseBytes(%q) = %v", in, err)
		}
	}
}
