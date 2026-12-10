// Command ddseed fills a lab Datadog account with synthetic monitors,
// dashboards and SLOs, so opsmk can be tested against a real API with a
// realistic number of assets.
//
// It is a lab tool, deliberately separate from opsmk: opsmk is read-only
// against vendors, ddseed writes. It uses its own application key
// (DATADOG_SEED_APP_KEY) and never falls back to opsmk's read-only key.
//
//	go run ./lab/ddseed plan    --count 150                 # offline: what would be created
//	go run ./lab/ddseed apply   --count 150 --yes           # create what is missing
//	go run ./lab/ddseed status                              # count seeded assets
//	go run ./lab/ddseed destroy --yes                       # delete every seeded asset
//
// Safety:
//   - Every monitor's message is replaced, so seeded monitors notify no one.
//   - Every asset carries the marker opsmk-seed:v1 (a tag on monitors and
//     SLOs, a line in dashboard descriptions). destroy deletes only assets
//     with the marker.
//   - apply and destroy write only with --yes. apply is idempotent: assets
//     that already exist (by plan key) are skipped.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"sort"
	"time"

	"github.com/opsmastery/migration-kit/internal/source/datadog"
)

const usage = `ddseed: seed a lab Datadog account with synthetic assets.

Usage:
  ddseed plan    --count N [--estate DIR] [--mix 70,20,10] [--out plan.json]
  ddseed apply   --count N [--estate DIR] [--mix 70,20,10] --yes
  ddseed status
  ddseed destroy --yes

The first --count assets are the prototype estate in --estate (30 assets,
default testdata/datadog/estate; pass --estate "" to skip it), the rest are
generated, split by --mix (percent of monitors, dashboards, SLOs).

Credentials (environment): DATADOG_API_KEY, DATADOG_SEED_APP_KEY (an
application key with monitors, dashboards and SLOs read and write scopes),
and DD_SITE for sites other than datadoghq.com.
`

// maxCount guards against a typo creating thousands of assets.
const maxCount = 2000

func main() {
	os.Exit(mainCode())
}

func mainCode() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := run(ctx, os.Args[1:], os.Stdout, os.Getenv); err != nil {
		_, _ = fmt.Fprintln(os.Stderr, "ddseed:", err)
		return 1
	}
	return 0
}

