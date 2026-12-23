package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/mapping"
	"github.com/opsmastery/migration-kit/internal/translate"
	"github.com/opsmastery/migration-kit/mappings"
)

// Output layout under --out.
const (
	rulesFile    = "prometheus/datadog-monitors.rules.yaml"
	lokiRules    = "loki/datadog-log-monitors.rules.yaml"
	reportJSON   = "report/fidelity.json"
	reportHTML   = "report/fidelity.html"
	reportMD     = "report/fidelity.md"
	unmappedJSON = "report/unmapped-metrics.json"
	// manifestFile lists the files the last run wrote, so the next run can
	// remove the ones it no longer produces (a dashboard retired by prune,
	// the rule file once no monitor is left).
	manifestFile = ".opsmk-generated.json"
)

type translateFlags struct {
	input      string
	out        string
	mappings   string
	noMappings bool
	strategy   string
	step       time.Duration
	sampleIntv time.Duration
	dashboards string
	force      bool
}

func translateCmd() *cobra.Command {
	var f translateFlags
	cmd := &cobra.Command{
		Use:   "translate",
		Short: "Translate a snapshot into open formats, grading every asset",
		Long: `Translate reads a snapshot written by "opsmk extract" and writes:

  <out>/` + rulesFile + `   Prometheus alerting rules
  <out>/` + lokiRules + `     Loki alerting rules for log monitors
  <out>/` + reportJSON + `                    fidelity report (JSON)
  <out>/` + reportHTML + `                    fidelity report (offline HTML)
  <out>/` + reportMD + `                      fidelity summary for a pull request
  <out>/` + unmappedJSON + `           metric names that need a mapping
  <out>/perses/<name>.json                 one Perses dashboard per dashboard
  <out>/grafana/<name>.json                the same dashboard for Grafana, with
                                           --dashboards grafana or both
  <out>/openslo/<name>.yaml                one OpenSLO v1 SLO per metric SLO and
                                           time window

Every monitor, dashboard and SLO is graded exact, approximate or manual, and every
non-exact grade carries a note. Monitors that cannot be translated safely get
no rule; they are listed at the top of the rule file and in the report. A
dashboard panel that cannot be translated becomes a text panel holding the
original queries and the reason; a dashboard is graded by its worst panel.
A metric SLO (good or bad events over total) becomes one OpenSLO file per
time window; monitor and time-slice SLOs are manual and get no file.

Metric names go through the mapping packs built into opsmk, or the packs in
--mappings. A mapped metric gets the pack's name, attribute values, label
renames, counter read and unit scaling (values stay in the vendor's unit);
what the writer cannot apply is listed as needs_transform.

This milestone translates Datadog monitors, dashboards and SLOs.
Notification routes in the snapshot are counted and skipped.

The output folder's .opsmk-generated.json records what translate wrote; commit
it. A re-run replaces and removes only those files: it refuses to replace a
file it did not record writing unless --force is given, and never writes
through a symlink.

The output is the same for the same snapshot, except the report's generation
time; set SOURCE_DATE_EPOCH to fix it.`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return translateRun(f, cmd.OutOrStdout())
		},
	}
	fl := cmd.Flags()
	fl.StringVarP(&f.input, "input", "i", "snapshot.json", "snapshot file written by opsmk extract")
	fl.StringVarP(&f.out, "out", "o", "opsmk-out", "directory to write the rules and reports to")
	fl.StringVar(&f.mappings, "mappings", "", "directory of mapping packs to use instead of the built-in ones")
	fl.BoolVar(&f.noMappings, "no-mappings", false, "use no mapping packs: every metric name is only sanitised")
	fl.StringVar(&f.strategy, "strategy", string(mapping.UnderscoreEscapingWithSuffixes),
		"the backend's OTLP translation strategy (otlp.translation_strategy): UnderscoreEscapingWithSuffixes, UnderscoreEscapingWithoutSuffixes, NoUTF8EscapingWithSuffixes or NoTranslation") //gitleaks:allow (strategy names in help text, not a key)
	fl.DurationVar(&f.step, "step", time.Minute, "PromQL subquery step and default range")
	fl.DurationVar(&f.sampleIntv, "sample-interval", time.Minute, "how often the backend receives each series (scrape or OTLP export interval); counter reads cover at least 4")
	fl.BoolVar(&f.force, "force", false, "replace files in the output folder that opsmk did not record writing")
	fl.StringVar(&f.dashboards, "dashboards", "", "dashboard format to write: perses, grafana or both (default perses, or the formats the output folder already holds)")
	cmd.MarkFlagsMutuallyExclusive("mappings", "no-mappings")
	return cmd
}

