package diff

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"

	"github.com/paulojmdias/pipetest/internal/version"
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

func money(v float64) string { return fmt.Sprintf("$%.2f", v) }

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
	for _, p := range r.Pipelines {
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
		if r.Cost.Enabled() {
			fmt.Fprintf(&sb, "  cost/month     %s -> %s%s\n", money(p.Base.Cost), money(p.Head.Cost), deltaF(p.Base.Cost, p.Head.Cost))
		}
		if r.Cost.Enabled() && p.Base.Cost != p.Head.Cost {
			fmt.Fprintf(&sb, "  cost change    %s%s a month\n", sign(p.Head.Cost-p.Base.Cost), money(math.Abs(p.Head.Cost-p.Base.Cost)))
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
	return sb.String()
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

// Markdown renders the report for a PR comment, in the layout cost tools
// such as Infracost made familiar: the marker, a one-line verdict, the
// triggered rules, a summary table, one collapsed block per changed
// pipeline, and a footer.
func (r *Report) Markdown() string {
	var sb strings.Builder
	sb.WriteString(r.Marker() + "\n")
	sb.WriteString("### " + r.Title + "\n\n")
	sb.WriteString(r.headline() + "\n\n")
	if len(r.Failed) > 0 {
		sb.WriteString("> [!WARNING]\n> **fail-on:** " + fmt.Sprint(len(r.Failed)) + " rule(s) triggered\n")
		for _, v := range r.Failed {
			sb.WriteString("> - " + v + "\n")
		}
		sb.WriteString("\n")
	}
	cols := []string{"pipeline", "records out", "bytes", "attrs", "warnings"}
	if r.Cost.Enabled() {
		cols = []string{"pipeline", "records out", "bytes", "previous", "new", "diff", "attrs", "warnings"}
	}
	sb.WriteString("| " + strings.Join(cols, " | ") + " |\n")
	sb.WriteString(strings.Repeat("|---", len(cols)) + "|\n")
	for _, p := range r.Pipelines {
		name := p.Name
		if p.Status == StatusAdded || p.Status == StatusRemoved {
			name += " (" + p.Status + ")"
		}
		if p.Status == StatusSkipped {
			row := append([]string{name, "no fixtures"}, make([]string, len(cols)-2)...)
			sb.WriteString("| " + strings.Join(row, " | ") + " |\n")
			continue
		}
		rec := fmt.Sprintf("%d → %d", p.Base.Records, p.Head.Records)
		if p.Base.Records != p.Head.Records {
			rec += " (" + pctShort(Pct(float64(p.Base.Records), float64(p.Head.Records))) + ")"
		}
		row := []string{name, rec, pctShort(Pct(float64(p.Base.Bytes), float64(p.Head.Bytes)))}
		if r.Cost.Enabled() {
			row = append(row, money(p.Base.Cost), money(p.Head.Cost), costDiff(p.Base.Cost, p.Head.Cost))
		}
		var attrs []string
		if n := attrCount(p.AttrsAdded); n > 0 {
			attrs = append(attrs, fmt.Sprintf("+%d", n))
		}
		if n := attrCount(p.AttrsRemoved); n > 0 {
			attrs = append(attrs, fmt.Sprintf("-%d", n))
		}
		warn := ""
		if w := p.Warnings(); len(w) > 0 {
			warn = ":warning: cardinality: " + strings.Join(w, ", ")
		}
		row = append(row, strings.Join(attrs, " "), warn)
		sb.WriteString("| " + strings.Join(row, " | ") + " |\n")
	}
	for _, p := range r.Pipelines {
		if p.Status == StatusSkipped || p.Status == StatusUnchanged {
			continue
		}
		fmt.Fprintf(&sb, "\n<details><summary>%s</summary>\n\n", p.Name)
		fmt.Fprintf(&sb, "- records in: %d; out: %d → %d; %d changed, %d dropped, %d new\n", p.RecordsIn, p.Base.Records, p.Head.Records, p.Changed, p.Dropped, p.New)
		fmt.Fprintf(&sb, "- OTLP bytes: %d → %d\n", p.Base.Bytes, p.Head.Bytes)
		if r.Cost.Enabled() {
			fmt.Fprintf(&sb, "- estimated cost: %s → %s a month (%g USD per GB, volume factor %g)\n", money(p.Base.Cost), money(p.Head.Cost), r.Cost.PerGB, r.Cost.VolumeFactor)
		}
		if len(p.AttrsRemoved) > 0 {
			fmt.Fprintf(&sb, "- attributes removed: %s\n", code(p.AttrsRemoved))
		}
		if len(p.AttrsAdded) > 0 {
			fmt.Fprintf(&sb, "- attributes added: %s\n", code(p.AttrsAdded))
		}
		for _, k := range p.Cardinality {
			if k.Warn {
				fmt.Fprintf(&sb, "- :warning: `%s` (%s) distinct values %d → %d\n", k.Key, k.Level, k.Base, k.Head)
			}
		}
		if len(p.Examples) > 0 {
			sb.WriteString("\nChanged records:\n\n```diff\n")
			for _, e := range p.Examples {
				fmt.Fprintf(&sb, "- %s\n+ %s\n", e.Base, e.Head)
			}
			sb.WriteString("```\n")
		}
		sb.WriteString("\n</details>\n")
	}
	fmt.Fprintf(&sb, "\n<sub>%s on Collector %s. This comment is updated on every push.</sub>\n", r.footerName(), version.Collector)
	return sb.String()
}

func (r *Report) footerName() string {
	return "pipetest " + version.Version
}

// headline is the one-line verdict: records out and, with the cost model,
// the monthly estimate, summed over the compared pipelines.
func (r *Report) headline() string {
	var base, head Side
	compared, changed := 0, 0
	for _, p := range r.Pipelines {
		if p.Status == StatusSkipped {
			continue
		}
		compared++
		if p.Status != StatusUnchanged {
			changed++
		}
		base.Records += p.Base.Records
		head.Records += p.Head.Records
		base.Cost += p.Base.Cost
		head.Cost += p.Head.Cost
	}
	noun := "pipelines"
	if compared == 1 {
		noun = "pipeline"
	}
	parts := []string{fmt.Sprintf("%d %s compared, %d changed", compared, noun, changed)}
	rec := fmt.Sprintf("Records out %d → %d", base.Records, head.Records)
	if base.Records != head.Records {
		rec += " (" + pctShort(Pct(float64(base.Records), float64(head.Records))) + ")"
	}
	parts = append(parts, rec)
	if r.Cost.Enabled() {
		d := head.Cost - base.Cost
		switch {
		case d > 0:
			parts = append(parts, fmt.Sprintf("Monthly estimate increased by %s (%s) :chart_with_upwards_trend:", money(d), pctShort(Pct(base.Cost, head.Cost))))
		case d < 0:
			parts = append(parts, fmt.Sprintf("Monthly estimate decreased by %s (%s) :chart_with_downwards_trend:", money(-d), pctShort(Pct(base.Cost, head.Cost))))
		default:
			parts = append(parts, "Monthly estimate unchanged at "+money(head.Cost))
		}
	}
	return "**" + strings.Join(parts, ". ") + ".**"
}

// costDiff is a signed monthly change with its percentage, or "0".
func costDiff(base, head float64) string {
	if base == head {
		return "$0"
	}
	return fmt.Sprintf("%s%s (%s)", sign(head-base), money(math.Abs(head-base)), pctShort(Pct(base, head)))
}

func code(m map[string][]string) string {
	var parts []string
	for _, l := range levels {
		v := append([]string(nil), m[string(l)]...)
		sort.Strings(v)
		for _, k := range v {
			parts = append(parts, fmt.Sprintf("`%s` (%s)", k, l))
		}
	}
	return strings.Join(parts, ", ")
}
