package diff

import (
	"encoding/json"
	"fmt"
	"math"
	"path/filepath"
	"slices"
	"strings"

	"github.com/otelsight/otelsight/internal/human"
)

// Marker is the first line of the Markdown report; the GitHub Action finds
// its comment by it. Upgrade reports use their own title, hence their own marker.
func (r *Report) Marker() string {
	return "<!-- " + strings.ReplaceAll(r.Title, " ", "-") + " -->"
}

func pctText(p float64) string {
	if math.IsInf(p, 1) {
		return "new"
	}
	return fmt.Sprintf("%+.1f%%", p)
}

func pctShort(p float64) string {
	if math.IsInf(p, 1) {
		return "new"
	}
	return fmt.Sprintf("%+.0f%%", p)
}

func attrList(m map[string][]string) string {
	var parts []string
	for _, l := range levels {
		if v := m[string(l)]; len(v) > 0 {
			parts = append(parts, string(l)+": "+strings.Join(v, ", "))
		}
	}
	return strings.Join(parts, "; ")
}

func attrCount(m map[string][]string) int {
	n := 0
	for _, v := range m {
		n += len(v)
	}
	return n
}

// money renders a monthly amount: cents below $1,000, whole dollars with
// thousands separators above.
func money(v float64) string {
	if math.Abs(v) >= 1000 {
		s := human.Count(int64(math.Round(math.Abs(v))))
		if v < 0 {
			return "-$" + s
		}
		return "$" + s
	}
	return fmt.Sprintf("$%.2f", v)
}

func sign(v float64) string {
	if v < 0 {
		return "-"
	}
	return "+"
}

// JSON renders the report as indented JSON.
func (r *Report) JSON() string {
	b, _ := json.MarshalIndent(r, "", "  ") // the report only holds plain values
	return string(b) + "\n"
}

// Text renders the report for a terminal.
func (r *Report) Text() string {
	var sb strings.Builder
	sb.WriteString(r.Title + "\n")
	for _, n := range r.Notes {
		sb.WriteString("note: " + n + "\n")
	}
	if items := r.review("", "", "->"); len(items) > 0 {
		sb.WriteString("\nreview before merging:\n")
		for _, it := range items {
			sb.WriteString("  - " + it + "\n")
		}
	}
	for i := range r.Pipelines {
		p := &r.Pipelines[i]
		sb.WriteString("\n")
		switch p.Status {
		case StatusSkipped:
			fmt.Fprintf(&sb, "%s: skipped, no fixture of its signal\n", p.Name)
			continue
		case StatusAdded, StatusRemoved:
			fmt.Fprintf(&sb, "%s: pipeline %s in head (%d records in)\n", p.Name, p.Status, p.RecordsIn)
		default:
			fmt.Fprintf(&sb, "%s: %s (%d records in)\n", p.Name, p.Status, p.RecordsIn)
		}
		fmt.Fprintf(&sb, "  records out    %d -> %d%s\n", p.Base.Records, p.Head.Records, delta(p.Base.Records, p.Head.Records))
		fmt.Fprintf(&sb, "  bytes          %d -> %d%s\n", p.Base.Bytes, p.Head.Bytes, delta(p.Base.Bytes, p.Head.Bytes))
		if p.Base.Series+p.Head.Series > 0 {
			fmt.Fprintf(&sb, "  series         %d -> %d%s\n", p.Base.Series, p.Head.Series, delta(p.Base.Series, p.Head.Series))
		}
		if line := exportersLine(*p, ""); line != "" {
			fmt.Fprintf(&sb, "  exporters      %s\n", strings.ReplaceAll(line, "→", "->"))
		}
		if r.Cost.Enabled() {
			fmt.Fprintf(&sb, "  cost/month     %s -> %s%s\n", money(p.Base.Cost), money(p.Head.Cost), deltaF(p.Base.Cost, p.Head.Cost))
		}
		if r.Cost.Enabled() && p.Base.Cost != p.Head.Cost {
			fmt.Fprintf(&sb, "  cost change    %s%s a month\n", sign(p.Head.Cost-p.Base.Cost), money(math.Abs(p.Head.Cost-p.Base.Cost)))
		}
		for _, x := range p.parts() {
			fmt.Fprintf(&sb, "  cost part      %s: %s\n", x.label(""), partChange(x, "->"))
		}
		if len(p.AttrsRemoved) > 0 {
			fmt.Fprintf(&sb, "  attrs removed  %s\n", attrList(p.AttrsRemoved))
		}
		if len(p.AttrsAdded) > 0 {
			fmt.Fprintf(&sb, "  attrs added    %s\n", attrList(p.AttrsAdded))
		}
		for _, k := range p.Cardinality {
			warn := ""
			if k.Warn {
				warn = "  WARNING: cardinality"
			}
			fmt.Fprintf(&sb, "  distinct       %s %s: %d -> %d%s\n", k.Level, k.Key, k.Base, k.Head, warn)
		}
		fmt.Fprintf(&sb, "  records        %d changed, %d dropped, %d new\n", p.Changed, p.Dropped, p.New)
		for _, e := range p.Examples {
			fmt.Fprintf(&sb, "    changed:\n      base %s\n      head %s\n", e.Base, e.Head)
		}
	}
	if r.Cost.Enabled() {
		sb.WriteString("\n" + r.costBasis() + "\n")
	}
	if r.compared() {
		sb.WriteString("\n" + r.simulation("") + "\n")
		if line := r.provenance(""); line != "" {
			sb.WriteString(line + "\n")
		}
	}
	return sb.String()
}

