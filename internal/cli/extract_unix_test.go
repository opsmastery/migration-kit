//go:build unix

package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

// A FIFO or device is refused (a planted one would receive the snapshot);
// "-" writes to standard output.
func TestWriteSnapshotNonRegular(t *testing.T) {
	if err := writeSnapshot(os.DevNull, map[string]int{"assets": 1}); err != nil {
		t.Errorf("/dev/null: %v", err)
	}
	fifo := filepath.Join(t.TempDir(), "planted")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := writeSnapshot(fifo, map[string]int{"assets": 1}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("FIFO: err = %v", err)
	}
	// A descriptor path, as a shell's >(...) passes, is written through.
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := writeSnapshot(fmt.Sprintf("/dev/fd/%d", pw.Fd()), map[string]int{"assets": 5}); err != nil {
		t.Fatal(err)
	}
	_ = pw.Close()
	if got, _ := io.ReadAll(pr); !strings.Contains(string(got), `"assets": 5`) {
		t.Errorf("descriptor got %q", got)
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
