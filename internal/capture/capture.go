// Package capture turns `file` exporter output into fixtures: sampled,
// deduplicated and redacted, then normalized.
package capture

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"github.com/paulojmdias/pipetest/internal/fixture"
)

// Redacted replaces redacted values.
const Redacted = "[REDACTED]"

// Rule redacts attribute values or parts of string values.
type Rule struct {
	Name  string         // shown in the summary, for example "key:user.email"
	Key   string         // key and hash rules: the attribute key
	KeyRe *regexp.Regexp // key pattern rules: keys whose value is replaced
	Hash  bool           // replace with a hash prefix instead of [REDACTED]
	Re    *regexp.Regexp // regex rules: matches in string values and bodies
}

// ParseRule parses a --redact value: key:<attr-key>, hash:<attr-key> or regex:<pattern>.
func ParseRule(s string) (Rule, error) {
	kind, arg, ok := strings.Cut(s, ":")
	if !ok || arg == "" {
		return Rule{}, fmt.Errorf("--redact %q: want key:<attr-key>, hash:<attr-key> or regex:<pattern>", s)
	}
	switch kind {
	case "key":
		return Rule{Name: s, Key: arg}, nil
	case "hash":
		return Rule{Name: s, Key: arg, Hash: true}, nil
	case "regex":
		re, err := regexp.Compile(arg)
		if err != nil {
			return Rule{}, fmt.Errorf("--redact %q: %w", s, err)
		}
		return Rule{Name: s, Re: re}, nil
	}
	return Rule{}, fmt.Errorf("--redact %q: unknown kind %q (key, hash or regex)", s, kind)
}

// DefaultRules redact emails, IPv4 addresses, bearer tokens and the values of
// keys that look sensitive.
func DefaultRules() []Rule {
	return []Rule{
		{Name: "default:sensitive-key", KeyRe: regexp.MustCompile(`(?i)(password|secret|token|authorization|cookie)`)},
		{Name: "default:email", Re: regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)},
		{Name: "default:bearer", Re: regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9\-._~+/]+=*`)},
		{Name: "default:ipv4", Re: regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b`)},
	}
}

// Options control a capture.
type Options struct {
	Samples int // keep at most this many records, spread evenly; 0 keeps all
	Dedup   bool
	Rules   []Rule
}

// Summary reports what a capture did.
type Summary struct {
	In       int
	Deduped  int // records dropped as duplicates
	Kept     int
	Redacted []Count // per rule, in rule order
}

// Count is how many values one rule redacted.
type Count struct {
	Rule string
	N    int
}

// Run captures fixtures from file exporter output, read with fixture.ReadDoc.
func Run(doc fixture.Doc, opts Options) (fixture.Doc, Summary) {
	var s Summary
	s.In = len(doc.Records())
	if opts.Dedup {
		seen := map[string]bool{}
		var keep []bool
		for _, r := range doc.Records() {
			k := dedupKey(r)
			keep = append(keep, !seen[k])
			seen[k] = true
		}
		doc = doc.Filter(func(i int) bool { return keep[i] })
		s.Deduped = s.In - len(doc.Records())
	}
	if n := len(doc.Records()); opts.Samples > 0 && n > opts.Samples {
		keep := map[int]bool{}
		for i := 0; i < opts.Samples; i++ {
			keep[i*n/opts.Samples] = true
		}
		doc = doc.Filter(func(i int) bool { return keep[i] })
	}
	counts := make([]int, len(opts.Rules))
	done := map[string]bool{} // records share their resource and scope objects
	for _, r := range doc.Records() {
		for _, obj := range []map[string]any{r.Resource, r.Scope, r.Item} {
			if id := fmt.Sprintf("%p", obj); obj != nil && !done[id] {
				done[id] = true
				redactObject(obj, opts.Rules, counts)
			}
		}
	}
	for i, rule := range opts.Rules {
		s.Redacted = append(s.Redacted, Count{Rule: rule.Name, N: counts[i]})
	}
	doc = doc.Normalize(fixture.Options{})
	s.Kept = len(doc.Records())
	return doc, s
}

// volatileKeys are ignored by --dedup.
var volatileKeys = map[string]bool{
	"timeUnixNano": true, "observedTimeUnixNano": true, "startTimeUnixNano": true, "endTimeUnixNano": true,
	"traceId": true, "spanId": true, "parentSpanId": true,
}

func dedupKey(r fixture.Record) string {
	return fixture.Canonical(map[string]any{"r": r.Resource, "s": r.Scope, "m": metricName(r), "i": strip(r.Item)})
}

func metricName(r fixture.Record) any {
	if r.Metric == nil {
		return nil
	}
	return r.Metric["name"]
}

func strip(v any) any {
	switch t := v.(type) {
	case map[string]any:
		out := map[string]any{}
		for k, c := range t {
			if !volatileKeys[k] {
				out[k] = strip(c)
			}
		}
		return out
	case []any:
		out := make([]any, len(t))
		for i, c := range t {
			out[i] = strip(c)
		}
		return out
	}
	return v
}

// redactObject redacts the attributes of a resource, scope or record, a log
// body, and span event and link attributes.
func redactObject(obj map[string]any, rules []Rule, counts []int) {
	redactAttrs(obj["attributes"], rules, counts)
	if b, ok := obj["body"].(map[string]any); ok {
		redactValue(b, rules, counts)
	}
	for _, key := range []string{"events", "links"} {
		l, _ := obj[key].([]any)
		for _, e := range l {
			if em, ok := e.(map[string]any); ok {
				redactAttrs(em["attributes"], rules, counts)
			}
		}
	}
}

func redactAttrs(v any, rules []Rule, counts []int) {
	l, _ := v.([]any)
	for _, a := range l {
		am, ok := a.(map[string]any)
		if !ok {
			continue
		}
		key, _ := am["key"].(string)
		val, _ := am["value"].(map[string]any)
		if i, ok := keyRule(key, rules); ok {
			am["value"] = redactedValue(rules[i], val)
			counts[i]++
			continue
		}
		redactValue(val, rules, counts)
	}
}

// redactedValue is the replacement for a key rule's value: [REDACTED], or
// the first 12 hex characters of the SHA-256 of the value, stable across runs.
func redactedValue(r Rule, val map[string]any) map[string]any {
	if !r.Hash {
		return map[string]any{"stringValue": Redacted}
	}
	sum := sha256.Sum256([]byte(fixture.ValueString(val)))
	return map[string]any{"stringValue": hex.EncodeToString(sum[:])[:12]}
}

func keyRule(key string, rules []Rule) (int, bool) {
	for i, r := range rules {
		if (r.Key != "" && r.Key == key) || (r.KeyRe != nil && r.KeyRe.MatchString(key)) {
			return i, true
		}
	}
	return 0, false
}

// redactValue applies regex rules to string values and key rules inside kvlists.
func redactValue(val map[string]any, rules []Rule, counts []int) {
	if s, ok := val["stringValue"].(string); ok {
		for i, r := range rules {
			if r.Re == nil {
				continue
			}
			if n := len(r.Re.FindAllStringIndex(s, -1)); n > 0 {
				s = r.Re.ReplaceAllString(s, Redacted)
				counts[i] += n
			}
		}
		val["stringValue"] = s
	}
	if kv, ok := val["kvlistValue"].(map[string]any); ok {
		redactAttrs(kv["values"], rules, counts)
	}
	if arr, ok := val["arrayValue"].(map[string]any); ok {
		l, _ := arr["values"].([]any)
		for _, e := range l {
			if em, ok := e.(map[string]any); ok {
				redactValue(em, rules, counts)
			}
		}
	}
}