func run(ctx context.Context, args []string, stdout io.Writer, getenv func(string) string) error {
	if len(args) == 0 || args[0] == "-h" || args[0] == "--help" || args[0] == "help" {
		_, _ = io.WriteString(stdout, usage)
		return nil
	}
	cmd, rest := args[0], args[1:]
	fs := flag.NewFlagSet(cmd, flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	count := fs.Int("count", 0, "number of assets")
	estate := fs.String("estate", "testdata/datadog/estate", "prototype estate folder, or empty to skip")
	mixFlag := fs.String("mix", "70,20,10", "percent of generated monitors,dashboards,slos")
	out := fs.String("out", "", "plan: write the full plan as JSON to this file")
	yes := fs.Bool("yes", false, "apply, destroy: actually write to Datadog")
	if err := fs.Parse(rest); err != nil {
		return fmt.Errorf("%s: %w\n\n%s", cmd, err, usage)
	}
	if fs.NArg() > 0 {
		return fmt.Errorf("%s: unexpected argument %q", cmd, fs.Arg(0))
	}

	switch cmd {
	case "plan", "apply":
		if *count < 1 || *count > maxCount {
			return fmt.Errorf("--count must be between 1 and %d", maxCount)
		}
		mix, err := ParseMix(*mixFlag)
		if err != nil {
			return err
		}
		p, err := BuildPlan(*count, *estate, mix)
		if err != nil {
			return err
		}
		printPlan(stdout, p)
		if cmd == "plan" {
			if *out != "" {
				data, err := json.MarshalIndent(p, "", "  ")
				if err != nil {
					return err
				}
				if err := os.WriteFile(*out, append(data, '\n'), 0o644); err != nil {
					return err
				}
				_, _ = fmt.Fprintf(stdout, "Wrote the full plan to %s.\n", *out)
			}
			return nil
		}
		if !*yes {
			return errors.New("apply writes to your Datadog account: rerun with --yes")
		}
		c, err := newClient(getenv)
		if err != nil {
			return err
		}
		last := time.Now()
		res, err := c.Apply(ctx, p, func(done, total int) {
			if done == total || time.Since(last) > 5*time.Second {
				_, _ = fmt.Fprintf(stdout, "  %d/%d\n", done, total)
				last = time.Now()
			}
		})
		printResult(stdout, "apply", res)
		if err != nil {
			return err
		}
		if len(res.Failed) > 0 {
			return fmt.Errorf("%d asset(s) failed", len(res.Failed))
		}
		return nil

	case "status":
		c, err := newClient(getenv)
		if err != nil {
			return err
		}
		existing, err := c.Existing(ctx)
		if err != nil {
			return err
		}
		counts := map[Kind]int{}
		for _, s := range existing {
			counts[s.Kind]++
		}
		_, _ = fmt.Fprintf(stdout, "Seeded assets in the account: %d monitors, %d dashboards, %d SLOs (%d in all).\n",
			counts[KindMonitor], counts[KindDashboard], counts[KindSLO], len(existing))
		return nil

	case "destroy":
		if !*yes {
			return errors.New("destroy deletes every asset tagged " + Marker + ": rerun with --yes")
		}
		c, err := newClient(getenv)
		if err != nil {
			return err
		}
		res, err := c.Destroy(ctx)
		printResult(stdout, "destroy", res)
		if err != nil {
			return err
		}
		if len(res.Failed) > 0 {
			return fmt.Errorf("%d asset(s) could not be deleted", len(res.Failed))
		}
		return nil
	}
	return fmt.Errorf("unknown command %q\n\n%s", cmd, usage)
}

func newClient(getenv func(string) string) (*Client, error) {
	apiKey, appKey := getenv("DATADOG_API_KEY"), getenv("DATADOG_SEED_APP_KEY")
	if apiKey == "" || appKey == "" {
		return nil, errors.New("DATADOG_API_KEY and DATADOG_SEED_APP_KEY are required (the seeder never uses DATADOG_APP_KEY, which is opsmk's read-only key)")
	}
	// The same site check and redirect rule as opsmk's reader: this key
	// can write, so it must never reach another host.
	base, err := datadog.BaseURL(getenv("DD_SITE"))
	if err != nil {
		return nil, err
	}
	return &Client{
		BaseURL: base,
		APIKey:  apiKey,
		AppKey:  appKey,
		HTTP:    &http.Client{Timeout: 60 * time.Second, CheckRedirect: datadog.NoRedirect},
	}, nil
}

func printPlan(w io.Writer, p Plan) {
	c := p.Counts()
	_, _ = fmt.Fprintf(w, "Plan: %d assets: %d monitors, %d dashboards, %d SLOs.\n",
		len(p.Items), c[KindMonitor], c[KindDashboard], c[KindSLO])
	for _, s := range p.Skipped {
		_, _ = fmt.Fprintf(w, "  skipped %s: %s\n", s.Key, s.Reason)
	}
}

func printResult(w io.Writer, op string, r Result) {
	switch op {
	case "apply":
		_, _ = fmt.Fprintf(w, "Created %d, already present %d, failed %d.\n", r.Created, r.Existing, len(r.Failed))
	case "destroy":
		_, _ = fmt.Fprintf(w, "Deleted %d, failed %d.\n", r.Deleted, len(r.Failed))
	}
	sort.Slice(r.Failed, func(i, j int) bool { return r.Failed[i].Key < r.Failed[j].Key })
	for _, f := range r.Failed {
		_, _ = fmt.Fprintf(w, "  %s: %s\n", f.Key, f.Err)
	}
}