func translateRun(f translateFlags, stdout io.Writer) error {
	snap, err := readSnapshot(f.input)
	if err != nil {
		return err
	}
	set, source, err := loadMappings(f)
	if err != nil {
		return err
	}
	generatedAt, err := generationTime()
	if err != nil {
		return err
	}

	dashboards, kept, warn, err := dashboardFormat(f.dashboards, f.out)
	if err != nil {
		return err
	}
	if warn != "" {
		_, _ = fmt.Fprintf(stdout, "Warning: %s\n", warn)
	}
	if kept {
		_, _ = fmt.Fprintf(stdout, "Dashboards: %s, the format(s) %s already holds; pass --dashboards to change it.\n", dashboards, f.out)
	}
	out, err := translate.Run(snap, translate.Options{
		Mappings:       set,
		Strategy:       mapping.Strategy(f.strategy),
		Step:           f.step,
		SampleInterval: f.sampleIntv,
		Dashboards:     dashboards,
		GeneratedAt:    generatedAt,
		ToolVersion:    toolVersion(),
	})
	if err != nil {
		return err
	}

	var j, h, m bytes.Buffer
	if err := out.Report.WriteJSON(&j); err != nil {
		return err
	}
	if err := out.Report.WriteHTML(&h); err != nil {
		return err
	}
	if err := out.Report.WriteMarkdown(&m); err != nil {
		return err
	}
	unmapped, err := json.MarshalIndent(out.Unmapped, "", "  ")
	if err != nil {
		return err
	}
	files := []struct {
		path string
		data []byte
	}{
		{rulesFile, out.RuleFile},
		{reportJSON, j.Bytes()},
		{reportHTML, h.Bytes()},
		{reportMD, m.Bytes()},
		{unmappedJSON, append(unmapped, '\n')},
	}
	if len(out.RuleFile) == 0 {
		files = files[1:] // no metric monitors, no rule file
	}
	if len(out.LokiRuleFile) > 0 {
		files = append(files, struct {
			path string
			data []byte
		}{lokiRules, out.LokiRuleFile})
	}
	for _, s := range out.SLOs {
		files = append(files, struct {
			path string
			data []byte
		}{s.File, s.YAML})
	}
	for _, d := range out.Dashboards {
		for _, df := range []struct {
			path string
			data []byte
		}{{d.PersesFile, d.Perses}, {d.GrafanaFile, d.Grafana}} {
			if df.path != "" {
				files = append(files, df)
			}
		}
	}
	// Never replace a file opsmk did not write (by its manifest) without
	// --force: it may be hand-made. Never write through a symlink.
	if err := noSymlink(f.out, manifestFile); err != nil {
		return err
	}
	recorded, err := readManifest(f.out)
	if err != nil {
		return err
	}
	var foreign []string
	renames := map[string]string{} // new path -> recorded path, same file
	existed := map[string]bool{}   // a file not opsmk's was already there
	for _, file := range files {
		if err := noSymlink(f.out, file.path); err != nil {
			return err
		}
		if recorded[file.path] {
			continue
		}
		if old := renamedCase(f.out, recorded, file.path); old != "" {
			renames[file.path] = old
			continue
		}
		fi, err := os.Lstat(filepath.Join(f.out, filepath.FromSlash(file.path)))
		switch {
		case errors.Is(err, os.ErrNotExist):
		case err != nil:
			return err
		case !fi.Mode().IsRegular():
			return fmt.Errorf("%s is not a regular file", filepath.Join(f.out, file.path))
		default:
			existed[file.path] = true
			if !f.force {
				foreign = append(foreign, file.path)
			}
		}
	}
	if len(foreign) > 0 {
		shown, more := foreign, ""
		if len(shown) > 5 {
			shown, more = shown[:5], ", ..."
		}
		hint := ""
		if len(recorded) == 0 {
			hint = fmt.Sprintf(" It has no %s, which records the files opsmk wrote: if an older opsmk wrote this folder, or the file was not committed, check the files are opsmk's and pass --force once.", manifestFile)
		}
		return fmt.Errorf("%s holds %d file(s) that opsmk would replace but did not record writing (%s%s); move them, or pass --force to replace them.%s",
			f.out, len(foreign), strings.Join(shown, ", "), more, hint)
	}
	written := make([]string, 0, len(files))
	// On failure, record what this run renamed or wrote, with the earlier
	// entries, so the manifest matches the disk for the next run.
	fail := func(err error) error {
		for p := range recorded {
			written = append(written, p)
		}
		return errors.Join(err, writeManifest(f.out, written))
	}
	// A case-only rename on a case-insensitive filesystem: give the file
	// its new name, so the name on disk matches the manifest.
	for p, old := range renames {
		if err := os.Rename(filepath.Join(f.out, filepath.FromSlash(old)), filepath.Join(f.out, filepath.FromSlash(p))); err != nil {
			return fail(err)
		}
		written = append(written, p)
	}
	for _, file := range files {
		// Recorded before the write, as a failed write may leave it partly
		// written; but a file that was someone else's (replaced with
		// --force) becomes opsmk's only once written.
		_, renamed := renames[file.path]
		if !renamed && !existed[file.path] {
			written = append(written, file.path)
		}
		if err := writeFile(filepath.Join(f.out, filepath.FromSlash(file.path)), file.data); err != nil {
			return fail(err)
		}
		if existed[file.path] {
			written = append(written, file.path)
		}
	}
	removed, warnings, err := removeStale(f.out, written, len(out.RuleFile) == 0)
	for _, w := range warnings {
		_, _ = fmt.Fprintf(stdout, "Warning: %s\n", w)
	}
	if err != nil {
		return err
	}

	c := out.Report.Coverage
	var b strings.Builder
	kinds := map[ir.AssetKind]int{}
	for _, a := range out.Assets {
		if a.Grade != ir.GradeRetire {
			kinds[a.Kind]++
		}
	}
	fmt.Fprintf(&b, "Translated %d assets from %s (%d monitors, %d dashboards, %d SLOs): %d exact, %d approximate, %d manual (%.0f%% automatic).\n",
		c.Total, f.input, kinds[ir.KindMonitor], kinds[ir.KindDashboard], kinds[ir.KindSLO], c.Exact, c.Approximate, c.Manual, c.AutoShare*100)
	unknown, transform := 0, 0
	for _, u := range out.Unmapped {
		if u.Kind == "needs_transform" {
			transform++
		} else {
			unknown++
		}
	}
	fmt.Fprintf(&b, "Metric names: %d with no mapping, %d mapped but needing a query transform (mappings: %s).\n", unknown, transform, source)
	for _, s := range out.Skipped {
		fmt.Fprintf(&b, "Skipped %d %s asset(s): %s.\n", s.Count, s.Kind, s.Reason)
	}
	if len(removed) > 0 {
		fmt.Fprintf(&b, "Removed %d file(s) the previous run wrote and this one does not: %s.\n", len(removed), strings.Join(removed, ", "))
	}
	fmt.Fprintf(&b, "Wrote %s. Open %s to review.\n", f.out, filepath.Join(f.out, filepath.FromSlash(reportHTML)))
	_, err = io.WriteString(stdout, b.String())
	return err
}

