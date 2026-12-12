// Package cli wires the opsmk commands. Commands are thin: they parse flags
// and call the packages under internal/.
package cli

import (
	"fmt"
	"os"
	"runtime/debug"
	"strings"

	"github.com/spf13/cobra"
)

// version is set at build time: -ldflags "-X .../internal/cli.version=0.1.0".
// It must stay a plain string constant: -X does not apply to a variable
// whose initializer is an expression. Read it through toolVersion.
var version = "dev"

// toolVersion is version, or for a build without -X (go install
// module@v0.1.0) the module version Go records in the binary, so the CLI
// and its reports never say "dev" for a released version.
func toolVersion() string { return moduleVersion(version, debug.ReadBuildInfo) }

// moduleVersion returns set unless it is the "dev" default, else the main
// module's version from the build info, without its "v" (as goreleaser
// writes it), else "dev". A local build records "(devel)", which is "dev".
func moduleVersion(set string, info func() (*debug.BuildInfo, bool)) string {
	if set != "dev" {
		return set
	}
	if bi, ok := info(); ok && bi.Main.Version != "" && bi.Main.Version != "(devel)" {
		return strings.TrimPrefix(bi.Main.Version, "v")
	}
	return set
}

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
		Version:       toolVersion(),
	}
	root.AddCommand(
		extractCmd(),
		translateCmd(),
		assessCmd(),
		pruneCmd(),
		parityCmd(),
		collectorConfigCmd(),
		checkCmd(),
		stub("mcp", "Run the read-only MCP server", "M5"),
		stub("serve", "Run as a long-lived agent", "M7"),
	)
	return root
}

func parityCmd() *cobra.Command {
	p := &cobra.Command{
		Use:   "parity",
		Short: "Prove migrated assets behave like the originals",
	}
	p.AddCommand(
		parityIngestCmd(),
		parityAlertsCmd(),
		parityPanelsCmd(),
		stub("slo", "Compare error-budget consumption", "M5"),
	)
	return p
}

// stub registers a command that is planned but not built yet.
// stub is a planned command. It is hidden from help, so the command list
// shows only what works, and says so when run.
func stub(use, short, milestone string) *cobra.Command {
	return &cobra.Command{
		Use:    use,
		Short:  short,
		Hidden: true,
		RunE: func(*cobra.Command, []string) error {
			return fmt.Errorf("%s is not implemented yet (planned for %s, see docs/PLAN.md)", use, milestone)
		},
	}
}
