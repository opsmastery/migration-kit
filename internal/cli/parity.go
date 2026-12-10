package cli

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/opsmastery/migration-kit/internal/parity"
	"github.com/opsmastery/migration-kit/internal/parity/backend"
)

// ParitySchema identifies the JSON layout of parity results.
const ParitySchema = "opsmk.dev/parity/v1alpha1"

type ingestFlags struct {
	open, vendor, gatewayMetrics string
	exporters                    []string
	match                        string
	window, settle               time.Duration
	emit                         bool
	otlp                         string
	series                       int
	interval                     time.Duration
	run, namespace               string
	jsonOut                      string
}

func parityIngestCmd() *cobra.Command {
	var f ingestFlags
	cmd := &cobra.Command{
		Use:   "ingest",
		Short: "Step 0: prove both backends hold the same data",
		Long: `Ingest runs the Step 0 checks of a dual-write window (docs/design/parity.md):

  canary          each side holds the opsmk_canary samples written for this run
  exporter        each gateway branch sent what the gateway accepted, with no send failures
  top-N series    the other side holds the series of the reference side's largest metrics
  rejections      no gateway or backend rejection counter grew

With --emit, opsmk writes the canary through the gateway's OTLP/HTTP intake for
--window, waits --settle, then checks. Without it, the canary check uses a run
written earlier (--run) or is unproven.

Both sides are Prometheus-compatible query APIs (Prometheus, Mimir, Thanos, or a
Prometheus standing in for the vendor). Every request is a read, except the
canary writes with --emit.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, stop := signal.NotifyContext(cmd.Context(), os.Interrupt)
			defer stop()
			return ingestRun(ctx, f, cmd.OutOrStdout(), time.Now)
		},
	}
	fl := cmd.Flags()
	fl.StringVar(&f.open, "open", "", "open backend query URL (Prometheus API)")
	fl.StringVar(&f.vendor, "vendor", "", "vendor-side query URL (Prometheus API), the reference for the top-N check")
	fl.StringVar(&f.gatewayMetrics, "gateway-metrics", "", "query URL holding the gateway's own metrics (default: --open)")
	fl.StringSliceVar(&f.exporters, "exporters", nil, "gateway exporters to check (default: all but forward/...)")
	fl.StringVar(&f.match, "match", "", `selector for the top-N check, e.g. {service_namespace="opsmk-lab"}`)
	fl.DurationVar(&f.window, "window", 10*time.Minute, "comparison window")
	fl.DurationVar(&f.settle, "settle", 2*time.Minute, "time for late points to arrive before checking")
	fl.BoolVar(&f.emit, "emit", false, "write the canary through the gateway first")
	fl.StringVar(&f.otlp, "otlp", "http://127.0.0.1:14318", "gateway OTLP/HTTP intake for --emit")
	fl.IntVar(&f.series, "canary-series", 50, "canary series per tick")
	fl.DurationVar(&f.interval, "canary-interval", 10*time.Second, "canary tick interval")
	fl.StringVar(&f.run, "run", "", "canary run id (default: generated)")
	fl.StringVar(&f.namespace, "namespace", "opsmk-lab", "service.namespace of the canary")
	fl.StringVar(&f.jsonOut, "json", "", "also write the result as JSON to this file")
	_ = cmd.MarkFlagRequired("open")
	_ = cmd.MarkFlagRequired("vendor")
	return cmd
}

// IngestResult is the JSON form of a Step 0 run.
type IngestResult struct {
	SchemaVersion string         `json:"schemaVersion"`
	Status        parity.Status  `json:"status"`
	Window        parity.Window  `json:"window"`
	Run           string         `json:"run,omitempty"`
	Checks        []parity.Check `json:"checks"`
}

func ingestRun(ctx context.Context, f ingestFlags, out io.Writer, now func() time.Time) error {
	if f.window < time.Minute || f.interval <= 0 || f.series < 1 {
		return fmt.Errorf("--window must be at least 1m, --canary-interval positive and --canary-series at least 1")
	}
	open := &backend.Prometheus{URL: f.open}
	vendor := &backend.Prometheus{URL: f.vendor}
	gw := open
	if f.gatewayMetrics != "" {
		gw = &backend.Prometheus{URL: f.gatewayMetrics}
	}
	run := f.run
	expected := 0
	var w parity.Window
	if f.emit {
		if run == "" {
			run = "r" + now().UTC().Format("20060102t150405")
		}
		c := parity.Canary{Endpoint: f.otlp, Run: run, Series: f.series, Namespace: f.namespace}
		start := now()
		_, _ = fmt.Fprintf(out, "Writing canary run %s (%d series every %s) for %s...\n", run, f.series, f.interval, f.window)
		tick := time.NewTicker(f.interval)
		defer tick.Stop()
		for t := start.Add(f.interval / 2); t.Before(start.Add(f.window)); t = t.Add(f.interval) {
			if err := sleepUntil(ctx, t, now); err != nil {
				return err
			}
			if err := c.Send(ctx, t); err != nil {
				return err
			}
			expected += f.series
		}
		w = parity.Window{Start: start, End: start.Add(f.window)}
		_, _ = fmt.Fprintf(out, "Waiting %s for late points...\n", f.settle)
		if err := sleepUntil(ctx, w.End.Add(f.settle), now); err != nil {
			return err
		}
	} else {
		end := now().Add(-f.settle)
		w = parity.Window{Start: end.Add(-f.window), End: end}
	}

	sides := map[string]backend.Querier{"open": open, "vendor": vendor}
	r := parity.DefaultIngestRule
	var canary parity.Check
	if run != "" {
		if expected == 0 {
			// A run written earlier: the expected count is what the
			// reference (vendor) side holds, so loss on the open side shows.
			canary = parity.CheckCanary(ctx, sides, run, canaryWritten(ctx, vendor, run, w), w, r)
		} else {
			canary = parity.CheckCanary(ctx, sides, run, expected, w, r)
		}
	} else {
		canary = parity.Check{Name: "canary", Status: parity.StatusUnproven, Summary: "no canary run: use --emit or --run"}
	}
	checks := []parity.Check{
		canary,
		parity.CheckCounters(ctx, gw, f.exporters, w, r),
		parity.CheckTopSeries(ctx, vendor, open, f.match, w, r), // the old side is the reference
		parity.CheckRejections(ctx, gw, w),
	}
	res := IngestResult{SchemaVersion: ParitySchema, Status: parity.Overall(checks), Window: w, Run: run, Checks: checks}

	var b strings.Builder
	fmt.Fprintf(&b, "Ingest parity %s to %s: %s\n", w.Start.UTC().Format(time.RFC3339), w.End.UTC().Format(time.RFC3339), strings.ToUpper(string(res.Status)))
	for _, c := range checks {
		fmt.Fprintf(&b, "  %-9s %-18s %s\n", c.Status, c.Name, c.Summary)
		for _, d := range c.Details {
			fmt.Fprintf(&b, "              %s\n", d)
		}
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return err
	}
	if f.jsonOut != "" {
		data, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		if err := writeFile(f.jsonOut, append(data, '\n')); err != nil {
			return err
		}
	}
	if res.Status == parity.StatusFail {
		return fmt.Errorf("ingest parity failed")
	}
	return nil
}

// canaryWritten counts the samples of a past run on the reference side.
func canaryWritten(ctx context.Context, q backend.Querier, run string, w parity.Window) int {
	ss, err := q.QueryRange(ctx, fmt.Sprintf(`sum(count_over_time(opsmk_canary{run=%q}[%ds]))`, run, int(w.End.Sub(w.Start).Seconds())), w.End.Add(-time.Minute), w.End, time.Minute)
	if err != nil || len(ss) == 0 || len(ss[0].Points) == 0 {
		return 0
	}
	return int(ss[0].Points[len(ss[0].Points)-1].V)
}

func sleepUntil(ctx context.Context, t time.Time, now func() time.Time) error {
	d := t.Sub(now())
	if d <= 0 {
		return nil
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
