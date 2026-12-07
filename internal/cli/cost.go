package cli

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/otelsight/otelsight/internal/diff"
	"github.com/otelsight/otelsight/internal/human"
)

// exporterCostHelp is the --exporter-cost syntax, for errors.
const exporterCostHelp = "want <exporter>=<price per GB>, or <exporter>=<part>:<rate>,... with parts ingest, storage " +
	"(and retention:30d), egress, requests, series and unit:GiB, like awss3=storage:0.023,retention:90d,requests:0.005"

// exporterPrices parses --exporter-cost values. Each value is a comma
// separated list; an item with `=` starts an exporter (by ID or type), and
// the items after it without one add parts to it:
//
//	awss3/archive=0.02                                 ingest, per GB
//	otlp_grpc/vendor=ingest:0.50/10TB:0.25,egress:0.09 tiers: 0.50 up to 10 TB a month, 0.25 above
//	awss3=storage:0.023,retention:90d,requests:0.005   per GB-month kept 90 days, per 1k requests
//	prometheusremotewrite=series:0/10k:0.10            per 1k series out, the first 10k free
//	awss3=unit:GiB,...                                 GB in the parts above are 2^30 bytes
func exporterPrices(vals []string) (map[string]diff.Price, error) {
	if len(vals) == 0 {
		return nil, nil
	}
	out := map[string]diff.Price{}
	var name string
	var parts []string
	flush := func() error {
		if name == "" {
			return nil
		}
		p, err := parsePrice(parts)
		if err != nil {
			return fmt.Errorf("--exporter-cost %s: %w", name, err)
		}
		out[name] = p
		return nil
	}
	for _, v := range vals {
		for item := range strings.SplitSeq(v, ",") {
			item = strings.TrimSpace(item)
			n, part, ok := strings.Cut(item, "=")
			if !ok {
				if name == "" {
					return nil, fmt.Errorf("--exporter-cost %q: %s", item, exporterCostHelp)
				}
				parts = append(parts, item)
				continue
			}
			if err := flush(); err != nil {
				return nil, err
			}
			if name = strings.TrimSpace(n); name == "" {
				return nil, fmt.Errorf("--exporter-cost %q: %s", item, exporterCostHelp)
			}
			parts = []string{strings.TrimSpace(part)}
		}
		if err := flush(); err != nil {
			return nil, err
		}
		name = "" // a new flag value starts a new exporter
	}
	return out, nil
}

// parsePrice turns one exporter's parts into a Price. A lone number is the
// ingest price per GB, as before parts existed.
func parsePrice(parts []string) (diff.Price, error) {
	var p diff.Price
	if len(parts) == 1 && !strings.Contains(parts[0], ":") {
		v, err := money(parts[0])
		if err != nil {
			return p, fmt.Errorf("%q: %s", parts[0], exporterCostHelp)
		}
		p.Ingest = diff.Flat(v)
		return p, nil
	}
	rates := map[string]string{}
	for _, part := range parts {
		k, v, ok := strings.Cut(part, ":")
		k = strings.TrimSpace(k)
		if !ok {
			return p, fmt.Errorf("%q: %s", part, exporterCostHelp)
		}
		if _, dup := rates[k]; dup {
			return p, fmt.Errorf("%s is given twice", k)
		}
		rates[k] = strings.TrimSpace(v)
	}
	gb := 1e9
	if u, ok := rates["unit"]; ok {
		switch strings.ToLower(u) {
		case "gb":
		case "gib":
			p.GiB, gb = true, 1<<30
		default:
			return p, fmt.Errorf("unit %q: want GB or GiB", u)
		}
		delete(rates, "unit")
	}
	if r, ok := rates["retention"]; ok {
		h, err := retention(r)
		if err != nil {
			return p, err
		}
		p.Retention = h
		delete(rates, "retention")
	}
	byBytes := func(s string) (float64, error) {
		v, err := human.ParseBytes(s)
		return v / gb, err
	}
	perK := func(s string) (float64, error) {
		v, err := count(s)
		return v / 1000, err
	}
	for _, f := range []struct {
		name  string
		dst   *diff.Rate
		limit func(string) (float64, error)
	}{
		{"ingest", &p.Ingest, byBytes},
		{"storage", &p.Storage, byBytes},
		{"egress", &p.Egress, byBytes},
		{"requests", &p.Requests, perK},
		{"series", &p.Series, perK},
	} {
		s, ok := rates[f.name]
		if !ok {
			continue
		}
		r, err := parseRate(s, f.limit)
		if err != nil {
			return p, fmt.Errorf("%s: %w", f.name, err)
		}
		*f.dst = r
		delete(rates, f.name)
	}
	for k := range rates {
		return p, fmt.Errorf("unknown part %q: %s", k, exporterCostHelp)
	}
	switch {
	case p.Storage != nil && p.Retention == 0:
		return p, fmt.Errorf("storage needs retention, like retention:30d")
	case p.Storage == nil && p.Retention > 0:
		return p, fmt.Errorf("retention needs a storage price, like storage:0.023")
	}
	return p, nil
}

