package cli

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The snapshot is written owner-only, through a temporary file: a failed
// write leaves the previous snapshot as it was, and no temporary file.
func TestWriteSnapshot(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "snapshot.json")
	if err := writeSnapshot(out, map[string]int{"assets": 1}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	if err := writeSnapshot(out, map[string]any{"bad": func() {}}); err == nil {
		t.Fatal("encoding a function succeeded")
	}
	data, _ := os.ReadFile(out)
	if !strings.Contains(string(data), `"assets": 1`) {
		t.Errorf("the previous snapshot was changed: %s", data)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("%d files left in the folder, want 1", len(entries))
	}
}

// A symlink to a file is refused: a planted link must not overwrite the
// file it points to.
func TestWriteSnapshotSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "victim.conf")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "snapshot.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if err := writeSnapshot(link, map[string]int{"assets": 2}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("err = %v", err)
	}
	if data, _ := os.ReadFile(target); string(data) != "keep" {
		t.Errorf("the link's target was changed: %s", data)
	}
}

// A dangling symlink is refused, not followed to create a file where it
// points (it may be planted in a shared folder).
func TestWriteSnapshotDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "snapshot.json")
	target := filepath.Join(dir, "elsewhere", "config.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if err := writeSnapshot(link, map[string]int{"assets": 3}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(target); err == nil {
		t.Error("created the dangling link's target")
	}
}

// A bad output path fails before any Datadog call (no keys are set here).
func TestExtractChecksOutputFirst(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "snapshot.json")
	if err := os.Symlink(filepath.Join(dir, "x"), link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	t.Setenv("DATADOG_API_KEY", "")
	err := extractRun(context.Background(), "datadog", link, ddConn{}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("err = %v", err)
	}
}

// A missing output in a writable folder passes the check and leaves no
// probe file behind.
func TestCheckOutputProbe(t *testing.T) {
	dir := t.TempDir()
	if err := checkOutput(filepath.Join(dir, "snapshot.json")); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("%d files left", len(entries))
	}
	if err := checkOutput(filepath.Join(dir, "missing", "snapshot.json")); err == nil {
		t.Error("a missing folder passed the check")
	}
}
