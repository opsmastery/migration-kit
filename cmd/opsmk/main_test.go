package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// versionVar is the -X target used by the Makefile and .goreleaser.yaml.
// If the variable moves, both must change with it; this test catches drift.
const versionVar = "github.com/opsmastery/migration-kit/internal/cli.version"

// TestStaticBuildWithVersion builds the binary the way release builds do
// (CGO off, version injected by -ldflags) and checks the version comes through.
func TestStaticBuildWithVersion(t *testing.T) {
	if testing.Short() {
		t.Skip("builds a binary; skipped in -short mode")
	}
	bin := filepath.Join(t.TempDir(), "opsmk")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	const want = "v0.0.0-buildtest"

	build := exec.Command("go", "build", "-trimpath",
		"-ldflags", "-X "+versionVar+"="+want,
		"-o", bin, ".")
	build.Env = append(os.Environ(), "CGO_ENABLED=0")
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("CGO_ENABLED=0 build failed: %v\n%s", err, out)
	}

	out, err := exec.Command(bin, "--version").CombinedOutput()
	if err != nil {
		t.Fatalf("opsmk --version: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), want) {
		t.Errorf("opsmk --version = %q, want it to contain %q (ldflags -X target %s not applied)", out, want, versionVar)
	}
}
