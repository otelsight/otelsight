// Package human formats numbers for people: thousands separators and
// decimal byte units.
package human

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"unicode"
)

// Count writes an integer with thousands separators: 43200 is 43,200.
func Count(n int64) string {
	s := fmt.Sprint(n)
	var b []byte
	for i := range s {
		if i > 0 && (len(s)-i)%3 == 0 {
			b = append(b, ',')
		}
		b = append(b, s[i])
	}
	return string(b)
}

// Bytes renders a byte count in decimal units: 744 B, 6.1 kB, 2.3 MB.
func Bytes(v float64) string {
	units := []string{"B", "kB", "MB", "GB", "TB"}
	i := 0
	for v >= 1000 && i < len(units)-1 {
		v /= 1000
		i++
	}
	if i == 0 {
		return fmt.Sprintf("%.0f B", v)
	}
	return fmt.Sprintf("%.1f %s", v, units[i])
}

var sizeUnits = map[string]float64{
	"": 1, "b": 1,
	"kb": 1e3, "mb": 1e6, "gb": 1e9, "tb": 1e12, "pb": 1e15,
	"kib": 1 << 10, "mib": 1 << 20, "gib": 1 << 30, "tib": 1 << 40, "pib": 1 << 50,
}

// ParseBytes reads a size like 50TB, 1.5 PB, 800GiB or 1e12: decimal units
// (kB to PB) or binary ones (KiB to PiB), case insensitive.
func ParseBytes(s string) (float64, error) {
	t := strings.TrimSpace(s)
	i := strings.IndexFunc(t, func(r rune) bool { return unicode.IsLetter(r) && r != 'e' && r != 'E' })
	num, unit := t, ""
	if i >= 0 {
		num, unit = strings.TrimSpace(t[:i]), t[i:]
	}
	v, err := strconv.ParseFloat(num, 64)
	mult, ok := sizeUnits[strings.ToLower(unit)]
	if err != nil || !ok || v <= 0 || math.IsInf(v*mult, 0) {
		return 0, fmt.Errorf("size %q: want a positive number with an optional unit, like 50TB or 800GiB", s)
	}
	return v * mult, nil
}
