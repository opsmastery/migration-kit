package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
)

var corpusSnapshot = filepath.Join("..", "..", "testdata", "datadog", "snapshot.json")

func runTranslate(t *testing.T, args ...string) (string, string, error) {
	t.Helper()
	out := t.TempDir()
	root := NewRoot()
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetArgs(append([]string{"translate", "-i", corpusSnapshot, "-o", out}, args...))
	err := root.Execute()
	return out, stdout.String(), err
}

func TestTranslateWritesEveryOutput(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1765281600")
	out, stdout, err := runTranslate(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{rulesFile, reportJSON, reportHTML, reportMD, unmappedJSON} {
		info, err := os.Stat(filepath.Join(out, filepath.FromSlash(f)))
		if err != nil || info.Size() == 0 {
			t.Errorf("%s: %v", f, err)
		}
	}
	for _, want := range []string{"Translated 240 assets", "mappings: built-in"} {
		if !strings.Contains(stdout, want) {
			t.Errorf("summary lacks %q:\n%s", want, stdout)
		}
	}
	report, _ := os.ReadFile(filepath.Join(out, filepath.FromSlash(reportJSON)))
	if !strings.Contains(string(report), `"generatedAt": "2025-12-09T12:00:00Z"`) {
		t.Error("SOURCE_DATE_EPOCH was not used for the generation time")
	}
}

// Two runs with SOURCE_DATE_EPOCH set give identical files.
func TestTranslateIsReproducible(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1765281600")
	a, _, err := runTranslate(t)
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := runTranslate(t)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{rulesFile, reportJSON, reportHTML, reportMD, unmappedJSON} {
		x, _ := os.ReadFile(filepath.Join(a, filepath.FromSlash(f)))
		y, _ := os.ReadFile(filepath.Join(b, filepath.FromSlash(f)))
		if !bytes.Equal(x, y) {
			t.Errorf("%s differs between runs", f)
		}
	}
}

func TestTranslateMappingFlags(t *testing.T) {
	_, stdout, err := runTranslate(t, "--no-mappings")
	if err != nil || !strings.Contains(stdout, "mappings: none") {
		t.Errorf("--no-mappings: err %v, summary %s", err, stdout)
	}
	_, stdout, err = runTranslate(t, "--mappings", filepath.Join("..", "..", "mappings"))
	if err != nil || !strings.Contains(stdout, "entries") {
		t.Errorf("--mappings: err %v, summary %s", err, stdout)
	}
	if _, _, err := runTranslate(t, "--mappings", "x", "--no-mappings"); err == nil {
		t.Error("--mappings with --no-mappings must fail")
	}
	if _, _, err := runTranslate(t, "--strategy", "Nope"); err == nil {
		t.Error("an unknown strategy must fail")
	}
}

func TestTranslateBadInput(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "bad.json")
	_ = os.WriteFile(bad, []byte(`{"schemaVersion": "opsmk.dev/ir/v1alpha1", "vendor": "datadog", "surprise": 1}`), 0o644)
	for name, args := range map[string][]string{
		"missing file":  {"translate", "-i", filepath.Join(dir, "nope.json"), "-o", dir},
		"unknown field": {"translate", "-i", bad, "-o", dir},
	} {
		t.Run(name, func(t *testing.T) {
			root := NewRoot()
			root.SetOut(&bytes.Buffer{})
			root.SetArgs(args)
			if err := root.Execute(); err == nil {
				t.Error("expected an error")
			}
		})
	}
	t.Setenv("SOURCE_DATE_EPOCH", "soon")
	if _, _, err := runTranslate(t); err == nil {
		t.Error("a bad SOURCE_DATE_EPOCH must fail")
	}
}