func readSnapshot(path string) (ir.Snapshot, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return ir.Snapshot{}, fmt.Errorf("read snapshot: %w", err)
	}
	var snap ir.Snapshot
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&snap); err != nil {
		return ir.Snapshot{}, fmt.Errorf("read snapshot %s: %w", path, err)
	}
	return snap, nil
}

// loadMappings returns the pack set and a description of where it came from.
func loadMappings(f translateFlags) (*mapping.Set, string, error) {
	switch {
	case f.noMappings:
		return nil, "none", nil
	case f.mappings != "":
		set, err := mapping.Load(os.DirFS(f.mappings), ".")
		if err != nil {
			return nil, "", fmt.Errorf("load mappings from %s: %w", f.mappings, err)
		}
		return set, fmt.Sprintf("%s, %d entries", f.mappings, set.Len()), nil
	default:
		set, err := mapping.Load(mappings.FS, ".")
		if err != nil {
			return nil, "", fmt.Errorf("load built-in mappings: %w", err)
		}
		return set, fmt.Sprintf("built-in, %d entries", set.Len()), nil
	}
}

// generationTime honours SOURCE_DATE_EPOCH (reproducible-builds convention).
func generationTime() (time.Time, error) {
	v := os.Getenv("SOURCE_DATE_EPOCH")
	if v == "" {
		return time.Now().UTC().Truncate(time.Second), nil
	}
	secs, err := strconv.ParseInt(v, 10, 64)
	if err != nil {
		return time.Time{}, fmt.Errorf("SOURCE_DATE_EPOCH %q is not a number of seconds", v)
	}
	return time.Unix(secs, 0).UTC(), nil
}