// costBasis says what the monthly cost stands on: the price, the volume, and
// how the fixtures' few kB scale to a month of head output.
func (r *Report) costBasis() string {
	price := money(r.Cost.PerGB) + " per GB of OTLP output"
	if r.Cost.PerGB == 0 {
		price = "the exporters' own prices"
	}
	line := fmt.Sprintf("Monthly cost at %s and %s", price, r.Cost.basis())
	if r.Cost.InputBytes == 0 {
		return line + "."
	}
	out, monthly := 0, 0.0
	for i := range r.Pipelines {
		p := &r.Pipelines[i]
		out += p.Head.Bytes
		monthly += p.Head.MonthlyBytes
	}
	return fmt.Sprintf("%s: the fixtures' %s in and %s out (%.0f%% of the input) scale to %s out a month.",
		line, human.Bytes(float64(r.Cost.InputBytes)), human.Bytes(float64(out)),
		100*float64(out)/float64(r.Cost.InputBytes), human.Bytes(monthly))
}

func delta(base, head int) string {
	if base == head {
		return ""
	}
	return " (" + pctText(Pct(float64(base), float64(head))) + ")"
}

func deltaF(base, head float64) string {
	if base == head {
		return ""
	}
	return " (" + pctText(Pct(base, head)) + ")"
}

// part is one cost component of a pipeline, in base and head (nil where the
// side does not bill it).
type part struct {
	name, exporter string
	base, head     *Component
}

// parts pairs a pipeline's cost components across base and head, in order.
// It is empty when the cost is one ingest price: the cost line says it all.
func (p Pipeline) parts() []part {
	var out []part
	idx := map[string]int{}
	plain := true
	for side, cs := range [][]Component{p.Base.Components, p.Head.Components} {
		for i := range cs {
			c := &cs[i]
			plain = plain && c.Name == "ingest"
			k := c.Exporter + "\x00" + c.Name
			j, ok := idx[k]
			if !ok {
				j = len(out)
				idx[k] = j
				out = append(out, part{name: c.Name, exporter: c.Exporter})
			}
			if side == 0 {
				out[j].base = c
			} else {
				out[j].head = c
			}
		}
	}
	if plain && len(out) <= 1 {
		return nil
	}
	return out
}

// label names a part: `storage (awss3/archive)`, with quote around the exporter.
func (x part) label(quote string) string {
	if x.exporter == "" {
		return x.name
	}
	return x.name + " (" + quote + x.exporter + quote + ")"
}

// amount is a component's monthly quantity and cost: `27,900 GB, $8,370`.
func amount(c *Component) string {
	if c == nil {
		return "none"
	}
	q, unit := c.Quantity, c.Unit
	if n, ok := strings.CutPrefix(unit, "1k "); ok {
		q, unit = q*1000, n
	}
	var s string
	switch {
	case q >= 100:
		s = human.Count(int64(math.Round(q)))
	case q == 0:
		s = "0"
	case q >= 0.01:
		s = fmt.Sprintf("%.2f", q)
	default:
		s = "<0.01"
	}
	return s + " " + unit + ", " + money(c.Monthly)
}

// partChange is a part from base to head, or its one value when unchanged.
func partChange(x part, arrow string) string {
	b, h := amount(x.base), amount(x.head)
	if b == h {
		return h
	}
	return b + " " + arrow + " " + h
}

