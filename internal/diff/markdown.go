package diff

import (
	"fmt"
	"math"
	"strings"

	"github.com/otelsight/otelsight/internal/human"
	"github.com/otelsight/otelsight/internal/version"
)

// logo is the otelsight tile shown before the title of a comment. A PNG on
// otelsight.io: GitHub's image proxy and GitLab both show it.
const logo = `<img src="https://otelsight.io/assets/brand/otelsight-tile-64.png" alt="" width="20" height="20" align="top">`

// Markdown renders the report for a PR comment, readable on a phone: the
// marker, a plain verdict, the triggered rules, a narrow table, warnings,
// one collapsed block per changed pipeline, and a footer.
func (r *Report) Markdown() string {
	var sb strings.Builder
	sb.WriteString(r.Marker() + "\n")
	sb.WriteString("### " + logo + " " + r.Title + "\n\n")
	sb.WriteString(r.verdict() + "\n\n")
	if len(r.Failed) > 0 {
		fmt.Fprintf(&sb, "> [!WARNING]\n> **%s triggered**\n", plural(len(r.Failed), "fail-on rule", "fail-on rules"))
		for _, v := range r.Failed {
			sb.WriteString("> - " + v + "\n")
		}
		sb.WriteString("\n")
	}
	observed, risks := split(r.review("`", "**", "→"))
	for _, g := range []struct {
		kind, title string
		items       []Finding
	}{{"IMPORTANT", "Review before merging", observed}, {"NOTE", "Potential risks", risks}} {
		if len(g.items) > 0 {
			fmt.Fprintf(&sb, "> [!%s]\n> **%s**\n", g.kind, g.title)
			for _, f := range g.items {
				sb.WriteString("> - " + f.Text + "\n")
			}
			sb.WriteString("\n")
		}
	}
	for _, n := range r.Notes {
		fmt.Fprintf(&sb, "> [!NOTE]\n> %s\n\n", n)
	}
	r.table(&sb)
	if r.Cost.Enabled() {
		fmt.Fprintf(&sb, "\n<sub>%s</sub>\n", r.costBasis())
	}
	if r.compared() {
		fmt.Fprintf(&sb, "\n<sub>%s</sub>\n", r.simulation("`"))
		if line := r.provenance("`"); line != "" {
			fmt.Fprintf(&sb, "\n<sub>%s</sub>\n", line)
		}
	}
	for k := range r.Pipelines {
		p := &r.Pipelines[k]
		if p.Status != StatusSkipped && p.Status != StatusUnchanged {
			r.details(&sb, *p)
		}
	}
	fmt.Fprintf(&sb, "\n<sub>otelsight %s on Collector %s. This comment is updated on every push.</sub>\n", version.Version, version.Collector)
	return sb.String()
}