func writeFile(path string, data []byte) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.WriteFile(path, data, 0o644); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	return nil
}

// dashboardFormat resolves --dashboards. The manifest records what opsmk
// wrote, so it decides: without the flag, a folder whose manifest lists
// Grafana dashboards keeps the formats it holds (upgrading opsmk does not
// delete them); otherwise Perses (ADR 0008). kept says the format came
// from the manifest. warn is set, on every run, while grafana/ holds JSON
// files the manifest does not record and Grafana is not being written:
// they may be hand-made, so they are left alone, only reported.
func dashboardFormat(flag, out string) (format string, kept bool, warn string, err error) {
	recorded, err := readManifest(out)
	if err != nil {
		return "", false, "", err
	}
	format = flag
	if format == "" {
		var hasPerses, hasGrafana bool
		for p := range recorded {
			hasPerses = hasPerses || strings.HasPrefix(p, "perses/")
			hasGrafana = hasGrafana || strings.HasPrefix(p, "grafana/")
		}
		switch {
		case hasGrafana && hasPerses:
			format, kept = translate.DashboardsBoth, true
		case hasGrafana:
			format, kept = translate.DashboardsGrafana, true
		default:
			format = translate.DashboardsPerses
		}
	}
	if format == translate.DashboardsPerses {
		n := 0
		for _, name := range jsonFiles(filepath.Join(out, "grafana")) {
			if !recorded["grafana/"+name] {
				n++
			}
		}
		if n > 0 {
			warn = fmt.Sprintf("%s holds %d Grafana dashboard file(s) that opsmk did not record writing; this run writes Perses only and leaves them as they are. Pass --dashboards grafana or both to translate into Grafana.", filepath.Join(out, "grafana"), n)
		}
	}
	return format, kept, warn, nil
}

