package cli

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otelsight/otelsight/internal/capture"
)

// HashKeyEnv names the environment variable with the HMAC key of hash rules.
const HashKeyEnv = "OTELSIGHT_HASH_KEY"

// getenv is a seam for the hash key.
var getenv = os.Getenv

// redactFlags are the redaction flags capture and record share.
type redactFlags struct {
	redact       []string
	noDefault    bool
	keepKeys     []string
	keepKeysFrom string
	config       string
}

func (r *redactFlags) add(cmd *cobra.Command) {
	fl := cmd.Flags()
	fl.StringArrayVar(&r.redact, "redact", nil, "redaction rule, repeatable: key:<attr-key>, hash:<attr-key> or regex:<pattern>")
	fl.BoolVar(&r.noDefault, "no-default-redact", false, "turn off the built-in redaction rules")
	fl.StringSliceVar(&r.keepKeys, "keep-keys", nil, `allowlist: keep only attributes whose key matches, comma-separated patterns like "service.name,k8s.*"`)
	fl.StringVar(&r.keepKeysFrom, "keep-keys-from", "", "allowlist from a file, one pattern per line (# comments)")
	fl.StringVar(&r.config, "redact-config", "", "redaction policy file (rules, default_rules, keep_keys), shared by the team")
}

// options builds the redaction part of capture options: the policy file,
// then the flags; the hash key comes from $OTELSIGHT_HASH_KEY.
func (r *redactFlags) options(stderr io.Writer) (capture.Options, error) {
	var o capture.Options
	pol := capture.Policy{}
	if r.config != "" {
		var err error
		if pol, err = capture.LoadPolicy(r.config); err != nil {
			return o, err
		}
	}
	hashes := false
	for _, s := range append(append([]string(nil), pol.Rules...), r.redact...) {
		rule, err := capture.ParseRule(s)
		if err != nil {
			return o, err
		}
		hashes = hashes || rule.Hash
		o.Rules = append(o.Rules, rule)
	}
	if pol.Defaults() && !r.noDefault {
		o.Rules = append(o.Rules, capture.DefaultRules()...)
	}
	lines := append(append([]string(nil), pol.KeepKeys...), r.keepKeys...)
	if r.keepKeysFrom != "" {
		b, err := os.ReadFile(r.keepKeysFrom)
		if err != nil {
			return o, fmt.Errorf("--keep-keys-from: %w", err)
		}
		lines = append(lines, strings.Split(string(b), "\n")...)
	}
	keep, err := capture.ParseKeepKeys(lines)
	if err != nil {
		return o, err
	}
	// An allowlist given (policy keep_keys, even [], --keep-keys, even '', or a file) that ends up
	// with no patterns is a mistake: an empty allowlist would keep every attribute.
	given := pol.KeepKeys != nil || r.keepKeys != nil || r.keepKeysFrom != ""
	if given && len(keep) == 0 {
		return o, errors.New("keep keys: the allowlist has no key patterns, and an empty allowlist would keep every attribute")
	}
	o.KeepKeys = keep
	if k := getenv(HashKeyEnv); k != "" {
		o.HashKey = []byte(k)
	} else if hashes {
		fmt.Fprintf(stderr, "warning: hash rules without $%s are plain SHA-256: a list of likely values (emails, user IDs) reverses them\n", HashKeyEnv)
	}
	return o, nil
}
