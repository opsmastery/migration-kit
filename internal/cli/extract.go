package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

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
			return extractRun(cmd.Context(), sourceName, output, cmd.OutOrStdout())
		},
	}
	cmd.Flags().StringVar(&sourceName, "source", "datadog", "source system to extract from (datadog)")
	cmd.Flags().StringVarP(&output, "output", "o", "snapshot.json", "file to write the snapshot to")
	return cmd
}

func extractRun(ctx context.Context, sourceName, output string, out io.Writer) error {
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
	// One look at the path decides: a symlink updates its target (which
	// must exist: a dangling link, perhaps planted in a shared folder, is
	// refused rather than followed to create a file), and a device or pipe
	// (-o /dev/stdout, a symlink on macOS and Linux) is written directly,
	// as there is no folder to stage in.
	if fi, err := os.Lstat(output); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			target, err := filepath.EvalSymlinks(output)
			if err != nil {
				return fmt.Errorf("write snapshot: %s is a symlink whose target cannot be resolved (%w); refusing to follow it", output, err)
			}
			if fi, err = os.Stat(target); err != nil {
				return fmt.Errorf("write snapshot: %w", err)
			}
			output = target
		}
		if !fi.Mode().IsRegular() {
			return writeSnapshotDirect(output, snapshot)
		}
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

func writeSnapshotDirect(output string, snapshot any) error {
	f, err := os.OpenFile(output, os.O_WRONLY|os.O_TRUNC, 0)
	if err != nil {
		return fmt.Errorf("create output file: %w", err)
	}
	enc := json.NewEncoder(f)
	enc.SetIndent("", "  ")
	if err := enc.Encode(snapshot); err != nil {
		_ = f.Close()
		return fmt.Errorf("write snapshot: %w", err)
	}
	return f.Close()
}