// sameAsWritten says whether stale path p is, on disk, one of the files
// this run wrote under another letter case (a case-insensitive
// filesystem), so removing it would remove the new file.
func sameAsWritten(out, p string, written []string) bool {
	pi, err := os.Lstat(filepath.Join(out, filepath.FromSlash(p)))
	if err != nil {
		return false
	}
	for _, w := range written {
		if !strings.EqualFold(w, p) {
			continue
		}
		if wi, err := os.Lstat(filepath.Join(out, filepath.FromSlash(w))); err == nil && os.SameFile(pi, wi) {
			return true
		}
	}
	return false
}

// renamedCase returns the recorded path that rel renames by letter case
// only, on a case-insensitive filesystem (the two are the same file on
// disk), or "".
func renamedCase(out string, recorded map[string]bool, rel string) string {
	fi, err := os.Lstat(filepath.Join(out, filepath.FromSlash(rel)))
	if err != nil {
		return ""
	}
	for p := range recorded {
		if p == rel || !strings.EqualFold(p, rel) {
			continue
		}
		if pi, err := os.Lstat(filepath.Join(out, filepath.FromSlash(p))); err == nil && os.SameFile(fi, pi) {
			return p
		}
	}
	return ""
}

// noSymlink refuses a generated path (slash-separated, inside out) when it
// or any folder on the way to it inside out is a symlink, so translate
// never writes outside the output folder.
// isDashboardPath reports whether p is a generated dashboard file.
func isDashboardPath(p string) bool {
	return strings.HasPrefix(p, "grafana/") || strings.HasPrefix(p, "perses/")
}

// errSymlink marks a path that goes through a symlink.
var errSymlink = errors.New("is a symlink; translate does not write through symlinks")

func noSymlink(out, rel string) error {
	p := out
	for _, part := range strings.Split(rel, "/") {
		p = filepath.Join(p, part)
		fi, err := os.Lstat(p)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		if fi.Mode()&os.ModeSymlink != 0 {
			return fmt.Errorf("%s: %w", p, errSymlink)
		}
	}
	return nil
}

// readManifest returns the paths the previous run recorded writing (none
// when there is no manifest).
func readManifest(out string) (map[string]bool, error) {
	recorded := map[string]bool{}
	data, err := os.ReadFile(filepath.Join(out, manifestFile))
	if errors.Is(err, os.ErrNotExist) {
		return recorded, nil
	}
	if err != nil {
		return nil, err
	}
	var prev []string
	if err := json.Unmarshal(data, &prev); err != nil {
		return nil, fmt.Errorf("read %s: %w", filepath.Join(out, manifestFile), err)
	}
	for _, p := range prev {
		recorded[p] = true
	}
	return recorded, nil
}

// jsonFiles lists the .json files directly in dir (none if it is missing).
func jsonFiles(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var names []string
	for _, e := range entries {
		if !e.IsDir() && strings.HasSuffix(e.Name(), ".json") {
			names = append(names, e.Name())
		}
	}
	return names
}

// generatedDirs are the output folders translate writes into; a manifest
// entry outside them is never removed.
var generatedDirs = []string{"prometheus/", "grafana/", "perses/", "openslo/", "report/"}