// parseRate parses <price>[/<limit>:<price>]...: the first price up to the
// first limit a month, the next up to the next limit, the last above.
func parseRate(s string, limit func(string) (float64, error)) (diff.Rate, error) {
	bands := strings.Split(s, "/")
	price, err := money(bands[0])
	if err != nil {
		return nil, fmt.Errorf("%q: want a price, or tiers like 0.50/10TB:0.25", s)
	}
	var r diff.Rate
	for _, b := range bands[1:] {
		l, next, ok := strings.Cut(b, ":")
		upto, err := limit(l)
		if !ok || err != nil {
			return nil, fmt.Errorf("tier %q: want <limit>:<price>, like 10TB:0.25 or 1M:0.10", b)
		}
		if len(r) > 0 && upto <= r[len(r)-1].Upto {
			return nil, fmt.Errorf("tier %q: limits must grow", b)
		}
		r = append(r, diff.Tier{Upto: upto, Price: price})
		if price, err = money(next); err != nil {
			return nil, fmt.Errorf("tier %q: want <limit>:<price>, like 10TB:0.25 or 1M:0.10", b)
		}
	}
	return append(r, diff.Tier{Price: price}), nil
}

// nonNegative reports whether v is a finite number of at least 0: NaN and
// infinities, which strconv accepts, are not prices, counts or durations.
func nonNegative(v float64) bool { return v >= 0 && !math.IsInf(v, 0) }

// money parses a non-negative price, with an optional $.
func money(s string) (float64, error) {
	v, err := strconv.ParseFloat(strings.TrimPrefix(strings.TrimSpace(s), "$"), 64)
	if err != nil || !nonNegative(v) {
		return 0, fmt.Errorf("price %q: want a number, like 0.30", s)
	}
	return v, nil
}

// count parses a positive count with an optional k, M or B suffix.
func count(s string) (float64, error) {
	t := strings.TrimSpace(s)
	mult := 1.0
	if n := len(t); n > 0 {
		if m, ok := map[byte]float64{'k': 1e3, 'K': 1e3, 'M': 1e6, 'B': 1e9}[t[n-1]]; ok {
			t, mult = t[:n-1], m
		}
	}
	v, err := strconv.ParseFloat(t, 64)
	if err != nil || !nonNegative(v) || v == 0 {
		return 0, fmt.Errorf("count %q: want a positive number, like 10k or 1M", s)
	}
	return v * mult, nil
}

// retention parses how long storage keeps data, in hours: 30d, 720h, 1h30m.
func retention(s string) (float64, error) {
	if d, ok := strings.CutSuffix(s, "d"); ok {
		if v, err := strconv.ParseFloat(d, 64); err == nil && nonNegative(v) && v > 0 {
			return v * 24, nil
		}
	}
	if v, err := time.ParseDuration(s); err == nil && v > 0 {
		return v.Hours(), nil
	}
	return 0, fmt.Errorf("retention %q: want a duration, like 30d or 720h", s)
}
