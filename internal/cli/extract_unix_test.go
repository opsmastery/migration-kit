//go:build unix

package cli

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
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
	// A descriptor path other than 1 or 2 (a shell's >(...)) is refused
	// before any API call.
	pr, pw, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = pr.Close(); _ = pw.Close() }()
	if err := checkOutput(fmt.Sprintf("/dev/fd/%d", pw.Fd())); err == nil || !strings.Contains(err.Error(), "-o -") {
		t.Errorf("descriptor path: err = %v", err)
	}
	// Also when the descriptor is a regular file (macOS reports its mode),
	// and when it is closed.
	f, err := os.CreateTemp(t.TempDir(), "fd")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	n := f.Fd()
	cases := []string{fmt.Sprintf("/dev/fd/%d", n), fmt.Sprintf("/dev//fd/%d", n), fmt.Sprintf("/dev/./fd/%d", n), "/dev/fd/9999", "/proc/self/fd/9999"}
	if runtime.GOOS == "darwin" {
		cases = append(cases, fmt.Sprintf("/DEV/fd/%d", n)) // case-insensitive volume
	}
	// An existing device is refused as not a regular file, for any user.
	if _, err := os.Stat("/dev/zero"); err == nil {
		cases = append(cases, "/dev/zero")
	}
	for _, p := range cases {
		if err := checkOutput(p); err == nil {
			t.Errorf("%s passed the check", p)
		}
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