// review lists the regressions a reviewer must look at, most harmful first:
// error records lost or a pipeline removed, personal data newly exposed,
// cardinality warnings, attributes removed. Changes within bounds (fewer
// records, more series) are left to the table and the --fail-on rules, so
// intentional filtering does not read as a regression. quote and bold mark
// up names and headings, arrow joins base to head.
func (r *Report) review(quote, bold, arrow string) []string {
	var loss, pii, card, attrs []string
	b := func(s string) string { return bold + s + bold }
	for i := range r.Pipelines {
		p := &r.Pipelines[i]
		name := quote + p.Name + quote
		switch p.Status {
		case StatusRemoved:
			loss = append(loss, fmt.Sprintf("%s: %s no longer exports its %s", b("Pipeline removed"), name, plural(p.Base.Records, "record", "records")))
			continue
		case StatusChanged:
		default:
			continue
		}
		if p.Head.Errors < p.Base.Errors {
			kind := "error logs"
			switch {
			case strings.HasPrefix(p.Name, "traces"):
				kind = "error spans"
			case strings.HasPrefix(p.Name, "metrics"):
				kind = "error data points"
			}
			loss = append(loss, fmt.Sprintf("%s in %s: %s %d %s %d", b("Errors lost"), name, kind, p.Base.Errors, arrow, p.Head.Errors))
		}
		for _, e := range p.PII {
			pii = append(pii, fmt.Sprintf("%s in %s: %s%s%s values out %d %s %d", b("Personal data exposed"), name, quote, strings.TrimPrefix(e.Rule, "default:"), quote, e.Base, arrow, e.Head))
		}
		for _, k := range p.Cardinality {
			if k.Warn {
				card = append(card, fmt.Sprintf("%s in %s: %s%s%s (%s) went from %d to %d distinct values", b("High cardinality"), name, quote, k.Key, quote, k.Level, k.Base, k.Head))
			}
		}
		if len(p.AttrsRemoved) > 0 {
			var parts []string
			for _, l := range levels {
				if v := p.AttrsRemoved[string(l)]; len(v) > 0 {
					parts = append(parts, string(l)+" "+quote+strings.Join(v, quote+", "+quote)+quote)
				}
			}
			attrs = append(attrs, fmt.Sprintf("%s in %s: %s", b("Attributes removed"), name, strings.Join(parts, "; ")))
		}
	}
	return slices.Concat(loss, pii, card, attrs)
}

// simulation is the line that says what the report does not prove.
func (r *Report) simulation(quote string) string {
	line := "Receivers and exporters are not run: this shows what the pipelines output, not that it is delivered."
	if len(r.Simulated) == 0 {
		return "Simulated: " + line
	}
	parts := make([]string, len(r.Simulated))
	for i, s := range r.Simulated {
		id, rest, _ := strings.Cut(s, " ")
		parts[i] = quote + id + quote + " " + rest
	}
	return "Simulated: " + strings.Join(parts, ", ") + ". " + line
}

// provenance is the line that says where the fixtures came from, grouped
// by provenance in first-seen order, at most maxNames names a group.
func (r *Report) provenance(quote string) string {
	const maxNames = 4
	var order []string
	names := map[string][]string{}
	for _, f := range r.Fixtures {
		if _, ok := names[f.Provenance]; !ok {
			order = append(order, f.Provenance)
		}
		names[f.Provenance] = append(names[f.Provenance], quote+filepath.Base(f.Name)+quote)
	}
	if len(order) == 0 {
		return ""
	}
	parts := make([]string, len(order))
	for i, p := range order {
		n := names[p]
		if len(n) > maxNames {
			n = append(n[:maxNames], fmt.Sprintf("%d more", len(n)-maxNames))
		}
		parts[i] = p + " " + strings.Join(n, ", ")
	}
	return "Fixtures: " + strings.Join(parts, "; ") + "."
}

// compared reports whether any pipeline ran (not every one skipped).
func (r *Report) compared() bool {
	for i := range r.Pipelines {
		if r.Pipelines[i].Status != StatusSkipped {
			return true
		}
	}
	return false
}

// hasSeries reports whether any pipeline counts metric series.
func (r *Report) hasSeries() bool {
	for i := range r.Pipelines {
		if r.Pipelines[i].Base.Series+r.Pipelines[i].Head.Series > 0 {
			return true
		}
	}
	return false
}
