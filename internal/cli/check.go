package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/spf13/cobra"

	"github.com/opsmastery/migration-kit/internal/gitops"
)

func checkCmd() *cobra.Command {
	var (
		p      gitops.Policy
		format string
	)
	cmd := &cobra.Command{
		Use:   "check [dir]",
		Short: "Offline CI check of a migration repo (manifest, grades, parity evidence)",
		Long: `Check reads a migration repo (the folder opsmk translate writes, committed,
plus the parity results under parity/) and fails when it is inconsistent. It
reads files only and needs no network or credentials, so it suits CI.

It checks that:
  - report/fidelity.json parses, every non-exact asset has a note, and the
    coverage totals match the rows;
  - every rule file parses, every alert's opsmk_grade label matches the report,
    and every translated monitor has a rule;
  - every dashboard file the report lists exists and is a Perses or Grafana
    dashboard;
  - parity results (opsmk parity ... --json) under parity/ have no failures,
    and an ingest (step 0) pass exists before alert or panel results count.

--require-parity makes missing alert evidence an error: every translated alert
needs a parity result, and an unproven one needs a promtool test in parity/.`,
		Args: cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			dir := "."
			if len(args) == 1 {
				dir = args[0]
			}
			return checkRun(dir, p, format, cmd.OutOrStdout())
		},
	}
	fl := cmd.Flags()
	fl.BoolVar(&p.RequireParity, "require-parity", false, "every translated alert needs parity evidence")
	fl.Float64Var(&p.MinAuto, "min-auto", 0, "minimum share of assets translated automatically (0 to 1)")
	fl.IntVar(&p.MaxManual, "max-manual", -1, "maximum number of assets that need manual work (-1: no limit)")
	fl.StringVar(&format, "format", "text", "output format: text or json")
	return cmd
}

func checkRun(dir string, p gitops.Policy, format string, out io.Writer) error {
	if p.MinAuto < 0 || p.MinAuto > 1 {
		return errors.New("--min-auto must be between 0 and 1")
	}
	res, err := gitops.Check(dir, p)
	if err != nil {
		return err
	}
	switch format {
	case "json":
		data, err := json.MarshalIndent(res, "", "  ")
		if err != nil {
			return err
		}
		if _, err := out.Write(append(data, '\n')); err != nil {
			return err
		}
	case "text":
		var b strings.Builder
		errs, warns := 0, 0
		for _, f := range res.Findings {
			if f.Severity == gitops.SevError {
				errs++
			} else {
				warns++
			}
			fmt.Fprintf(&b, "%-7s %s: %s\n", f.Severity, f.Path, f.Message)
		}
		verdict := "OK"
		if !res.OK {
			verdict = "FAIL"
		}
		fmt.Fprintf(&b, "opsmk check %s: %s (%d assets, %d rules, %d dashboard files, %d SLO files, %d parity results; %d errors, %d warnings)\n",
			dir, verdict, res.Assets, res.Rules, res.Dashboards, res.SLOs, res.ParityFiles, errs, warns)
		if _, err := io.WriteString(out, b.String()); err != nil {
			return err
		}
	default:
		return fmt.Errorf("--format %q: want text or json", format)
	}
	if !res.OK {
		return errors.New("check failed")
	}
	return nil
}
