package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/parity"
)

// dqlNotCompared is why a Dynatrace panel query that could be compared in
// principle is unproven today.
const dqlNotCompared = "opsmk does not translate DQL yet, so there is no query on the open side to compare"

// dynatracePanels reports panel parity for a Dynatrace snapshot. It sends
// nothing: with no translation there is no pair of queries to run. What it
// can say is which panel queries parity will never be able to compare,
// because they read keys only a OneAgent or the platform produces. Those
// are limited; the rest are unproven. Nothing passes.
func dynatracePanels(snap ir.Snapshot, f panelsFlags, w parity.Window, out io.Writer) error {
	only := map[string]bool{}
	for _, id := range f.only {
		only[id] = true
	}
	rep := PanelsReport{SchemaVersion: ParitySchema, Window: w, Panels: []PanelReport{}}
	var statuses []parity.Check
	for _, a := range snap.Assets {
		if a.Kind != ir.KindDashboard || a.Grade == ir.GradeRetire || (len(only) > 0 && !only[a.Origin.ID]) {
			continue
		}
		var walk func([]ir.Panel)
		walk = func(ps []ir.Panel) {
			for _, p := range ps {
				walk(p.Panels)
				for _, q := range p.Queries {
					pr := PanelReport{Dashboard: a.Title, Panel: p.Title, Ref: q.Name, DQL: q.Query.Text}
					pr.Result.Status, pr.Result.Reason = dynatraceQueryParity(q.Query)
					statuses = append(statuses, parity.Check{Status: pr.Result.Status})
					rep.Panels = append(rep.Panels, pr)
				}
			}
		}
		walk(a.Panels)
	}
	if len(rep.Panels) == 0 {
		return errors.New("no panel queries in the snapshot")
	}
	rep.Status = parity.Overall(statuses)
	counts := map[parity.Status]int{}
	for _, p := range rep.Panels {
		counts[p.Result.Status]++
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Panel parity for Dynatrace: 0 pass, 0 fail, %d limited, %d unproven of %d panel queries. Nothing was queried.\n",
		counts[parity.StatusLimited], counts[parity.StatusUnproven], len(rep.Panels))
	for _, p := range rep.Panels {
		fmt.Fprintf(&b, "  %-9s %s / %s [%s]: %s\n", p.Result.Status, p.Dashboard, p.Panel, p.Ref, p.Result.Reason)
	}
	if _, err := io.WriteString(out, b.String()); err != nil {
		return err
	}
	if f.jsonOut != "" {
		data, err := json.MarshalIndent(rep, "", "  ")
		if err != nil {
			return err
		}
		return writeFile(f.jsonOut, append(data, '\n'))
	}
	return nil
}

// dynatraceQueryParity grades one query. A key under dt. or builtin: makes
// it limited whatever else it reads: that part can never be compared.
func dynatraceQueryParity(q ir.Query) (parity.Status, string) {
	var keys []string
	if q.Reads != nil {
		for _, m := range q.Reads.Metrics {
			keys = append(keys, m.Key)
		}
	}
	if limited := parity.OneAgentKeys(keys); len(limited) > 0 {
		return parity.StatusLimited, parity.LimitedReason(limited)
	}
	if q.Reads == nil || q.Reads.Assumed {
		return parity.StatusUnproven, dqlNotCompared + "; what the query reads is not fully known, so it may also read OneAgent keys"
	}
	return parity.StatusUnproven, dqlNotCompared
}
