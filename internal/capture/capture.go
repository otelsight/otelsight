// Package capture turns `file` exporter output into fixtures: sampled,
// deduplicated and redacted, then normalized.
package capture

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"path"
	"regexp"
	"strings"

	"github.com/otelsight/otelsight/internal/fixture"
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
	// With, for regex rules, is the replacement (Go regexp expansion, so
	// "${1}[REDACTED]" keeps a group). Empty means [REDACTED].
	With string
	// Check, for regex rules, confirms a match (for example a Luhn check),
	// so look-alikes stay. Nil accepts every match.
	Check func(string) bool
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

// DefaultRules redact the values of keys that look sensitive, emails, bearer
// tokens and JWTs, card numbers (Luhn checked), URL query values, and IPv4
// and IPv6 addresses.
func DefaultRules() []Rule {
	return []Rule{
		{Name: "default:sensitive-key", KeyRe: regexp.MustCompile(`(?i)(password|secret|token$|authorization|cookie|api[_.-]?key)`)},
		{Name: "default:email", Re: regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9.-]+\.[A-Za-z]{2,}`)},
		{Name: "default:bearer", Re: regexp.MustCompile(`(?i)bearer\s+[A-Za-z0-9\-._~+/]+=*`)},
		{Name: "default:jwt", Re: regexp.MustCompile(`\beyJ[A-Za-z0-9_-]+\.eyJ[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+`)},
		{Name: "default:card", Re: regexp.MustCompile(`\b(?:\d[ -]?){12,18}\d\b`), Check: luhn},
		{Name: "default:url-query", Re: regexp.MustCompile(`([?&][^=&#\s]+=)[^&#\s]+`), With: "${1}" + Redacted},
		{Name: "default:ipv4", Re: regexp.MustCompile(`\b(?:(?:25[0-5]|2[0-4]\d|1?\d?\d)\.){3}(?:25[0-5]|2[0-4]\d|1?\d?\d)\b`)},
		{Name: "default:ipv6", Re: regexp.MustCompile(`(?i)(?:\b[0-9a-f]{1,4}:){7}[0-9a-f]{1,4}\b|(?:\b[0-9a-f]{1,4}:){1,6}:(?:[0-9a-f]{1,4}(?::[0-9a-f]{1,4}){0,5}\b)?|::(?:[0-9a-f]{1,4}:){0,5}[0-9a-f]{1,4}\b`)},
	}
}

// luhn reports whether the digits of s pass the Luhn checksum of card numbers.
func luhn(s string) bool {
	sum, double := 0, false
	for i := len(s) - 1; i >= 0; i-- {
		c := s[i]
		if c < '0' || c > '9' {
			continue
		}
		d := int(c - '0')
		if double {
			if d *= 2; d > 9 {
				d -= 9
			}
		}
		sum += d
		double = !double
	}
	return sum%10 == 0
}

// Options control a capture.
type Options struct {
	Samples int // keep at most this many records, spread evenly; 0 keeps all
	Dedup   bool
	Rules   []Rule
	// HashKey keys hash rules (HMAC-SHA256). Without it a hash is a plain
	// SHA-256, which a dictionary of likely values can reverse.
	HashKey []byte
	// KeepKeys, when set, is an allowlist: attributes whose key matches none
	// of these patterns (path.Match, so "k8s.*" works) are dropped.
	KeepKeys []string
}

// Summary reports what a capture did.
type Summary struct {
	In       int
	Deduped  int // records dropped as duplicates
	Kept     int
	Redacted []Count // per rule, in rule order
	Dropped  int     // attributes dropped by KeepKeys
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
	rd := newRedactor(opts)
	rd.doc(doc)
	s.Redacted, s.Dropped = rd.summary(), rd.dropped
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

// Scan reports, per rule, how many values in doc the rules would change:
// a guard that committed fixtures hold no data the rules catch. It works on
// a copy, and values already redacted or hashed do not count.
func Scan(doc fixture.Doc, rules []Rule) []Count {
	cp, _ := fixture.NewDoc(doc.Signal, doc.Compact()) // a doc always re-reads
	rd := newRedactor(Options{Rules: rules})
	rd.scan = true
	rd.doc(cp)
	var out []Count
	for _, c := range rd.summary() {
		if c.N > 0 {
			out = append(out, c)
		}
	}
	return out
}

type redactor struct {
	rules   []Rule
	key     []byte
	keep    []string
	scan    bool // count only: hash rules do not apply, so hashed values pass
	counts  []int
	dropped int
}

func newRedactor(o Options) *redactor {
	return &redactor{rules: o.Rules, key: o.HashKey, keep: o.KeepKeys, counts: make([]int, len(o.Rules))}
}

func (rd *redactor) summary() []Count {
	out := make([]Count, len(rd.rules))
	for i, r := range rd.rules {
		out[i] = Count{Rule: r.Name, N: rd.counts[i]}
	}
	return out
}

// doc redacts every resource, scope and record once: records share their
// resource and scope objects.
func (rd *redactor) doc(d fixture.Doc) {
	done := map[string]bool{}
	for _, r := range d.Records() {
		for _, obj := range []map[string]any{r.Resource, r.Scope, r.Item} {
			if id := fmt.Sprintf("%p", obj); obj != nil && !done[id] {
				done[id] = true
				rd.object(obj)
			}
		}
	}
}

// object redacts the attributes of a resource, scope or record, a log body,
// and span event and link attributes.
func (rd *redactor) object(obj map[string]any) {
	rd.setAttrs(obj)
	if b, ok := obj["body"].(map[string]any); ok {
		rd.value(b)
	}
	// Free text a service writes: a span's name and status message, an event's name.
	rd.text(obj, "name")
	if st, ok := obj["status"].(map[string]any); ok {
		rd.text(st, "message")
	}
	for _, key := range []string{"events", "links"} {
		l, _ := obj[key].([]any)
		for _, e := range l {
			if em, ok := e.(map[string]any); ok {
				rd.setAttrs(em)
				rd.text(em, "name")
			}
		}
	}
}

// text applies the regex rules to the string field key of obj, if it has one.
func (rd *redactor) text(obj map[string]any, key string) {
	if s, ok := obj[key].(string); ok {
		v := map[string]any{"stringValue": s}
		rd.value(v)
		obj[key] = v["stringValue"]
	}
}

// setAttrs redacts obj's attributes, if it has any.
func (rd *redactor) setAttrs(obj map[string]any) {
	if a, ok := obj["attributes"]; ok {
		obj["attributes"] = rd.attrs(a, true)
	}
}

// attrs redacts an attribute list; top applies the allowlist (nested kvlist
// keys belong to a kept attribute).
func (rd *redactor) attrs(v any, top bool) any {
	l, ok := v.([]any)
	if !ok {
		return v
	}
	out := l[:0]
	for _, a := range l {
		am, ok := a.(map[string]any)
		if !ok {
			continue
		}
		key, _ := am["key"].(string)
		if top && !rd.kept(key) {
			rd.dropped++
			continue
		}
		out = append(out, am)
		val, _ := am["value"].(map[string]any)
		if i, ok := rd.keyRule(key); ok {
			if nv := rd.replacement(rd.rules[i], val); fixture.ValueString(nv) != fixture.ValueString(val) {
				am["value"] = nv
				rd.counts[i]++
			}
			continue
		}
		rd.value(val)
	}
	return out
}

func (rd *redactor) kept(key string) bool {
	if len(rd.keep) == 0 {
		return true
	}
	for _, p := range rd.keep {
		if ok, _ := path.Match(p, key); ok { // patterns are checked when parsed
			return true
		}
	}
	return false
}

// replacement is a key rule's value: [REDACTED], or the first 12 hex
// characters of an HMAC-SHA256 (keyed) or SHA-256 of the value, stable
// across runs. In a scan, a value already in that form (or redacted, or a
// documentation value) passes, and anything else counts: capture would hash it.
func (rd *redactor) replacement(r Rule, val map[string]any) map[string]any {
	if !r.Hash {
		return map[string]any{"stringValue": Redacted}
	}
	if s := fixture.ValueString(val); rd.scan && (hashed.MatchString(s) || s == Redacted || Synthetic(s)) {
		return val
	}
	var sum []byte
	if len(rd.key) > 0 {
		m := hmac.New(sha256.New, rd.key)
		m.Write([]byte(fixture.ValueString(val)))
		sum = m.Sum(nil)
	} else {
		s := sha256.Sum256([]byte(fixture.ValueString(val)))
		sum = s[:]
	}
	return map[string]any{"stringValue": hex.EncodeToString(sum)[:12]}
}

func (rd *redactor) keyRule(key string) (int, bool) {
	for i, r := range rd.rules {
		if (r.Key != "" && r.Key == key) || (r.KeyRe != nil && r.KeyRe.MatchString(key)) {
			return i, true
		}
	}
	return 0, false
}

// value applies regex rules to string values and key rules inside kvlists
// and arrays.
func (rd *redactor) value(val map[string]any) {
	if s, ok := val["stringValue"].(string); ok {
		for i, r := range rd.rules {
			if r.Re != nil {
				s = rd.regex(i, r, s)
			}
		}
		val["stringValue"] = s
	}
	if kv, ok := val["kvlistValue"].(map[string]any); ok {
		kv["values"] = rd.attrs(kv["values"], false)
	}
	if arr, ok := val["arrayValue"].(map[string]any); ok {
		l, _ := arr["values"].([]any)
		for _, e := range l {
			if em, ok := e.(map[string]any); ok {
				rd.value(em)
			}
		}
	}
}

// regex replaces the confirmed matches of rule i in s, counting those that change.
func (rd *redactor) regex(i int, r Rule, s string) string {
	with := r.With
	if with == "" {
		with = Redacted
	}
	return r.Re.ReplaceAllStringFunc(s, func(m string) string {
		if r.Check != nil && !r.Check(m) {
			return m
		}
		if rd.scan && Synthetic(m) {
			return m // documentation values: synthetic test data, not personal data
		}
		out := string(r.Re.ExpandString(nil, with, m, r.Re.FindStringSubmatchIndex(m)))
		if out != m {
			rd.counts[i]++
		}
		return out
	})
}

// synthetic matches values reserved for documentation, which are never real
// data: example domains (RFC 2606, RFC 6761) and documentation addresses
// (RFC 5737, RFC 3849). Use them for fixtures that test redaction.
var synthetic = regexp.MustCompile(`(?i)(@(?:[a-z0-9-]+\.)*(?:example\.(?:com|org|net)|[a-z0-9-]+\.(?:example|test|invalid))$)` +
	`|^(?:192\.0\.2|198\.51\.100|203\.0\.113)\.\d{1,3}$` +
	`|^2001:0?db8:`)

// hashed is the form of a hash rule's output.
var hashed = regexp.MustCompile(`^[0-9a-f]{12}$`)

// Synthetic reports whether a value is reserved for documentation.
func Synthetic(v string) bool { return synthetic.MatchString(v) }
