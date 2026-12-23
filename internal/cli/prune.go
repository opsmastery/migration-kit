package cli

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/opsmastery/migration-kit/internal/prune"
)

type pruneFlags struct {
	input, usage, out, now string
	idle                   int
}

func pruneCmd() *cobra.Command {
	var f pruneFlags
	cmd := &cobra.Command{
		Use:   "prune",
		Short: "Mark assets for retirement from usage evidence",
		Long: `Prune reads a snapshot and a usage export and writes a new snapshot in which
every asset unused for longer than --idle-days is graded retire, with a note
giving the evidence. An asset that another kept asset uses (a monitor behind
an SLO, a composite monitor or a dashboard widget) is kept, with a note. "opsmk translate" then reports retired assets for sign-off
and does not translate them.

The usage export is a CSV with "asset_id,last_used" or "kind,id,last_used[,source]"
columns (an audit-trail export). An asset with no row is never retired: no
evidence, no retirement. An empty last_used means no use was seen.

For Datadog, "tvt usage --source datadog" (Telemetry Value Tracker) writes this
file: monitor state changes, and dashboard and SLO views from Audit Trail.
"tvt usage --source dynatrace" writes it for Dynatrace Dashboards, from views
in the query log. Its rows match a snapshot from "opsmk extract --source
dynatrace". A usage file from another vendor than the snapshot's is refused.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return pruneRun(f, cmd.OutOrStdout())
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&f.input, "input", "i", "snapshot.json", "snapshot file written by opsmk extract")
	fl.StringVar(&f.usage, "usage", "", "usage CSV")
	fl.StringVarP(&f.out, "out", "o", "snapshot.pruned.json", "where to write the marked snapshot")
	fl.IntVar(&f.idle, "idle-days", 90, "retire assets unused for more than this many days")
	fl.StringVar(&f.now, "now", "", "reference date, YYYY-MM-DD (default: SOURCE_DATE_EPOCH or today)")
	_ = cmd.MarkFlagRequired("usage")
	return cmd
}

func pruneRun(f pruneFlags, out io.Writer) error {
	if f.idle < 1 {
		return fmt.Errorf("--idle-days must be at least 1")
	}
	snap, err := readSnapshot(f.input)
	if err != nil {
		return err
	}
	file, err := os.Open(f.usage)
	if err != nil {
		return fmt.Errorf("read usage: %w", err)
	}
	defer func() { _ = file.Close() }()
	u, err := prune.ReadUsage(file, snap.Vendor)
	if err != nil {
		return fmt.Errorf("read usage %s: %w", f.usage, err)
	}
	now, err := generationTime()
	if err != nil {
		return err
	}
	if f.now != "" {
		if now, err = time.Parse("2006-01-02", f.now); err != nil {
			return fmt.Errorf("--now: %w", err)
		}
	}
	cands := prune.Candidates(snap.Assets, u, now, time.Duration(f.idle)*24*time.Hour)
	cands, kept := prune.KeepDependencies(snap.Assets, cands)
	snap.Assets = prune.Mark(snap.Assets, cands, kept)
	if err := snap.Validate(); err != nil {
		return err
	}
	data, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		return err
	}
	if err := writeFile(f.out, append(data, '\n')); err != nil {
		return err
	}
	evidence := 0
	for _, a := range snap.Assets {
		if _, ok := u[a.ID]; ok {
			evidence++
		}
	}
	var b strings.Builder
	if !snap.DependenciesRecorded {
		fmt.Fprintf(&b, "Warning: %s does not record which assets use which (it was extracted by an older opsmk).\nA monitor that a kept SLO, composite monitor or dashboard uses can be proposed for retirement.\nExtract again to have prune keep them.\n", f.input)
	}
	fmt.Fprintf(&b, "Usage evidence for %d of %d assets. %d proposed for retirement (unused for more than %d days):\n", evidence, len(snap.Assets), len(cands), f.idle)
	byID := map[string]string{}
	for _, a := range snap.Assets {
		byID[a.ID] = a.Title
	}
	for _, c := range cands {
		fmt.Fprintf(&b, "  - %s %q: %s\n", c.AssetID, byID[c.AssetID], c.Reason)
	}
	if len(kept) > 0 {
		fmt.Fprintf(&b, "%d kept because an asset that stays uses them:\n", len(kept))
		for _, k := range kept {
			fmt.Fprintf(&b, "  - %s %q: used by %s\n", k.AssetID, byID[k.AssetID], k.By)
		}
	}
	fmt.Fprintf(&b, "Wrote %s. Translate it to report the retirements for sign-off.\n", f.out)
	_, err = io.WriteString(out, b.String())
	return err
}
