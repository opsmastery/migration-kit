package cli

import (
	"path/filepath"
	"strings"
	"testing"
)

func TestCheck(t *testing.T) {
	dir := t.TempDir()
	snap := filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json")
	if out, err := runCLI(t, "translate", "-i", snap, "-o", dir); err != nil {
		t.Fatal(err, out)
	}
	out, err := runCLI(t, "check", dir)
	if err != nil || !strings.Contains(out, ": OK (45 assets") {
		t.Fatalf("%v\n%s", err, out)
	}
	out, err = runCLI(t, "check", dir, "--max-manual", "0", "--format", "json")
	if err == nil || !strings.Contains(out, `"ok": false`) {
		t.Errorf("max-manual 0 should fail: %v\n%s", err, out)
	}
	if _, err := runCLI(t, "check", t.TempDir()); err == nil {
		t.Error("an empty directory should fail")
	}
}
