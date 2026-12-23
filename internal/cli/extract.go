package cli

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"github.com/opsmastery/migration-kit/internal/source/datadog"
	"github.com/opsmastery/migration-kit/internal/source/dynatrace"
)

func extractCmd() *cobra.Command {
	var sourceName, output string
	var conn ddConn
	cmd := &cobra.Command{
		Use:   "extract",
		Short: "Read dashboards, monitors and SLOs from a source into a local snapshot (read-only)",
		Long: `Extract reads dashboards, monitors and SLOs from a vendor's documented APIs.
It is read-only and requires customer-authorized credentials.

Credentials are read from the environment, never from flags:
  datadog: DATADOG_API_KEY and DATADOG_APP_KEY, and optionally DD_SITE
           (or DATADOG_SITE) for a site other than datadoghq.com,
           for example datadoghq.eu or us5.datadoghq.com
  dynatrace: DT_ENVIRONMENT (the environment ID, the abc12345 in
           abc12345.apps.dynatrace.com) and DT_PLATFORM_TOKEN

With --source dynatrace it reads Davis anomaly detectors, SLOs, and the
tenant's own Dashboards and Notebooks through the platform APIs. Documents a
Dynatrace app shipped are counted and left out. Classic dashboards, metric
events and classic SLOs are not read. Every Dynatrace asset is graded manual:
opsmk does not translate DQL yet.

--api-url replaces the vendor's API host, for a proxy in front of it; it
must be https. --ca-file adds CA certificates to trust, for a proxy that
inspects TLS.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			out := cmd.OutOrStdout()
			if _, ok := streamTarget(output); ok {
				out = cmd.ErrOrStderr() // keep standard output for the snapshot
			}
			return extractRun(cmd.Context(), sourceName, output, conn, out)
		},
	}
	cmd.Flags().StringVar(&sourceName, "source", "datadog", "source system to extract from (datadog or dynatrace)")
	conn.addFlags(cmd.Flags())
	cmd.Flags().StringVarP(&output, "output", "o", "snapshot.json", "file to write the snapshot to, owner-only (- for standard output, where a redirect's permissions are up to you)")
	return cmd
}

func extractRun(ctx context.Context, sourceName, output string, conn ddConn, out io.Writer) error {
	// Before any API call, so a bad path fails at once.
	if err := checkOutput(output); err != nil {
		return err
	}
	switch sourceName {
	case "datadog":
		return extractDatadog(ctx, output, conn, out)
	case "dynatrace":
		return extractDynatrace(ctx, output, conn, out)
	default:
		return fmt.Errorf("unsupported source %q (supported: datadog, dynatrace)", sourceName)
	}
}

func extractDynatrace(ctx context.Context, output string, conn ddConn, out io.Writer) error {
	env := os.Getenv("DT_ENVIRONMENT")
	token := os.Getenv("DT_PLATFORM_TOKEN")
	if env == "" {
		return fmt.Errorf("DT_ENVIRONMENT environment variable is required")
	}
	if token == "" {
		return fmt.Errorf("DT_PLATFORM_TOKEN environment variable is required")
	}
	client, err := dynatrace.NewClient(env, token)
	if err != nil {
		return err
	}
	base := ""
	if conn.apiURL != "" {
		if base, err = checkAPIURL(conn.apiURL); err != nil {
			return err
		}
	}
	hc, err := conn.httpClient()
	if err != nil {
		return err
	}
	client.WithEndpoint(base, hc)
	res, err := client.Extract(ctx)
	if err != nil {
		return fmt.Errorf("extract from Dynatrace: %w", err)
	}
	if err := writeSnapshot(output, res.Snapshot); err != nil {
		return err
	}
	_, _ = fmt.Fprintf(out, "Extracted %d assets from Dynatrace to %s\n", len(res.Snapshot.Assets), output)
	if res.ReadyMade > 0 {
		_, _ = fmt.Fprintf(out, "Left out %d ready-made documents: a Dynatrace app shipped them, they are not the tenant's own.\n", res.ReadyMade)
	}
	if res.OtherDocuments > 0 {
		_, _ = fmt.Fprintf(out, "Left out %d documents that are neither a Dashboard nor a Notebook.\n", res.OtherDocuments)
	}
	_, _ = fmt.Fprintln(out, "Not read: classic dashboards, metric events and classic SLOs. opsmk reads the platform APIs only.")
	return nil
}

func extractDatadog(ctx context.Context, output string, conn ddConn, out io.Writer) error {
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
	base, err := conn.base(site)
	if err != nil {
		return err
	}
	hc, err := conn.httpClient()
	if err != nil {
		return err
	}
	client.WithEndpoint(base, hc)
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

// checkOutput runs before any API call. An output that exists must be a
// regular file: a symlink, FIFO, device or other descriptor path (a
// shell's >(...) included), perhaps planted in a shared folder, is refused
// rather than followed; standard output covers the piped cases. The write
// goes to a temporary file renamed over the name, and a rename replaces
// the entry itself, never writing through a link swapped in after this
// check.
func checkOutput(output string) error {
	if _, ok := streamTarget(output); ok || output == os.DevNull {
		return nil
	}
	fi, err := os.Lstat(output)
	switch {
	case errors.Is(err, os.ErrNotExist):
		// Nothing there yet: the probe below decides.
	case err != nil:
		return fmt.Errorf("output %s: %w", output, err)
	case !fi.Mode().IsRegular():
		return fmt.Errorf("output %s is not a regular file (%s); pass a file path, or -o - and pipe or redirect standard output", output, fi.Mode().Type())
	}
	return probeDir(output)
}

// probeDir creates and removes a temporary file where writeSnapshot will
// stage its write. It tests the real need rather than the path's spelling:
// a descriptor folder (/dev/fd, /proc/self/fd, in any spelling or case)
// or a read-only folder fails here, before any API call.
func probeDir(output string) error {
	f, err := os.CreateTemp(filepath.Dir(output), "."+filepath.Base(output)+".probe-*")
	if err != nil {
		return fmt.Errorf("output %s: cannot write a file in its folder (%w); pass a file path in a writable folder, or -o - and pipe or redirect standard output", output, err)
	}
	_ = f.Close()
	return os.Remove(f.Name())
}

func encodeSnapshot(w io.Writer, snapshot any) error {
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	if err := enc.Encode(snapshot); err != nil {
		return fmt.Errorf("write snapshot: %w", err)
	}
	return nil
}
