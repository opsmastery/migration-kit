package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCollectorConfig(t *testing.T) {
	dir := t.TempDir()
	snap := filepath.Join("..", "..", "testdata", "datadog", "snapshot.json")
	out, err := runCLI(t, "collector-config", "-i", snap, "-o", dir, "--load-balancer", "gw.example.internal")
	if err != nil {
		t.Fatal(err, out)
	}
	if !strings.Contains(out, "Dual-write config for datadog (signals from the snapshot's queries") {
		t.Errorf("output:\n%s", out)
	}
	for _, f := range []string{"gateway.yaml", "loadbalancer.yaml", "collector.env.example"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Error(err)
		}
	}
	gw, _ := os.ReadFile(filepath.Join(dir, "gateway.yaml"))
	if !strings.Contains(string(gw), "cumulativetodelta") {
		t.Error("datadog gateway lacks cumulativetodelta")
	}
	if _, err := runCLI(t, "collector-config", "-o", dir); err == nil {
		t.Error("no vendor and no snapshot should fail")
	}
	if _, err := runCLI(t, "collector-config", "--vendor", "dynatrace", "--signals", "metrics", "--input-temporality", "delta", "-o", dir); err != nil {
		t.Error(err)
	}
}