// verdict is the first thing a reader sees: the cost change when the cost
// model is on, then how many pipelines changed and the records out.
func (r *Report) verdict() string {
	var base, head Side
	compared, changed := 0, 0
	for i := range r.Pipelines {
		p := &r.Pipelines[i]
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
	var lines []string
	if r.Cost.Enabled() {
		d := head.Cost - base.Cost
		switch {
		case d > 0:
			lines = append(lines, fmt.Sprintf(":chart_with_upwards_trend: **Monthly estimate up %s** (%s → %s)", money(d), money(base.Cost), money(head.Cost)))
		case d < 0:
			lines = append(lines, fmt.Sprintf(":chart_with_downwards_trend: **Monthly estimate down %s** (%s → %s)", money(-d), money(base.Cost), money(head.Cost)))
		default:
			lines = append(lines, fmt.Sprintf("**Monthly estimate unchanged** at %s", money(head.Cost)))
		}
	}
	summary := fmt.Sprintf("%d of %s changed", changed, plural(compared, "pipeline", "pipelines"))
	if changed == 0 {
		summary = "No output changes in " + plural(compared, "pipeline", "pipelines")
	}
	if len(lines) == 0 {
		summary = "**" + summary + "**"
	}
	lines = append(lines, fmt.Sprintf("%s. Records out: %s.", summary, change(float64(base.Records), float64(head.Records), num)))
	return strings.Join(lines, "<br>\n")
}

// table is the summary: one row per pipeline, three or four columns.
func (r *Report) table(sb *strings.Builder) {
	cols := []string{"Pipeline", "Records out", "Output size"}
	series := r.hasSeries()
	if series {
		cols = append(cols, "Series out")
	}
	if r.Cost.Enabled() {
		cols = append(cols, "Monthly cost")
	}
	sb.WriteString("| " + strings.Join(cols, " | ") + " |\n")
	sb.WriteString("|---" + strings.Repeat("|--:", len(cols)-1) + "|\n")
	for i := range r.Pipelines {
		p := &r.Pipelines[i]
		var row []string
		switch p.Status {
		case StatusSkipped:
			row = append([]string{p.Name, "no fixtures"}, make([]string, len(cols)-2)...)
		case StatusAdded:
			row = []string{":new: " + p.Name, num(float64(p.Head.Records)), size(float64(p.Head.Bytes))}
			if series {
				row = append(row, seriesCell(p.Head.Series))
			}
			if r.Cost.Enabled() {
				row = append(row, money(p.Head.Cost))
			}
		case StatusRemoved:
			row = []string{":wastebasket: " + p.Name, "removed (was " + num(float64(p.Base.Records)) + ")", "removed (was " + size(float64(p.Base.Bytes)) + ")"}
			if series {
				row = append(row, seriesCell(p.Base.Series))
			}
			if r.Cost.Enabled() {
				row = append(row, "-"+money(p.Base.Cost))
			}
		default:
			row = []string{p.Name, change(float64(p.Base.Records), float64(p.Head.Records), num), change(float64(p.Base.Bytes), float64(p.Head.Bytes), size)}
			if series {
				row = append(row, seriesCell(p.Base.Series, p.Head.Series))
			}
			if r.Cost.Enabled() {
				c := money(p.Head.Cost)
				if p.Base.Cost != p.Head.Cost {
					c = fmt.Sprintf("%s → %s (%s%s)", money(p.Base.Cost), money(p.Head.Cost), sign(p.Head.Cost-p.Base.Cost), money(math.Abs(p.Head.Cost-p.Base.Cost)))
				}
				row = append(row, c)
			}
		}
		sb.WriteString("| " + strings.Join(row, " | ") + " |\n")
	}
}

// details is the collapsed block of one changed pipeline. Its summary says
// what happened in words.
func (r *Report) details(sb *strings.Builder, p Pipeline) {
	var what []string
	add := func(n int, one, many string) {
		if n > 0 {
			what = append(what, plural(n, one, many))
		}
	}
	add(p.Dropped, "record dropped", "records dropped")
	add(p.New, "new record", "new records")
	add(p.Changed, "record changed", "records changed")
	add(attrCount(p.AttrsRemoved), "attribute removed", "attributes removed")
	add(attrCount(p.AttrsAdded), "attribute added", "attributes added")
	switch {
	case p.Status == StatusAdded:
		what = []string{"new pipeline, " + plural(p.Head.Records, "record", "records") + " out"}
	case p.Status == StatusRemoved:
		what = []string{"pipeline removed, it had " + plural(p.Base.Records, "record", "records") + " out"}
	case len(what) == 0:
		what = []string{"output changed"}
	}
	fmt.Fprintf(sb, "\n<details><summary><b>%s</b>: %s</summary>\n\n", p.Name, strings.Join(what, ", "))
	recs, bytes, cost := change(float64(p.Base.Records), float64(p.Head.Records), num), change(float64(p.Base.Bytes), float64(p.Head.Bytes), size), change(p.Base.Cost, p.Head.Cost, money)
	if p.Status == StatusAdded {
		recs, bytes, cost = num(float64(p.Head.Records)), size(float64(p.Head.Bytes)), money(p.Head.Cost)
	}
	fmt.Fprintf(sb, "- **Records out:** %s, from %s in\n", recs, num(float64(p.RecordsIn)))
	fmt.Fprintf(sb, "- **Output size:** %s\n", bytes)
	if p.Base.Series+p.Head.Series > 0 {
		series := change(float64(p.Base.Series), float64(p.Head.Series), num)
		if p.Status == StatusAdded {
			series = num(float64(p.Head.Series))
		}
		fmt.Fprintf(sb, "- **Series out:** %s\n", series)
	}
	if r.Cost.Enabled() {
		fmt.Fprintf(sb, "- **Monthly cost:** %s\n", cost)
		if parts := p.parts(); len(parts) > 0 {
			sb.WriteString("- **Cost by part:**\n")
			for _, x := range parts {
				fmt.Fprintf(sb, "  - %s: %s\n", x.label("`"), partChange(x, "→"))
			}
		}
	}
	if line := exportersLine(p, "`"); line != "" {
		fmt.Fprintf(sb, "- **Exported by:** %s\n", line)
	}
	attrBlock(sb, "Attributes removed", p.AttrsRemoved)
	attrBlock(sb, "Attributes added", p.AttrsAdded)
	if len(p.Examples) > 0 {
		sb.WriteString("\n**Changed records** (before, after):\n\n```diff\n")
		for _, e := range p.Examples {
			fmt.Fprintf(sb, "- %s\n+ %s\n", e.Base, e.Head)
		}
		sb.WriteString("```\n")
	}
	sb.WriteString("\n</details>\n")
}

func attrBlock(sb *strings.Builder, title string, m map[string][]string) {
	if len(m) == 0 {
		return
	}
	fmt.Fprintf(sb, "- **%s:**\n", title)
	for _, l := range levels {
		keys := m[string(l)]
		if len(keys) == 0 {
			continue
		}
		quoted := make([]string, len(keys))
		for i, k := range keys {
			quoted[i] = "`" + k + "`"
		}
		fmt.Fprintf(sb, "  - %s: %s\n", l, strings.Join(quoted, ", "))
	}
}

// change renders "base → head (±pct)", or the value alone when equal.
func change(base, head float64, f func(float64) string) string {
	if base == head {
		return f(head)
	}
	return fmt.Sprintf("%s → %s (%s)", f(base), f(head), pctShort(Pct(base, head)))
}

func num(v float64) string { return human.Count(int64(v)) }

func size(v float64) string { return human.Bytes(v) }

func times(f float64) string {
	if f == math.Trunc(f) && f < 1e15 {
		return human.Count(int64(f)) + "x"
	}
	return fmt.Sprintf("%gx", f)
}

func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}

