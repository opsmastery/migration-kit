package cli

import (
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

// A FIFO or device is refused (a planted one would receive the snapshot);
// "-" writes to standard output.
func TestWriteSnapshotNonRegular(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no /dev/null")
	}
	if err := writeSnapshot(os.DevNull, map[string]int{"assets": 1}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("device: err = %v", err)
	}
	old := os.Stdout
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	os.Stdout = w
	err = writeSnapshot("-", map[string]int{"assets": 4})
	os.Stdout = old
	_ = w.Close()
	if err != nil {
		t.Fatal(err)
	}
	out, _ := io.ReadAll(r)
	if !strings.Contains(string(out), `"assets": 4`) {
		t.Errorf("stdout got %q", out)
	}
}
