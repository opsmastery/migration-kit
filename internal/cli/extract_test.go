package cli

import (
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

// A symlinked output updates the link's target and keeps the link.
func TestWriteSnapshotSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "shared", "snapshot.json")
	if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(target, []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "snapshot.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if err := writeSnapshot(link, map[string]int{"assets": 2}); err != nil {
		t.Fatal(err)
	}
	if fi, err := os.Lstat(link); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("the link was replaced: %v %v", fi, err)
	}
	if data, _ := os.ReadFile(target); !strings.Contains(string(data), `"assets": 2`) {
		t.Errorf("target not updated: %s", data)
	}
}

// A dangling symlink: the target is created and the link kept.
func TestWriteSnapshotDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, "shared"), 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "snapshot.json")
	if err := os.Symlink(filepath.Join("shared", "snapshot.json"), link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if err := writeSnapshot(link, map[string]int{"assets": 3}); err != nil {
		t.Fatal(err)
	}
	if data, _ := os.ReadFile(filepath.Join(dir, "shared", "snapshot.json")); !strings.Contains(string(data), `"assets": 3`) {
		t.Errorf("target not written: %s", data)
	}
}

// A device behind a symlink (-o /dev/stdout) is written directly.
func TestWriteSnapshotDevice(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/null")
	}
	dir := t.TempDir()
	link := filepath.Join(dir, "out.json")
	if err := os.Symlink(os.DevNull, link); err != nil {
		t.Fatal(err)
	}
	if err := writeSnapshot(link, map[string]int{"assets": 1}); err != nil {
		t.Errorf("device through a symlink: %v", err)
	}
	if err := writeSnapshot(os.DevNull, map[string]int{"assets": 1}); err != nil {
		t.Errorf("device: %v", err)
	}
}
