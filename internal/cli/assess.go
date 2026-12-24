package cli

import (
	"fmt"
	"io"
	"os"
	"time"

	"github.com/spf13/cobra"

	"github.com/opsmastery/migration-kit/internal/assess"
	"github.com/opsmastery/migration-kit/internal/mapping"
	"github.com/opsmastery/migration-kit/internal/prune"
	"github.com/opsmastery/migration-kit/internal/translate"
)

type assessFlags struct {
	translateFlags
	usage  string
	idle   int
	now    string
	format string
	effort assess.EffortModel
}

func assessCmd() *cobra.Command {
	f := assessFlags{effort: assess.DefaultEffort}
	cmd := &cobra.Command{
		Use:   "assess",
		Short: "Print estate size, translatable share, retire candidates and an effort estimate",
		Long: `Assess reads a snapshot written by "opsmk extract" and sizes the migration:
assets by kind and grade, dashboard panels by grade, the share that translates
automatically, assets to retire instead of migrating, and an effort estimate.

Grades come from the same translation "opsmk translate" runs, done in memory;
nothing is written. Retirement needs usage evidence (--usage): a CSV with
"asset_id,last_used" or "kind,id,last_used[,source]" columns. Without it,
nothing is proposed for retirement.

On a Dynatrace snapshot nothing is translated: opsmk does not translate DQL
yet. Assess counts the grades in the snapshot (all manual), counts ready-made
documents apart, names what the reader never reads, and lists the assets
whose parity is limited because they read keys a OneAgent produces.

The effort estimate is hours per item times the count, using the model printed
with it. The defaults are a starting point, not a measurement; set your own
with the --effort-* flags.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return assessRun(f, cmd.OutOrStdout())
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&f.input, "input", "i", "snapshot.json", "snapshot file written by opsmk extract")
	fl.StringVar(&f.mappings, "mappings", "", "directory of mapping packs to use instead of the built-in ones")
	fl.BoolVar(&f.noMappings, "no-mappings", false, "use no mapping packs")
	fl.StringVar(&f.strategy, "strategy", string(mapping.UnderscoreEscapingWithSuffixes), "the backend's OTLP translation strategy")
	fl.DurationVar(&f.step, "step", time.Minute, "PromQL subquery step and default range")
	fl.DurationVar(&f.sampleIntv, "sample-interval", time.Minute, "how often the backend receives each series (scrape or OTLP export interval); counter reads cover at least 4")
	fl.StringVar(&f.usage, "usage", "", "usage CSV for retirement (asset_id,last_used or kind,id,last_used)")
	fl.IntVar(&f.idle, "idle-days", 90, "retire assets unused for more than this many days")
	fl.StringVar(&f.now, "now", "", "reference date for idleness, YYYY-MM-DD (default: SOURCE_DATE_EPOCH or today)")
	fl.StringVar(&f.format, "format", "text", "output format: text or json")
	fl.Float64Var(&f.effort.ReviewApproximateMonitor, "effort-review-monitor", f.effort.ReviewApproximateMonitor, "hours to review an approximate monitor")
	fl.Float64Var(&f.effort.ReviewApproximatePanel, "effort-review-panel", f.effort.ReviewApproximatePanel, "hours to review an approximate panel")
	fl.Float64Var(&f.effort.RebuildManualMonitor, "effort-rebuild-monitor", f.effort.RebuildManualMonitor, "hours to rebuild a manual monitor")
	fl.Float64Var(&f.effort.RebuildManualPanel, "effort-rebuild-panel", f.effort.RebuildManualPanel, "hours to rebuild a manual panel")
	fl.Float64Var(&f.effort.ReviewApproximateSLO, "effort-review-slo", f.effort.ReviewApproximateSLO, "hours to review an approximate SLO")
	fl.Float64Var(&f.effort.RebuildSLO, "effort-rebuild-slo", f.effort.RebuildSLO, "hours to rebuild a manual SLO")
	fl.Float64Var(&f.effort.SignOffRetire, "effort-retire", f.effort.SignOffRetire, "hours to sign off a retirement")
	cmd.MarkFlagsMutuallyExclusive("mappings", "no-mappings")
	return cmd
}

func assessRun(f assessFlags, stdout io.Writer) error {
	if f.format != "text" && f.format != "json" {
		return fmt.Errorf("--format must be text or json, not %q", f.format)
	}
	if f.idle < 1 {
		return fmt.Errorf("--idle-days must be at least 1")
	}
	snap, err := readSnapshot(f.input)
	if err != nil {
		return err
	}
	set, _, err := loadMappings(f.translateFlags)
	if err != nil {
		return err
	}
	opts := assess.Options{
		Translate: translate.Options{Mappings: set, Strategy: mapping.Strategy(f.strategy), Step: f.step, SampleInterval: f.sampleIntv},
		Idle:      time.Duration(f.idle) * 24 * time.Hour,
		Effort:    &f.effort,
	}
	if f.usage != "" {
		file, err := os.Open(f.usage)
		if err != nil {
			return fmt.Errorf("read usage: %w", err)
		}
		defer func() { _ = file.Close() }()
		if opts.Usage, err = prune.ReadUsage(file, snap.Vendor); err != nil {
			return fmt.Errorf("read usage %s: %w", f.usage, err)
		}
		if f.now != "" {
			if opts.Now, err = time.Parse("2006-01-02", f.now); err != nil {
				return fmt.Errorf("--now: %w", err)
			}
		} else if opts.Now, err = generationTime(); err != nil {
			return err
		}
	}
	a, err := assess.Run(snap, opts)
	if err != nil {
		return err
	}
	if f.format == "json" {
		return a.WriteJSON(stdout)
	}
	return a.WriteText(stdout)
}
