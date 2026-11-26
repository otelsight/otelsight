package human

import "testing"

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