// Retranslating after prune removes the files of retired assets from the
// same output folder: the retired dashboard's JSON and, once no monitor is
// left, the rule file. Files translate did not write stay.
func TestTranslateRemovesRetiredOutputs(t *testing.T) {
	t.Setenv("SOURCE_DATE_EPOCH", "1765281600")
	mons, err := readSnapshot(corpusSnapshot)
	if err != nil {
		t.Fatal(err)
	}
	dash, err := readSnapshot(filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	snap := mons
	snap.Assets = append(append([]ir.Asset(nil), mons.Assets...), dash.Assets...)
	dir := t.TempDir()
	in := filepath.Join(dir, "snap.json")
	out := filepath.Join(dir, "out")
	write := func(s ir.Snapshot) {
		data, err := json.Marshal(s)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(in, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func() string {
		root := NewRoot()
		var stdout bytes.Buffer
		root.SetOut(&stdout)
		root.SetArgs([]string{"translate", "-i", in, "-o", out, "--dashboards", "both"})
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return stdout.String()
	}
	write(snap)
	run()
	perses, _ := filepath.Glob(filepath.Join(out, "perses", "*.json"))
	grafana, _ := filepath.Glob(filepath.Join(out, "grafana", "*.json"))
	if len(perses) < 2 || len(perses) != len(grafana) {
		t.Fatalf("first run: %d perses, %d grafana files", len(perses), len(grafana))
	}
	keep := filepath.Join(out, "perses", "hand-made.json")
	if err := os.WriteFile(keep, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}

	// Retire every monitor and the first dashboard, as prune would.
	retiredDash := ""
	for i := range snap.Assets {
		a := &snap.Assets[i]
		if a.Kind == ir.KindMonitor || (a.Kind == ir.KindDashboard && retiredDash == "") {
			if a.Kind == ir.KindDashboard {
				retiredDash = a.ID
			}
			a.Grade = ir.GradeRetire
		}
	}
	write(snap)
	stdout := run()
	if _, err := os.Stat(filepath.Join(out, filepath.FromSlash(rulesFile))); !os.IsNotExist(err) {
		t.Errorf("rule file still there after every monitor was retired: %v", err)
	}
	after, _ := filepath.Glob(filepath.Join(out, "perses", "*.json"))
	if len(after) != len(perses) { // one fewer generated, plus hand-made.json
		t.Errorf("perses files: %d before, %d after (want one removed, hand-made kept)", len(perses), len(after))
	}
	if _, err := os.Stat(keep); err != nil {
		t.Errorf("a file translate did not write was removed: %v", err)
	}
	if g, _ := filepath.Glob(filepath.Join(out, "grafana", "*.json")); len(g) != len(grafana)-1 {
		t.Errorf("grafana files: %d before, %d after", len(grafana), len(g))
	}
	if !strings.Contains(stdout, "Removed 3 file(s)") {
		t.Errorf("summary does not report the removals (retired %s):\n%s", retiredDash, stdout)
	}
}

// The default writes Perses only. A folder an earlier run filled with
// Grafana dashboards keeps its formats unless --dashboards says otherwise,
// so upgrading does not delete them; an explicit format removes the other.
func TestTranslateDashboardsFlag(t *testing.T) {
	in := filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json")
	run := func(out string, args ...string) string {
		root := NewRoot()
		var stdout bytes.Buffer
		root.SetOut(&stdout)
		root.SetErr(&bytes.Buffer{})
		root.SetArgs(append([]string{"translate", "-i", in, "-o", out}, args...))
		if err := root.Execute(); err != nil {
			t.Fatal(err)
		}
		return stdout.String()
	}
	count := func(out, dir string) int { return len(jsonFiles(filepath.Join(out, dir))) }

	fresh := t.TempDir()
	run(fresh)
	if count(fresh, "perses") == 0 || count(fresh, "grafana") != 0 {
		t.Errorf("default: %d perses, %d grafana", count(fresh, "perses"), count(fresh, "grafana"))
	}

	both := t.TempDir()
	run(both, "--dashboards", "both")
	n := count(both, "perses")
	if n == 0 || count(both, "grafana") != n {
		t.Fatalf("both: %d perses, %d grafana", n, count(both, "grafana"))
	}
	if msg := run(both); !strings.Contains(msg, "Dashboards: both") || count(both, "grafana") != n {
		t.Errorf("default after both: %d grafana files, output %q", count(both, "grafana"), msg)
	}
	run(both, "--dashboards", "perses")
	if count(both, "perses") != n || count(both, "grafana") != 0 {
		t.Errorf("perses after both: %d perses, %d grafana", count(both, "perses"), count(both, "grafana"))
	}

	grafanaOnly := t.TempDir()
	run(grafanaOnly, "--dashboards", "grafana")
	run(grafanaOnly)
	if count(grafanaOnly, "perses") != 0 || count(grafanaOnly, "grafana") == 0 {
		t.Errorf("default after grafana: %d perses, %d grafana", count(grafanaOnly, "perses"), count(grafanaOnly, "grafana"))
	}

	// Without a manifest, Grafana files (perhaps hand-made) are reported and
	// left alone; the default stays Perses. A path with glob characters
	// still finds them.
	noManifest := filepath.Join(t.TempDir(), "dash[prod]")
	if err := os.MkdirAll(filepath.Join(noManifest, "grafana"), 0o755); err != nil {
		t.Fatal(err)
	}
	handMade := filepath.Join(noManifest, "grafana", "latency.json")
	if err := os.WriteFile(handMade, []byte(`{"hand":"made"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	msg := run(noManifest)
	if !strings.Contains(msg, "Warning:") || !strings.Contains(msg, "1 Grafana dashboard file") || count(noManifest, "grafana") != 1 || count(noManifest, "perses") == 0 {
		t.Errorf("no manifest: %d grafana, %d perses files, output %q", count(noManifest, "grafana"), count(noManifest, "perses"), msg)
	}
	if data, _ := os.ReadFile(handMade); string(data) != `{"hand":"made"}` {
		t.Errorf("hand-made Grafana file changed: %s", data)
	}
	// The run wrote a manifest; the unrecorded file is still reported.
	if msg := run(noManifest); !strings.Contains(msg, "Warning:") {
		t.Errorf("second run: no warning about the unrecorded Grafana file: %q", msg)
	}

	// A hand-made file at a generated path is never replaced without --force.
	names := jsonFiles(filepath.Join(grafanaOnly, "grafana"))
	clash := filepath.Join(t.TempDir(), "clash")
	if err := os.MkdirAll(filepath.Join(clash, "grafana"), 0o755); err != nil {
		t.Fatal(err)
	}
	mine := filepath.Join(clash, "grafana", names[0])
	if err := os.WriteFile(mine, []byte(`{"mine":true}`), 0o644); err != nil {
		t.Fatal(err)
	}
	root := NewRoot()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"translate", "-i", in, "-o", clash, "--dashboards", "grafana"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "--force") {
		t.Errorf("replacing a hand-made file: err = %v", err)
	}
	if data, _ := os.ReadFile(mine); string(data) != `{"mine":true}` {
		t.Errorf("hand-made file changed without --force: %s", data)
	}
	run(clash, "--dashboards", "grafana", "--force")
	if data, _ := os.ReadFile(mine); string(data) == `{"mine":true}` {
		t.Error("--force did not replace the file")
	}

	// Translate never writes through a symlink, even with --force, at the
	// file or at a folder on the way.
	link := t.TempDir()
	if err := os.MkdirAll(filepath.Join(link, "grafana"), 0o755); err != nil {
		t.Fatal(err)
	}
	target := filepath.Join(t.TempDir(), "elsewhere.json")
	if err := os.Symlink(target, filepath.Join(link, "grafana", names[0])); err != nil {
		t.Fatal(err)
	}
	root = NewRoot()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"translate", "-i", in, "-o", link, "--dashboards", "grafana", "--force"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("wrote through a symlink: err = %v", err)
	}
	if _, err := os.Stat(target); err == nil {
		t.Error("symlink target was created")
	}
	linkDir := t.TempDir()
	elsewhere := t.TempDir()
	if err := os.Symlink(elsewhere, filepath.Join(linkDir, "perses")); err != nil {
		t.Fatal(err)
	}
	root = NewRoot()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"translate", "-i", in, "-o", linkDir})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("wrote through a symlinked folder: err = %v", err)
	}
	if got := jsonFiles(elsewhere); len(got) != 0 {
		t.Errorf("wrote %d files outside the output folder", len(got))
	}

	root = NewRoot()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"translate", "-i", in, "-o", t.TempDir(), "--dashboards", "pdf"})
	if err := root.Execute(); err == nil {
		t.Error("--dashboards pdf was accepted")
	}
}

// On a case-insensitive filesystem, a dashboard whose file name changes
// only in letter case is still opsmk's, and the stale entry does not
// remove the new file. On a case-sensitive one the files differ, so
// nothing special happens.
func TestTranslateCaseRename(t *testing.T) {
	out := t.TempDir()
	probe := filepath.Join(out, "Probe")
	if err := os.WriteFile(probe, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	_, err := os.Stat(filepath.Join(out, "probe"))
	_ = os.Remove(probe)
	if err != nil {
		t.Skip("case-sensitive filesystem")
	}
	in := filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json")
	run := func() error {
		root := NewRoot()
		root.SetOut(&bytes.Buffer{})
		root.SetErr(&bytes.Buffer{})
		root.SetArgs([]string{"translate", "-i", in, "-o", out})
		return root.Execute()
	}
	if err := run(); err != nil {
		t.Fatal(err)
	}
	// Pretend the previous run wrote the first dashboard in upper case.
	names := jsonFiles(filepath.Join(out, "perses"))
	upper := "perses/" + strings.ToUpper(names[0])
	data, err := os.ReadFile(filepath.Join(out, manifestFile))
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte(`"perses/`+names[0]+`"`), []byte(`"`+upper+`"`), 1)
	if err := os.WriteFile(filepath.Join(out, manifestFile), data, 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(filepath.Join(out, "perses", names[0]), filepath.Join(out, filepath.FromSlash(upper))); err != nil {
		t.Fatal(err)
	}
	if err := run(); err != nil {
		t.Fatalf("case rename refused: %v", err)
	}
	found := false
	for _, n := range jsonFiles(filepath.Join(out, "perses")) {
		found = found || n == names[0]
	}
	if !found {
		t.Errorf("%s is not on disk under its new name", names[0])
	}
}

// A symlinked manifest is refused, so translate never writes through it.
func TestTranslateManifestSymlink(t *testing.T) {
	out := t.TempDir()
	target := filepath.Join(t.TempDir(), "notes.json")
	if err := os.Symlink(target, filepath.Join(out, manifestFile)); err != nil {
		t.Fatal(err)
	}
	root := NewRoot()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"translate", "-i", filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json"), "-o", out, "--force"})
	if err := root.Execute(); err == nil || !strings.Contains(err.Error(), "symlink") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(target); err == nil {
		t.Error("wrote through the symlinked manifest")
	}
}

// translateInto runs translate on the dashboards corpus into out.
func translateInto(t *testing.T, out string, args ...string) error {
	t.Helper()
	root := NewRoot()
	root.SetOut(&bytes.Buffer{})
	root.SetErr(&bytes.Buffer{})
	root.SetArgs(append([]string{"translate", "-i", filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json"), "-o", out}, args...))
	return root.Execute()
}

func manifestHas(t *testing.T, out, prefix string) int {
	t.Helper()
	recorded, err := readManifest(out)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for p := range recorded {
		if strings.HasPrefix(p, prefix) {
			n++
		}
	}
	return n
}

// Stale files under a symlinked folder are never removed: the folder could
// point outside the output folder. The run warns once and stops tracking
// them, and later runs, with or without --dashboards, are not blocked.
func TestTranslateStaleThroughSymlink(t *testing.T) {
	out := t.TempDir()
	if err := translateInto(t, out, "--dashboards", "both"); err != nil {
		t.Fatal(err)
	}
	shared := filepath.Join(t.TempDir(), "shared")
	if err := os.Rename(filepath.Join(out, "grafana"), shared); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(out, "grafana")); err != nil {
		t.Fatal(err)
	}
	before, _ := filepath.Glob(filepath.Join(shared, "*.json"))
	root := NewRoot()
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"translate", "-i", filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json"), "-o", out, "--dashboards", "perses"})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(stdout.String(), "under a symlink") {
		t.Errorf("no warning in:\n%s", stdout.String())
	}
	if after, _ := filepath.Glob(filepath.Join(shared, "*.json")); len(after) != len(before) || len(before) == 0 {
		t.Errorf("shared folder: %d files before, %d after", len(before), len(after))
	}
	if manifestHas(t, out, "grafana/") != 0 || manifestHas(t, out, "perses/") == 0 {
		t.Errorf("manifest: %d grafana, %d perses entries", manifestHas(t, out, "grafana/"), manifestHas(t, out, "perses/"))
	}
	if err := translateInto(t, out, "--dashboards", "perses"); err != nil {
		t.Errorf("next run: %v", err)
	}
	root = NewRoot()
	stdout.Reset()
	root.SetOut(&stdout)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"translate", "-i", filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json"), "-o", out})
	if err := root.Execute(); err != nil {
		t.Errorf("next run, no --dashboards: %v", err)
	}
	if strings.Contains(stdout.String(), "under a symlink") {
		t.Errorf("warned again:\n%s", stdout.String())
	}
}

// A recorded folder replaced by a regular file: its stale entries are gone,
// not an error, and they leave the manifest.
func TestTranslateStaleFolderNowFile(t *testing.T) {
	out := t.TempDir()
	if err := translateInto(t, out, "--dashboards", "both"); err != nil {
		t.Fatal(err)
	}
	grafana := filepath.Join(out, "grafana")
	if err := os.RemoveAll(grafana); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(grafana, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := translateInto(t, out, "--dashboards", "perses"); err != nil {
		t.Fatal(err)
	}
	if n := manifestHas(t, out, "grafana/"); n != 0 {
		t.Errorf("manifest keeps %d grafana entries", n)
	}
}

// A run with no monitors leaves a rules file it never recorded writing,
// and warns about it.
func TestTranslateKeepsUnrecordedRules(t *testing.T) {
	out := t.TempDir()
	rules := filepath.Join(out, filepath.FromSlash(rulesFile))
	if err := os.MkdirAll(filepath.Dir(rules), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rules, []byte("groups: []\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	root := NewRoot()
	var stdout bytes.Buffer
	root.SetOut(&stdout)
	root.SetErr(&bytes.Buffer{})
	root.SetArgs([]string{"translate", "-i", filepath.Join("..", "..", "testdata", "datadog", "dashboards-snapshot.json"), "-o", out})
	if err := root.Execute(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(rules); err != nil {
		t.Errorf("hand-made rules file removed: %v", err)
	}
	if !strings.Contains(stdout.String(), "did not record writing it") {
		t.Errorf("no warning in:\n%s", stdout.String())
	}
}

// When a stale file cannot be removed, the manifest still records what the
// run wrote, plus the file it could not remove, so the next run owns both.
func TestTranslateStaleRemoveFails(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root can remove from a read-only folder")
	}
	out := t.TempDir()
	if err := translateInto(t, out, "--dashboards", "both"); err != nil {
		t.Fatal(err)
	}
	grafana := filepath.Join(out, "grafana")
	n := manifestHas(t, out, "grafana/")
	if err := os.Chmod(grafana, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(grafana, 0o755) })
	if err := translateInto(t, out, "--dashboards", "perses"); err == nil || !strings.Contains(err.Error(), "remove stale") || !strings.Contains(err.Error(), "same --dashboards flag") {
		t.Fatalf("err = %v", err)
	}
	if manifestHas(t, out, "grafana/") != n || manifestHas(t, out, "perses/") == 0 {
		t.Errorf("manifest: %d grafana (want %d), %d perses entries", manifestHas(t, out, "grafana/"), n, manifestHas(t, out, "perses/"))
	}
	if err := os.Chmod(grafana, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := translateInto(t, out, "--dashboards", "perses"); err != nil {
		t.Errorf("next run: %v", err)
	}
}

// A folder with opsmk's files but no manifest: the refusal says so.
func TestTranslateNoManifestHint(t *testing.T) {
	out := t.TempDir()
	if err := translateInto(t, out); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(out, manifestFile)); err != nil {
		t.Fatal(err)
	}
	err := translateInto(t, out)
	if err == nil || !strings.Contains(err.Error(), "has no "+manifestFile) {
		t.Errorf("err = %v", err)
	}
}
