package parity

import (
	"strings"
	"testing"
)

// The rule is on key names: the recorded tenant had no OneAgent host.
func TestOneAgentKeys(t *testing.T) {
	for key, want := range map[string]bool{
		"dt.host.cpu.usage":        true,
		"dt.service.request.count": true,
		"builtin:host.cpu.usage":   true,
		"tvt.seed.checkout.errors": false,
		"http.server.duration":     false,
		"dtx.custom":               false,
		"my.dt.metric":             false,
		"":                         false,
	} {
		if OneAgentKey(key) != want {
			t.Errorf("OneAgentKey(%q) = %v, want %v", key, !want, want)
		}
	}
	got := OneAgentKeys([]string{"dt.host.cpu.usage", "app.requests", "builtin:host.mem.usage", "dt.host.cpu.usage"})
	if strings.Join(got, " ") != "builtin:host.mem.usage dt.host.cpu.usage" {
		t.Errorf("OneAgentKeys = %v", got)
	}
	if OneAgentKeys([]string{"app.requests"}) != nil {
		t.Error("a key no OneAgent produces was listed")
	}
	if r := LimitedReason(got); !strings.Contains(r, "dt.host.cpu.usage") || !strings.Contains(r, "no copy to compare") {
		t.Errorf("reason = %q", r)
	}
}

// Limited is never a pass, and never hides a fail or an unproven check.
func TestOverallLimited(t *testing.T) {
	for _, c := range []struct {
		in   []Status
		want Status
	}{
		{[]Status{StatusPass, StatusLimited}, StatusLimited},
		{[]Status{StatusLimited}, StatusLimited},
		{[]Status{StatusLimited, StatusUnproven}, StatusUnproven},
		{[]Status{StatusUnproven, StatusLimited}, StatusUnproven},
		{[]Status{StatusLimited, StatusFail}, StatusFail},
		{[]Status{StatusPass, "something new"}, StatusUnproven},
	} {
		var cs []Check
		for _, s := range c.in {
			cs = append(cs, Check{Status: s})
		}
		if got := Overall(cs); got != c.want {
			t.Errorf("Overall(%v) = %s, want %s", c.in, got, c.want)
		}
	}
}
