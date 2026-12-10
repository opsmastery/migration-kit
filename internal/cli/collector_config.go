package cli

import (
	"fmt"
	"io"
	"path/filepath"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"github.com/opsmastery/migration-kit/internal/collector"
	"github.com/opsmastery/migration-kit/internal/ir"
)

type collectorFlags struct {
	input, vendor, temporality, queueDir, lb, tierTLS, out string
	signals                                                []string
}

func collectorConfigCmd() *cobra.Command {
	var f collectorFlags
	cmd := &cobra.Command{
		Use:   "collector-config",
		Short: "Generate an OpenTelemetry Collector dual-write config",
		Long: `Collector-config writes the gateway Collector configuration for the dual-write
window (docs/design/collector-config.md, ADR 0003): one intake per signal, then
one pipeline, exporter and persistent queue per backend, with delta conversion
on the vendor branch (or cumulative conversion on the open branch when the SDKs
send delta).

Signals come from --signals, else from the queries in a snapshot (-i), else all
three. Endpoints and keys are environment references; collector.env.example
lists their names. --load-balancer also writes loadbalancer.yaml, the tier that
routes each metric stream and trace to one gateway so the stateful conversion
sees all of it.

Check the output with: otelcol-contrib validate --config=<dir>/gateway.yaml`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return collectorRun(f, cmd.OutOrStdout())
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&f.input, "input", "i", "", "snapshot file: take the vendor and signals from it")
	fl.StringVar(&f.vendor, "vendor", "", "the current backend: "+strings.Join(collector.Vendors, ", ")+" (default: the snapshot's)")
	fl.StringSliceVar(&f.signals, "signals", nil, "signals to route: metrics, logs, traces")
	fl.StringVar(&f.temporality, "input-temporality", "cumulative", "what the SDKs send: cumulative or delta")
	fl.StringVar(&f.queueDir, "queue-dir", "/var/lib/otelcol", "directory for the persistent queues")
	fl.StringVar(&f.lb, "load-balancer", "", "DNS name of the gateway tier: also write loadbalancer.yaml")
	fl.StringVar(&f.tierTLS, "tier-tls", collector.TierTLS, "transport between loadbalancer.yaml and the gateways, set on both: tls or insecure")
	fl.StringVarP(&f.out, "out", "o", "collector", "output directory")
	return cmd
}

func collectorRun(f collectorFlags, out io.Writer) error {
	o := collector.Options{Vendor: f.vendor, InputTemporality: f.temporality, QueueDir: f.queueDir, LoadBalancer: f.lb, TierTLS: f.tierTLS}
	from := "--signals"
	if f.input != "" {
		snap, err := readSnapshot(f.input)
		if err != nil {
			return err
		}
		if o.Vendor == "" {
			o.Vendor = snap.Vendor
		}
		if len(f.signals) == 0 {
			o.Signals = collector.SignalsOf(snap)
			from = "the snapshot's queries"
		}
	}
	for _, s := range f.signals {
		o.Signals = append(o.Signals, ir.Signal(strings.TrimSpace(s)))
	}
	if len(o.Signals) == 0 {
		o.Signals = collector.AllSignals
		from = "default"
	}
	if o.Vendor == "" {
		return fmt.Errorf("give --vendor or a snapshot (-i)")
	}
	files, err := collector.Generate(o)
	if err != nil {
		return err
	}
	names := make([]string, 0, len(files))
	for n := range files {
		names = append(names, n)
	}
	sort.Strings(names)
	sigs := make([]string, len(o.Signals))
	for i, s := range o.Signals {
		sigs[i] = string(s)
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Dual-write config for %s (signals from %s: %s; input %s):\n", o.Vendor, from, strings.Join(sigs, ", "), o.InputTemporality)
	for _, n := range names {
		p := filepath.Join(f.out, n)
		if err := writeFile(p, files[n]); err != nil {
			return err
		}
		fmt.Fprintf(&b, "  %s\n", p)
	}
	fmt.Fprintf(&b, "Validate with: otelcol-contrib validate --config=%s\n", filepath.Join(f.out, "gateway.yaml"))
	_, err = io.WriteString(out, b.String())
	return err
}