// removeStale deletes the files the previous run's manifest lists that this
// run did not write, then records this run's files. Only files translate
// wrote itself are removed: a folder without a manifest (written by an
// older opsmk) keeps its files, except the fixed rule-file path when this
// run has no monitors.
func removeStale(out string, written []string, noRules bool) (removed, warnings []string, err error) {
	now := map[string]bool{}
	for _, p := range written {
		now[p] = true
	}
	var prev []string
	if data, err := os.ReadFile(filepath.Join(out, manifestFile)); err == nil {
		if err := json.Unmarshal(data, &prev); err != nil {
			return nil, nil, fmt.Errorf("read %s: %w", filepath.Join(out, manifestFile), err)
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	var errs []error
	// The manifest is written whatever happens below, so the files this
	// run wrote are recorded. A stale file that could not be removed stays
	// recorded, so a later run tries again.
	keep := append([]string(nil), written...)
	// Removal goes through os.Root, which never leaves out: a symlinked
	// folder cannot send it elsewhere, even if swapped in mid-run.
	root, rootErr := os.OpenRoot(out)
	if rootErr != nil {
		errs = append(errs, rootErr)
	} else {
		defer func() { _ = root.Close() }()
	}
	recorded := map[string]bool{}
	seen := map[string]bool{}
	dashLeft := false // a stale dashboard file is left and still recorded
	for _, p := range prev {
		recorded[p] = true
		if now[p] || seen[p] || !ownedPath(p) {
			continue
		}
		seen[p] = true
		if sameAsWritten(out, p, written) {
			continue // the same file under a new letter case
		}
		if rootErr != nil {
			keep = append(keep, p)
			dashLeft = dashLeft || isDashboardPath(p)
			continue
		}
		if err := noSymlink(out, p); err != nil {
			switch {
			case errors.Is(err, syscall.ENOTDIR):
				// A folder on its path is now a file: the file is gone.
			case errors.Is(err, errSymlink):
				// opsmk never works through a symlink, so a file reached
				// only through one is not its to manage: left in place,
				// warned about once and dropped from the manifest.
				warnings = append(warnings, fmt.Sprintf("left stale %s in place and stopped tracking it: it is under a symlink", p))
			default:
				errs = append(errs, fmt.Errorf("remove stale %s: %w", p, err))
				keep = append(keep, p)
				dashLeft = dashLeft || isDashboardPath(p)
			}
			continue
		}
		err := root.Remove(filepath.FromSlash(p))
		switch {
		case err == nil:
			removed = append(removed, p)
		case errors.Is(err, os.ErrNotExist), errors.Is(err, syscall.ENOTDIR):
		default:
			errs = append(errs, fmt.Errorf("remove stale %s: %w", p, err))
			keep = append(keep, p)
			dashLeft = dashLeft || isDashboardPath(p)
		}
	}
	// opsmk removes only files it recorded writing; say so when a rules
	// file it did not record outlives a run with no monitors.
	if noRules && !recorded[rulesFile] {
		if fi, err := os.Lstat(filepath.Join(out, filepath.FromSlash(rulesFile))); err == nil && fi.Mode().IsRegular() {
			warnings = append(warnings, fmt.Sprintf("left %s in place: this run has no monitors, but opsmk did not record writing it; remove it if its alerts are retired", rulesFile))
		}
	}
	sort.Strings(removed)
	if dashLeft {
		// Until the leftovers are gone, the manifest still lists them, and
		// a run without --dashboards would infer their format again.
		errs = append(errs, errors.New("stale dashboard files are left: fix the cause and rerun with the same --dashboards flag to finish removing them"))
	}
	errs = append(errs, writeManifest(out, keep))
	return removed, warnings, errors.Join(errs...)
}

// writeManifest records paths (sorted, without duplicates) as the files
// opsmk wrote into out.
func writeManifest(out string, paths []string) error {
	if err := noSymlink(out, manifestFile); err != nil {
		return err
	}
	seen := map[string]bool{}
	list := make([]string, 0, len(paths))
	for _, p := range paths {
		if !seen[p] {
			seen[p] = true
			list = append(list, p)
		}
	}
	sort.Strings(list)
	data, err := json.MarshalIndent(list, "", "  ")
	if err != nil {
		return err
	}
	return writeFile(filepath.Join(out, manifestFile), append(data, '\n'))
}

// ownedPath reports whether p is a clean relative path inside one of the
// folders translate writes.
func ownedPath(p string) bool {
	if p == "" || path.IsAbs(p) || path.Clean(p) != p || strings.HasPrefix(p, "../") || strings.Contains(p, "\\") {
		return false
	}
	for _, d := range generatedDirs {
		if strings.HasPrefix(p, d) {
			return true
		}
	}
	return false
}
