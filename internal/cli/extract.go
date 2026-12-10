package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/opsmastery/migration-kit/internal/source/datadog"
)

func extractCmd() *cobra.Command {
	var sourceName, output string
	cmd := &cobra.Command{
		Use:   "extract",
		Short: "Read dashboards, monitors and SLOs from a source into a local snapshot (read-only)",
		Long: `Extract reads dashboards, monitors and SLOs from a vendor's documented APIs.
It is read-only and requires customer-authorized credentials.

Credentials are read from the environment, never from flags:
  datadog: DATADOG_API_KEY and DATADOG_APP_KEY, and optionally DD_SITE
           (or DATADOG_SITE) for a site other than datadoghq.com,
           for example datadoghq.eu or us5.datadoghq.com`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if _, ok := streamTarget(output); ok {
				out = cmd.ErrOrStderr() // keep standard output for the snapshot
			}
			return extractRun(cmd.Context(), sourceName, output, out)
		},
	}
	cmd.Flags().StringVar(&sourceName, "source", "datadog", "source system to extract from (datadog)")
	cmd.Flags().StringVarP(&output, "output", "o", "snapshot.json", "file to write the snapshot to, owner-only (- for standard output, where a redirect's permissions are up to you)")
	return cmd
}

func extractRun(ctx context.Context, sourceName, output string, out io.Writer) error {
	// Before any API call, so a bad path fails at once.
	if err := checkOutput(output); err != nil {
		return err
	}
	switch sourceName {
	case "datadog":
		return extractDatadog(ctx, output, out)
	default:
		return fmt.Errorf("unsupported source %q (supported: datadog)", sourceName)
	}
}

func extractDatadog(ctx context.Context, output string, out io.Writer) error {
	apiKey := os.Getenv("DATADOG_API_KEY")
	appKey := os.Getenv("DATADOG_APP_KEY")
	if apiKey == "" {
		return fmt.Errorf("DATADOG_API_KEY environment variable is required")
	}
	if appKey == "" {
		return fmt.Errorf("DATADOG_APP_KEY environment variable is required")
	}

	site := os.Getenv("DD_SITE")
	if site == "" {
		site = os.Getenv("DATADOG_SITE")
	}
	client, err := datadog.NewClientForSite(apiKey, appKey, site)
	if err != nil {
		return err
	}
	snapshot, err := client.Snapshot(ctx)
	if err != nil {
		return fmt.Errorf("extract from Datadog: %w", err)
	}

	if err := writeSnapshot(output, snapshot); err != nil {
		return err
	}

	_, _ = fmt.Fprintf(out, "Extracted %d assets from Datadog to %s\n", len(snapshot.Assets), output)
	return nil
}

// writeSnapshot writes the snapshot owner-only (0600: it holds the full
// configuration of the account's monitors, including notification text),
// to a temporary file in the same folder renamed into place, so a failed
// write never leaves a partial snapshot under the output name.
func writeSnapshot(output string, snapshot any) error {
	if f, ok := streamTarget(output); ok {
		return encodeSnapshot(f, snapshot)
	}
	if output == os.DevNull {
		return encodeSnapshot(io.Discard, snapshot)
	}
	if isDescriptorPath(output) {
		return writeSnapshotDirect(output, snapshot)
	}
	if err := checkOutput(output); err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(output), "."+filepath.Base(output)+".tmp-*")
	if err != nil {
		return fmt.Errorf("create output file: %w", err)
	}
	tmp := f.Name()
	defer func() { _ = os.Remove(tmp) }() // a no-op once renamed
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(snapshot); err != nil {
		_ = f.Close()
		return fmt.Errorf("write snapshot: %w", err)
	}
	if err := f.Close(); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}
	if err := os.Rename(tmp, output); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}
	return nil
}

// streamTarget returns standard output or error when an output names
// one: "-", /dev/stdout, /dev/stderr, or descriptor 1 or 2 under /dev/fd
// or /proc/self/fd. They are written through the process's own files,
// never opened by name, so redirection works whatever they point to.
func streamTarget(output string) (*os.File, bool) {
	switch output {
	case "-", "/dev/stdout", "/dev/fd/1", "/proc/self/fd/1":
		return os.Stdout, true
	case "/dev/stderr", "/dev/fd/2", "/proc/self/fd/2":
		return os.Stderr, true
	}
	return nil, false
}

// isDescriptorPath reports another descriptor path, as a shell's >(...)
// passes. These live in kernel-owned folders, where nothing can be
// planted, and are opened by name.
func isDescriptorPath(output string) bool {
	for _, prefix := range []string{"/dev/fd/", "/proc/self/fd/"} {
		if rest, ok := strings.CutPrefix(output, prefix); ok {
			if n, err := strconv.Atoi(rest); err == nil && n >= 0 {
				return true
			}
		}
	}
	return false
}

// checkOutput runs before any API call. A descriptor path must be open.
// Any other output that exists must be a regular file: a symlink, FIFO or
// device, perhaps planted in a shared folder, is refused rather than
// followed. The write goes to a temporary file renamed over the name, and
// a rename replaces the entry itself, never writing through a link swapped
// in after this check.
func checkOutput(output string) error {
	if _, ok := streamTarget(output); ok || output == os.DevNull {
		return nil
	}
	if isDescriptorPath(output) {
		if _, err := os.Stat(output); err != nil {
			return fmt.Errorf("output %s: descriptor not open: %w", output, err)
		}
		return nil
	}
	if fi, err := os.Lstat(output); err == nil && !fi.Mode().IsRegular() {
		return fmt.Errorf("output %s is not a regular file (%s); pass a file path, or - for standard output", output, fi.Mode().Type())
	}
	return nil
}

func encodeSnapshot(w io.Writer, snapshot any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(snapshot); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}
	return nil
}

// writeSnapshotDirect writes to a descriptor path, opened by name for
// writing; the shell that set up the descriptor decided the rest.
func writeSnapshotDirect(output string, snapshot any) error {
	f, err := os.OpenFile(output, os.O_WRONLY, 0)
	if err != nil {
		return fmt.Errorf("create output file: %w", err)
	}
	if err := encodeSnapshot(f, snapshot); err != nil {
		_ = f.Close()
		return err
	}
	return f.Close()
}
