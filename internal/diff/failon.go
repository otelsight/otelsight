package diff

import (
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"

	"github.com/otelsight/otelsight/internal/human"
)

// Rule is one --fail-on rule.
type Rule struct {
	Name      string  // a key of Rules, aliases resolved
	Threshold float64 // for measure rules: a percentage, or dollars a month with Dollars
	Dollars   bool    // cost rules only: Threshold is an absolute monthly change
}

// ruleInfo documents a rule. Measure rules take a threshold (>N% or, for
// cost, >$N); flag rules take none.
type ruleInfo struct {
	measure bool
	help    string
}

// Rules are every --fail-on rule.
var Rules = map[string]ruleInfo{
	"drop":          {true, "records out fell more than N%"},
	"grow":          {true, "records out grew more than N%"},
	"bytes-up":      {true, "output bytes grew more than N%"},
	"bytes-down":    {true, "output bytes fell more than N%"},
	"cost-up":       {true, "monthly cost grew more than N% (or by more than $N with >$N)"},
	"cost-down":     {true, "monthly cost fell more than N% (or by more than $N with >$N)"},
	"errors-up":     {true, "error spans, logs or data points out of a pipeline grew more than N% (not checked where it samples)"},
	"errors-down":   {true, "error spans, logs or data points out of a pipeline fell more than N% (errors-down>0% fails on any loss; not checked where it samples)"},
	"series-up":     {true, "metric series out grew more than N%"},
	"series-down":   {true, "metric series out fell more than N%"},
	"cardinality":   {false, "a key's distinct values grew more than 2x and above 50"},
	"attrs-added":   {false, "an attribute key appeared"},
	"attrs-removed": {false, "an attribute key disappeared"},
	"changed":       {false, "a record's content changed"},
	"added":         {false, "a pipeline exists only in head"},
	"removed":       {false, "a pipeline exists only in base"},
}

// aliases are short names kept for convenience.
var aliases = map[string]string{"bytes": "bytes-up", "cost": "cost-up"}

// RuleHelp lists the --fail-on rules, one per line.
func RuleHelp() string {
	names := make([]string, 0, len(Rules))
	for n := range Rules {
		names = append(names, n)
	}
	sort.Strings(names)
	var sb strings.Builder
	for _, n := range names {
		syntax := n
		if Rules[n].measure {
			syntax += ">N%"
			if strings.HasPrefix(n, "cost") {
				syntax += " or " + n + ">$N"
			}
		}
		fmt.Fprintf(&sb, "  %-34s %s\n", syntax, Rules[n].help)
	}
	sb.WriteString("  (bytes>N% and cost>N% are short for bytes-up and cost-up)\n")
	return sb.String()
}

// ParseRules parses a comma-separated --fail-on value.
func ParseRules(s string) ([]Rule, error) {
	var out []Rule
	for part := range strings.SplitSeq(s, ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, arg, hasArg := strings.Cut(part, ">")
		if a, ok := aliases[name]; ok {
			name = a
		}
		info, ok := Rules[name]
		if !ok || info.measure != hasArg {
			return nil, fmt.Errorf("--fail-on %q: unknown rule; the rules are:\n%s", part, RuleHelp())
		}
		r := Rule{Name: name}
		if hasArg {
			var num string
			dollars := false
			switch {
			case strings.HasSuffix(arg, "%"):
				num = strings.TrimSuffix(arg, "%")
			case strings.HasPrefix(arg, "$") && strings.HasPrefix(name, "cost"):
				num, dollars = strings.TrimPrefix(arg, "$"), true
			default:
				return nil, fmt.Errorf("--fail-on %q: want %s>N%% (or >$N for cost rules)", part, name)
			}
			n, err := strconv.ParseFloat(num, 64)
			if err != nil || !(n >= 0) || math.IsInf(n, 0) {
				return nil, fmt.Errorf("--fail-on %q: %q is not a finite, non-negative number", part, num)
			}
			r.Threshold, r.Dollars = n, dollars
		}
		out = append(out, r)
	}
	return out, nil
}