// exportersLine describes the exporters that ship a pipeline's output when
// it is worth a line: more than one (each copy is priced) or a change.
func exportersLine(p Pipeline, quote string) string {
	list := func(names []string) string {
		if len(names) == 0 {
			return "none"
		}
		q := make([]string, len(names))
		for i, n := range names {
			q[i] = quote + n + quote
		}
		return strings.Join(q, ", ")
	}
	b, h := strings.Join(p.Base.Exporters, ","), strings.Join(p.Head.Exporters, ",")
	switch {
	case p.Status == StatusAdded && len(p.Head.Exporters) > 1:
		return list(p.Head.Exporters) + ", each copy priced"
	case p.Status == StatusAdded || p.Status == StatusRemoved:
		return ""
	case b != h:
		return list(p.Base.Exporters) + " → " + list(p.Head.Exporters)
	case len(p.Head.Exporters) > 1:
		return list(p.Head.Exporters) + ", each copy priced"
	}
	return ""
}

// seriesCell is a pipeline's series out, base to head; blank when it has none
// (a logs or traces pipeline next to metrics ones).
func seriesCell(v ...int) string {
	if v[0] == 0 && v[len(v)-1] == 0 {
		return ""
	}
	if len(v) == 1 {
		return num(float64(v[0]))
	}
	return change(float64(v[0]), float64(v[1]), num)
}

// Fenced puts text in a fenced code block whose fence is longer than any run
// of backticks in text, so nothing in it can end the block (CommonMark).
func Fenced(lang, text string) string {
	longest, run := 0, 0
	for _, r := range text {
		if r == '`' {
			run++
			longest = max(longest, run)
		} else {
			run = 0
		}
	}
	fence := strings.Repeat("`", max(3, longest+1))
	return fence + lang + "\n" + strings.TrimSuffix(text, "\n") + "\n" + fence + "\n"
}
