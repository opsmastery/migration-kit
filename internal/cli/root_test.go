package cli

import (
	"strings"
	"testing"
)

func TestCommandTree(t *testing.T) {
	root := NewRoot()
	want := []string{"extract", "translate", "assess", "prune", "parity", "collector-config", "check", "mcp", "serve"}
	for _, name := range want {
		c, _, err := root.Find([]string{name})
		if err != nil || c.Name() != name {
			t.Errorf("missing command %q (%v)", name, err)
		}
	}
	for _, sub := range []string{"ingest", "alerts", "panels", "slo"} {
		c, _, err := root.Find([]string{"parity", sub})
		if err != nil || c.Name() != sub {
			t.Errorf("missing parity subcommand %q (%v)", sub, err)
		}
	}
}

func TestStubsFailClearly(t *testing.T) {
	root := NewRoot()
	root.SetArgs([]string{"mcp"})
	err := root.Execute()
	if err == nil || !strings.Contains(err.Error(), "M5") {
		t.Errorf("an unbuilt command must return an error naming its milestone, got %v", err)
	}
}

func TestExtractRequiresCredentials(t *testing.T) {
	t.Setenv("DATADOG_API_KEY", "")
	t.Setenv("DATADOG_APP_KEY", "")
	root := NewRoot()
	root.SetArgs([]string{"extract", "--output", t.TempDir() + "/s.json"})
	if err := root.Execute(); err == nil {
		t.Error("extract without credentials must fail")
	}
}

func TestExtractRejectsUnknownSource(t *testing.T) {
	root := NewRoot()
	root.SetArgs([]string{"extract", "--source", "nope"})
	if err := root.Execute(); err == nil {
		t.Error("extract with an unknown source must fail")
	}
}

// Planned commands still run (and say they are not built) but stay out of
// help, so the command list shows only what works.
func TestStubsHidden(t *testing.T) {
	root := NewRoot()
	var buf strings.Builder
	root.SetOut(&buf)
	root.SetArgs([]string{"--help"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"mcp", "serve"} {
		if strings.Contains(buf.String(), "\n  "+name+" ") {
			t.Errorf("help lists %s:\n%s", name, buf.String())
		}
	}
	root = NewRoot()
	root.SetArgs([]string{"serve"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "not implemented yet") {
		t.Errorf("serve: %v", err)
	}
}
