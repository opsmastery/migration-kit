// Package cli wires the opsmk commands. Commands are thin: they parse flags
// and call the packages under internal/.
package cli

import (
	"fmt"
	"os"

	"github.com/spf13/cobra"
)

// version is set at build time: -ldflags "-X .../internal/cli.version=v0.1.0".
var version = "dev"

// Execute runs the CLI and returns the process exit code.
func Execute() int {
	if err := NewRoot().Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "opsmk:", err)
		return 1
	}
	return 0
}

// NewRoot builds the command tree.
func NewRoot() *cobra.Command {
	root := &cobra.Command{
		Use:   "opsmk",
		Short: "Observability Migration Kit: move dashboards, monitors and SLOs to open formats, and prove they behave the same",
		Long: `The Observability Migration Kit (opsmk) moves the assets locked inside a vendor
(dashboards, monitors and SLOs) into open formats, and proves the result behaves
the same. It is vendor-neutral: it converts to Prometheus rules, Perses or Grafana
dashboards and OpenSLO, not to any one paid platform.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		Version:       version,
	}
	root.AddCommand(
		extractCmd(),
		stub("translate", "Translate a snapshot into open formats, grading every asset", "M1"),
		stub("assess", "Print estate size, translatable share and retire candidates", "M2"),
		stub("prune", "Mark assets for retirement from usage evidence", "M3"),
		parityCmd(),
		stub("collector-config", "Generate an OpenTelemetry Collector dual-write config", "M4"),
		stub("check", "Offline CI check of a migration repo (manifest, grades, parity evidence)", "M4"),
		stub("mcp", "Run the read-only MCP server", "M5"),
		stub("serve", "Run as a long-lived agent for the hosted service", "M7"),
	)
	return root
}

func parityCmd() *cobra.Command {
	p := &cobra.Command{
		Use:   "parity",
		Short: "Prove migrated assets behave like the originals",
	}
	p.AddCommand(
		stub("ingest", "Step 0: prove both backends hold the same data", "M3"),
		stub("alerts", "Compare old and new alert firings over a window", "M3"),
		stub("panels", "Compare dashboard panel series on both backends", "M3"),
		stub("slo", "Compare error-budget consumption", "M5"),
	)
	return p
}

// stub registers a command that is planned but not built yet.
func stub(use, short, milestone string) *cobra.Command {
	return &cobra.Command{
		Use:   use,
		Short: short,
		RunE: func(*cobra.Command, []string) error {
			return fmt.Errorf("%s is not implemented yet (planned for %s, see docs/PLAN.md)", use, milestone)
		},
	}
}