// Apply records the rules the report triggers in Failed, so renderers show
// them, and reports whether any did.
func (r *Report) Apply(rules []Rule) bool {
	r.rules, r.failed, r.Failed = rules, map[string]bool{}, nil
	for i := range r.Pipelines {
		p := &r.Pipelines[i]
		for _, rule := range rules {
			if msg := check(rule, *p); msg != "" {
				r.Failed = append(r.Failed, fmt.Sprintf("%s: %s", p.Name, msg))
				r.failed[p.Name+"\x00"+rule.Name] = true
			}
		}
	}
	return len(r.Failed) > 0
}

// Violations lists the rules that the report triggers, one line each,
// without recording them.
func (r *Report) Violations(rules []Rule) []string {
	c := *r
	c.Apply(rules)
	return c.Failed
}

// oneSided reports whether a pipeline exists on one side only: it has nothing
// to compare with, so its measures and attribute keys did not change.
func oneSided(p Pipeline) bool {
	return p.Status == StatusAdded || p.Status == StatusRemoved
}

// moved checks a measure: up for growth, down for a fall. Pipelines that
// exist on one side only are left to the added and removed rules.
func moved(rule Rule, p Pipeline, base, head float64, what string, up bool) string {
	if oneSided(p) || p.Status == StatusSkipped {
		return ""
	}
	verb, sign := "grew", 1.0
	if !up {
		verb, sign = "fell", -1.0
	}
	if rule.Dollars {
		if d := sign * (head - base); d > rule.Threshold {
			return fmt.Sprintf("%s %s by %s a month (more than %s)", what, verb, money(d), threshold(rule.Threshold))
		}
		return ""
	}
	if pct := sign * Pct(base, head); pct > rule.Threshold {
		shown := fmt.Sprintf("%.1f%%", pct)
		if math.IsInf(pct, 1) {
			shown = "from zero"
		}
		return fmt.Sprintf("%s %s %s (more than %g%%)", what, verb, shown, rule.Threshold)
	}
	return ""
}

func check(rule Rule, p Pipeline) string {
	switch rule.Name {
	case "drop":
		return moved(rule, p, float64(p.Base.Records), float64(p.Head.Records), "records out", false)
	case "grow":
		return moved(rule, p, float64(p.Base.Records), float64(p.Head.Records), "records out", true)
	case "bytes-up":
		return moved(rule, p, float64(p.Base.Bytes), float64(p.Head.Bytes), "output bytes", true)
	case "bytes-down":
		return moved(rule, p, float64(p.Base.Bytes), float64(p.Head.Bytes), "output bytes", false)
	case "cost-up":
		return moved(rule, p, p.Base.Cost, p.Head.Cost, "monthly cost", true)
	case "cost-down":
		return moved(rule, p, p.Base.Cost, p.Head.Cost, "monthly cost", false)
	case "errors-up", "errors-down":
		if p.sampled() { // which errors survive depends on the sampler: a risk, not a failure
			return ""
		}
		return moved(rule, p, float64(p.Base.Errors), float64(p.Head.Errors), errorKind(p.Signal)+" out", rule.Name == "errors-up")
	case "series-up":
		return moved(rule, p, float64(p.Base.Series), float64(p.Head.Series), "metric series out", true)
	case "series-down":
		return moved(rule, p, float64(p.Base.Series), float64(p.Head.Series), "metric series out", false)
	case "cardinality":
		if w := p.Warnings(); len(w) > 0 { // a new pipeline counts from zero
			return "cardinality warning on " + strings.Join(w, ", ")
		}
	case "attrs-removed":
		if len(p.AttrsRemoved) > 0 && !oneSided(p) {
			return "attributes removed: " + attrList(p.AttrsRemoved)
		}
	case "attrs-added":
		if len(p.AttrsAdded) > 0 && !oneSided(p) {
			return "attributes added: " + attrList(p.AttrsAdded)
		}
	case "changed":
		if p.Changed > 0 {
			return fmt.Sprintf("%d records changed", p.Changed)
		}
	case "added":
		if p.Status == StatusAdded {
			return "pipeline added"
		}
	default: // removed
		if p.Status == StatusRemoved {
			return "pipeline removed"
		}
	}
	return ""
}

// threshold renders a rule's dollar threshold as written, with thousands
// separators for whole amounts: $50, $0.5, $1,000.
func threshold(v float64) string {
	if v >= 1000 && v == math.Trunc(v) {
		return "$" + human.Count(int64(v))
	}
	return fmt.Sprintf("$%g", v)
}
