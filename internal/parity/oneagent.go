package parity

import (
	"sort"
	"strings"
)

// StatusLimited means parity cannot compare the asset at all: the vendor
// side produces the data itself and nothing writes it to the other side.
// It is a finding about the estate, not a lack of data, and it is never a
// pass.
const StatusLimited Status = "limited"

// OneAgentKey reports whether a Dynatrace metric key is one the platform
// or a OneAgent produces: a Grail key under "dt." or a classic key under
// "builtin:". In a dual-write window an OTLP gateway never carries these,
// so the open side has no second copy to compare.
//
// The rule is on the key's name. It was not checked against a tenant with
// a OneAgent host: the recorded trial tenant had none.
func OneAgentKey(key string) bool {
	return strings.HasPrefix(key, "dt.") || strings.HasPrefix(key, "builtin:")
}

// OneAgentKeys returns the keys OneAgentKey holds for, sorted, no repeats.
func OneAgentKeys(keys []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, k := range keys {
		if OneAgentKey(k) && !seen[k] {
			seen[k] = true
			out = append(out, k)
		}
	}
	sort.Strings(out)
	return out
}

// LimitedReason is the reason a check over OneAgent keys reports.
func LimitedReason(keys []string) string {
	return "reads " + strings.Join(keys, ", ") + ": a OneAgent or the platform produces these keys, a dual-write gateway does not carry them, so the open side has no copy to compare"
}
