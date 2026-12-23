package dynatrace

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/opsmastery/migration-kit/internal/ir"
)

var update = flag.Bool("update", false, "rewrite testdata/dynatrace/snapshot.json")

const (
	fixtureDir = "../../../testdata/dynatrace"
	testToken  = "test-platform-token-not-a-secret"
	docs       = "/platform/document/v1/documents"
)

// fake serves answers by path and records every request. Any request
// that is not a GET, or that lacks the token, fails the test: the reader
// only reads.
type fake struct {
	t      *testing.T
	mu     sync.Mutex
	hits   []string
	routes map[string]http.HandlerFunc
}

func (f *fake) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.hits = append(f.hits, r.Method+" "+r.URL.RequestURI())
	f.mu.Unlock()
	if r.Method != http.MethodGet {
		f.t.Errorf("the reader sent %s %s; it must only GET", r.Method, r.URL.Path)
		http.Error(w, "read-only", http.StatusMethodNotAllowed)
		return
	}
	if r.Header.Get("Authorization") != "Bearer "+testToken {
		f.t.Errorf("%s: Authorization is not the bearer token", r.URL.Path)
	}
	h, ok := f.routes[r.URL.Path]
	if !ok {
		f.t.Errorf("unexpected request: %s", r.URL.RequestURI())
		http.NotFound(w, r)
		return
	}
	h(w, r)
}

func file(t *testing.T, name string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		b, err := os.ReadFile(filepath.Join(fixtureDir, "platform", name))
		if err != nil {
			t.Errorf("fixture %s: %v", name, err)
			http.Error(w, "no fixture", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write(b)
	}
}

func body(s string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(s)) }
}

// tenantRoutes are the recorded answers of the trial tenant.
func tenantRoutes(t *testing.T) map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		settingsObjectsPath: file(t, "settings_builtin_davis_anomaly-detectors.json"),
		slosPath:            file(t, "slos.json"),
		documentsPath:       file(t, "documents.json"),
		docs + "/00000000-0000-4000-8000-000000000002/content": file(t, "document_1_content.json"),
		docs + "/00000000-0000-4000-8000-000000000003/content": file(t, "document_2_content.json"),
	}
}

func newFake(t *testing.T, routes map[string]http.HandlerFunc) (*fake, *Client) {
	t.Helper()
	f := &fake{t: t, routes: routes}
	srv := httptest.NewTLSServer(f)
	t.Cleanup(srv.Close)
	c, err := NewClient("abc12345", testToken)
	if err != nil {
		t.Fatal(err)
	}
	hc := srv.Client()
	hc.CheckRedirect = NoRedirect
	c.WithEndpoint(srv.URL, hc)
	c.sleep = func(context.Context, time.Duration) error { return nil }
	return f, c
}

// The snapshot built from the tenant's recorded answers. It is the golden
// file other tests and the mock lab start from.
func TestExtractFixtures(t *testing.T) {
	f, c := newFake(t, tenantRoutes(t))
	res, err := c.Extract(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	snap := res.Snapshot
	if snap.Vendor != "dynatrace" || snap.ExtractedAt.IsZero() {
		t.Errorf("vendor %q, extracted at %v", snap.Vendor, snap.ExtractedAt)
	}
	if err := snap.Validate(); err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, a := range snap.Assets {
		ids = append(ids, a.ID)
		if err := a.ValidateGraded(); err != nil {
			t.Errorf("%v", err)
		}
		if a.Grade != ir.GradeManual {
			t.Errorf("%s is graded %q: nothing translates DQL yet, so it must be manual", a.ID, a.Grade)
		}
		for _, q := range a.Queries {
			if q.Language != LanguageDQL || q.Text == "" {
				t.Errorf("%s: query %+v", a.ID, q)
			}
			// Every query the tenant held is a metric query that reads
			// fully: a reading, at least one key, nothing assumed.
			if q.Reads == nil || len(q.Reads.Metrics) == 0 || q.Reads.Assumed || q.Signal != ir.SignalMetrics {
				t.Errorf("%s: query %q: reads %+v, signal %q", a.ID, q.Text, q.Reads, q.Signal)
			}
		}
	}
	// The dashboard id is the one "tvt usage --source dynatrace" writes a
	// row for (kind dashboard, the document id). The notebook's is not a
	// dashboard id, so that row cannot match it.
	want := []string{
		"dynatrace-monitor-vu9U3hXa3q0AAAABAB9idWlsdGluOmRhdmlzLmFub21hbHktZGV0ZWN0b3JzAAZ0ZW5hbnQABnRlbmFudAAkNzI0YjY0MjgtNzYyYi0zY2Y3LWI3ZjgtMTRmYWQzZmYwMjJhvu9U3hXa3q0",
		"dynatrace-dashboard-00000000-0000-4000-8000-000000000002",
		"dynatrace-notebook-00000000-0000-4000-8000-000000000003",
		"dynatrace-slo-vu9U3hXa3q0AAAABAClidWlsdGluOmludGVybmFsLnNlcnZpY2UubGV2ZWwub2JqZWN0aXZlcwAGdGVuYW50AAZ0ZW5hbnQAJGJlYjYzMGQyLWIzZmMtMzE1Yy05YjViLTFlOGYyYjUxMzMwY77vVN4V2t6t",
	}
	if strings.Join(ids, "\n") != strings.Join(want, "\n") {
		t.Errorf("asset ids =\n%s\nwant\n%s", strings.Join(ids, "\n"), strings.Join(want, "\n"))
	}
	if res.ReadyMade != 4 || res.OtherDocuments != 0 {
		t.Errorf("ready-made %d, other %d; want 4 and 0", res.ReadyMade, res.OtherDocuments)
	}
	// No content of a ready-made document is asked for.
	for _, h := range f.hits {
		if strings.Contains(h, "dynatrace.clouds") {
			t.Errorf("read a ready-made document: %s", h)
		}
	}
	if len(f.hits) != 5 {
		t.Errorf("%d requests, want 5:\n%s", len(f.hits), strings.Join(f.hits, "\n"))
	}

	dash := snap.Assets[1]
	if len(dash.Panels) != 2 || dash.Panels[0].Title != "Checkout requests" || dash.Panels[1].Title != "Cart value" {
		t.Fatalf("dashboard panels = %+v", dash.Panels)
	}
	if p := dash.Panels[1]; p.Type != ir.PanelTimeseries || p.Layout == nil || p.Layout.X != 12 || p.Layout.Width != 12 || p.Layout.GridWidth != 24 ||
		p.Queries[0].Query.Text != "timeseries avg(tvt.seed.checkout.cart_value), by: {region}" {
		t.Errorf("second tile = %+v, layout %+v", p, p.Layout)
	}
	nb := snap.Assets[2]
	if nb.Kind != ir.KindDashboard || len(nb.Panels) != 1 || nb.Panels[0].Type != ir.PanelTable || nb.Origin.Tags[0] != "type:notebook" {
		t.Errorf("notebook = %+v", nb)
	}

	snap.ExtractedAt = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	got, err := json.MarshalIndent(snap, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	golden := filepath.Join(fixtureDir, "snapshot.json")
	if *update {
		if err := os.WriteFile(golden, got, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	wantBytes, err := os.ReadFile(golden)
	if err != nil {
		t.Fatalf("%v (run with -update to write it)", err)
	}
	if !bytes.Equal(got, wantBytes) {
		t.Errorf("snapshot differs from %s; run with -update and read the diff", golden)
	}
}

func TestListFollowsPages(t *testing.T) {
	var queries []string
	routes := tenantRoutes(t)
	routes[slosPath] = func(w http.ResponseWriter, r *http.Request) {
		queries = append(queries, r.URL.RawQuery)
		slo := func(id string) string {
			return fmt.Sprintf(`{"id":%q,"name":%q,"customSli":{"indicator":"timeseries sum(m)"}}`, id, "SLO "+id)
		}
		switch r.URL.Query().Get("page-key") {
		case "":
			_, _ = fmt.Fprintf(w, `{"slos":[%s,%s],"totalCount":3,"nextPageKey":"k2"}`, slo("b"), slo("c"))
		case "k2":
			_, _ = fmt.Fprintf(w, `{"slos":[%s],"totalCount":3,"nextPageKey":null}`, slo("a"))
		default:
			t.Errorf("unexpected page key in %s", r.URL.RawQuery)
		}
	}
	_, c := newFake(t, routes)
	slos, err := c.listSLOs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(slos) != 3 || slos[0].ID != "a" || slos[2].ID != "c" {
		t.Errorf("SLOs = %+v, want a, b, c in order", slos)
	}
	// A later page carries only the page key.
	if len(queries) != 2 || queries[0] != "page-size=500" || queries[1] != "page-key=k2" {
		t.Errorf("queries = %q", queries)
	}
}

func TestListRefusesAShortOrEndlessList(t *testing.T) {
	cases := map[string]struct{ answer, want string }{
		"fewer items than totalCount": {`{"slos":[{"id":"a","name":"a"}],"totalCount":2}`, "read 1 of 2 slos"},
		"an empty page with a next":   {`{"slos":[],"totalCount":0,"nextPageKey":"k"}`, "an empty page names a next page"},
		"no list at all":              {`{"totalCount":0}`, `no "slos" list`},
		"an item without an id":       {`{"slos":[{"name":"a"}],"totalCount":1}`, "an SLO has no id"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			routes := tenantRoutes(t)
			routes[slosPath] = body(tc.answer)
			_, c := newFake(t, routes)
			_, err := c.Extract(context.Background())
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to say %q", err, tc.want)
			}
		})
	}

	old := maxPages
	maxPages = 3
	t.Cleanup(func() { maxPages = old })
	routes := tenantRoutes(t)
	routes[slosPath] = body(`{"slos":[{"id":"a","name":"a"}],"nextPageKey":"again"}`)
	f, c := newFake(t, routes)
	if _, err := c.listSLOs(context.Background()); err == nil || !strings.Contains(err.Error(), "more than 3 pages") {
		t.Errorf("err = %v", err)
	}
	if len(f.hits) != 3 {
		t.Errorf("%d requests, want 3", len(f.hits))
	}
}

// A document in the list whose content cannot be read fails the read and
// names the document. It is never skipped.
func TestUnreadableDocumentFailsTheRead(t *testing.T) {
	routes := tenantRoutes(t)
	routes[docs+"/00000000-0000-4000-8000-000000000003/content"] = func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"error":{"code":403,"message":"Missing scope document:documents:read"}}`))
	}
	_, c := newFake(t, routes)
	res, err := c.Extract(context.Background())
	if err == nil || res != nil {
		t.Fatalf("res = %v, err = %v; want no result and an error", res, err)
	}
	for _, s := range []string{`notebook "tvt seed notebook"`, "403", "Missing scope document:documents:read"} {
		if !strings.Contains(err.Error(), s) {
			t.Errorf("err = %v, want it to say %q", err, s)
		}
	}
}

func TestErrorsNeverHoldTheToken(t *testing.T) {
	routes := tenantRoutes(t)
	routes[slosPath] = func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = fmt.Fprintf(w, `{"error":{"code":401,"message":"bad token %s"}}`, r.Header.Get("Authorization"))
	}
	_, c := newFake(t, routes)
	_, err := c.Extract(context.Background())
	if err == nil || strings.Contains(err.Error(), testToken) || !strings.Contains(err.Error(), "[redacted]") {
		t.Errorf("err = %v", err)
	}
}

func TestRateLimitIsRetried(t *testing.T) {
	routes := tenantRoutes(t)
	n := 0
	routes[slosPath] = func(w http.ResponseWriter, r *http.Request) {
		if n++; n < 3 {
			w.Header().Set("Retry-After", "7")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		file(t, "slos.json")(w, r)
	}
	_, c := newFake(t, routes)
	var waits []time.Duration
	c.sleep = func(_ context.Context, d time.Duration) error { waits = append(waits, d); return nil }
	if _, err := c.listSLOs(context.Background()); err != nil {
		t.Fatal(err)
	}
	if len(waits) != 2 || waits[0] != 7*time.Second {
		t.Errorf("waits = %v", waits)
	}

	// It gives up after maxRetries.
	routes[slosPath] = func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusTooManyRequests) }
	f, c := newFake(t, routes)
	_, err := c.listSLOs(context.Background())
	if e, ok := errors.AsType[*APIError](err); !ok || e.Status != http.StatusTooManyRequests {
		t.Errorf("err = %v", err)
	}
	if len(f.hits) != maxRetries+1 {
		t.Errorf("%d requests, want %d", len(f.hits), maxRetries+1)
	}
}

// A redirect is an error, never followed: the token would go with it.
func TestRedirectIsNotFollowed(t *testing.T) {
	routes := tenantRoutes(t)
	routes[slosPath] = func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/elsewhere", http.StatusFound)
	}
	f, c := newFake(t, routes)
	_, err := c.listSLOs(context.Background())
	if e, ok := errors.AsType[*APIError](err); !ok || e.Status != http.StatusFound {
		t.Errorf("err = %v", err)
	}
	if len(f.hits) != 1 {
		t.Errorf("requests = %v", f.hits)
	}
}

func TestBaseURL(t *testing.T) {
	if got, err := BaseURL(" abc12345 "); err != nil || got != "https://abc12345.apps.dynatrace.com" {
		t.Errorf("BaseURL = %q, %v", got, err)
	}
	for _, bad := range []string{"", "ab", "abc12345.apps.dynatrace.com", "https://abc12345", "abc/123", "ABC12345", "abc12345.evil.example", "abc-123"} {
		if _, err := BaseURL(bad); err == nil {
			t.Errorf("BaseURL(%q) was accepted", bad)
		}
		if _, err := NewClient(bad, "t"); err == nil {
			t.Errorf("NewClient(%q) was accepted", bad)
		}
	}
	if _, err := NewClient("abc12345", ""); err == nil {
		t.Error("a client without a token was accepted")
	}
}

// Shapes the tenant did not hold. These inputs are synthetic: they check
// that what the reader does not know is kept and marked, never dropped
// and never guessed.
func TestShapesTheReaderDoesNotKnow(t *testing.T) {
	note := func(notes []ir.Note, code string) bool {
		for _, n := range notes {
			if n.Code == code {
				return true
			}
		}
		return false
	}
	dash := Document{ID: "d1", Name: "D", Type: "dashboard"}
	a, err := documentToAsset(dash, json.RawMessage(`{"variables":[{"key":"region"}],"tiles":{
		"10":{"type":"data","title":"ten","visualization":"honeycomb","query":"timeseries max(m)"},
		"2":{"type":"markdown","content":"# hello"},
		"x":{"type":"data","title":"no query"}},"layouts":{}}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := a.ValidateGraded(); err != nil {
		t.Error(err)
	}
	if len(a.Panels) != 3 || a.Panels[0].Source != "markdown" || a.Panels[1].Title != "ten" || a.Panels[2].Title != "no query" {
		t.Fatalf("panels = %+v, want tile 2, tile 10, tile x", a.Panels)
	}
	if !note(a.Notes, noteVariablesUnread) {
		t.Error("variables were not noted")
	}
	if p := a.Panels[0]; p.Type != ir.PanelUnsupported || !note(p.Notes, noteTileUnknown) {
		t.Errorf("markdown tile = %+v", p)
	}
	if p := a.Panels[1]; p.Type != ir.PanelUnsupported || !note(p.Notes, noteVisualization) || len(p.Queries) != 1 {
		t.Errorf("honeycomb tile = %+v: the query must be kept and the visualization noted", p)
	}
	if len(a.Queries) != 1 {
		t.Errorf("queries = %+v", a.Queries)
	}

	// A query the extractor cannot fully read is kept with an assumed
	// reading and a note, never an empty one.
	a, err = documentToAsset(dash, json.RawMessage(`{"tiles":{"0":{"type":"data","visualization":"lineChart","query":"fetch logs | someNewCommand x"},"1":{"type":"data","visualization":"lineChart","query":"timeseries sum("}}}`))
	if err != nil {
		t.Fatal(err)
	}
	if !note(a.Notes, noteReadAssumed) || len(a.Queries) != 2 || !a.Queries[0].Reads.Assumed || !a.Queries[1].Reads.Assumed ||
		len(a.Queries[0].Reads.Tables) != 1 || a.Queries[0].Signal != "" {
		t.Errorf("assumed readings: notes %+v, queries %+v", a.Notes, a.Queries)
	}

	for _, content := range []string{`{"version":"9"}`, `[]`, `{"tiles":null}`} {
		a, err := documentToAsset(dash, json.RawMessage(content))
		if err != nil {
			t.Fatal(err)
		}
		if !note(a.Notes, noteContentUnknown) || !note(a.Notes, noteNoQuery) || a.Grade != ir.GradeManual {
			t.Errorf("content %s: notes = %+v", content, a.Notes)
		}
	}

	nb, err := documentToAsset(Document{ID: "n1", Name: "N", Type: "notebook"}, json.RawMessage(`{"sections":[{"id":"a","type":"markdown","markdown":"text"},{"id":"b","type":"dql","state":{"input":{"value":"fetch logs"}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if nb.ID != "dynatrace-notebook-n1" || len(nb.Panels) != 2 || !note(nb.Panels[0].Notes, noteSectionUnknown) || nb.Panels[1].Type != ir.PanelTable {
		t.Errorf("notebook = %+v", nb)
	}

	off := false
	d := Detector{ObjectID: "o1", Value: DetectorValue{Title: "off", Enabled: &off}}
	det, err := detectorToAsset(d)
	if err != nil {
		t.Fatal(err)
	}
	if !note(det.Notes, noteDisabled) || !note(det.Notes, noteNoQuery) || det.ValidateGraded() != nil {
		t.Errorf("detector = %+v", det)
	}
	slo, err := sloToAsset(SLO{ID: "s1", Name: "S"})
	if err != nil {
		t.Fatal(err)
	}
	if !note(slo.Notes, noteSLONoIndicator) || slo.ValidateGraded() != nil {
		t.Errorf("SLO = %+v", slo)
	}
}

// The scrubber check: nothing under testdata/dynatrace may look like it
// came from a real tenant. The rules are those of tvt's dtfixture.Check.
var (
	tokenRE   = regexp.MustCompile(`dt0[a-z][0-9]{2}\.[A-Za-z0-9]{4,}(?:\.[A-Za-z0-9]{4,})?`)
	jwtRE     = regexp.MustCompile(`eyJ[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}\.[A-Za-z0-9_-]{10,}`)
	emailRE   = regexp.MustCompile(`[A-Za-z0-9._%+-]+@[A-Za-z0-9-]+(?:\.[A-Za-z0-9-]+)+`)
	envHostRE = regexp.MustCompile(`\b([a-z]{3}[0-9]{5})\.((?:apps|live|sprint|dev)\.dynatrace(?:labs)?\.com)\b`)
)

func unscrubbed(b []byte) []string {
	var out []string
	t := string(b)
	for _, m := range tokenRE.FindAllString(t, -1) {
		if m != "dt0x00.SCRUBBED" {
			out = append(out, "a token starting "+m[:6])
		}
	}
	if jwtRE.MatchString(t) {
		out = append(out, "a JWT")
	}
	for _, m := range emailRE.FindAllString(t, -1) {
		if !strings.HasSuffix(strings.ToLower(m), "@example.com") {
			out = append(out, "the email "+m)
		}
	}
	for _, m := range envHostRE.FindAllStringSubmatch(t, -1) {
		if m[1] != "abc12345" {
			out = append(out, "the environment "+m[1])
		}
	}
	return out
}

func TestFixturesAreScrubbed(t *testing.T) {
	files := 0
	err := filepath.WalkDir(fixtureDir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files++
		for _, found := range unscrubbed(b) {
			t.Errorf("%s holds %s", path, found)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files < 6 {
		t.Errorf("checked %d files under %s, want the fixtures", files, fixtureDir)
	}
	// The check itself must catch each kind.
	// The samples are put together here, so no token-shaped text sits in
	// this file for a secret scanner to find.
	part := strings.Repeat("A", 12)
	for _, leak := range []string{
		`"token":"` + "dt0s16" + "." + part + "." + strings.Repeat("B", 40) + `"`,
		"ey" + "J" + part + "." + "ey" + "J" + part + "." + part,
		`"owner":"someone@customer.example.org"`,
		`https://xyz98765.apps.dynatrace.com/platform`,
	} {
		if len(unscrubbed([]byte(leak))) == 0 {
			t.Errorf("the check missed %q", leak)
		}
	}
	if found := unscrubbed([]byte(`https://abc12345.apps.dynatrace.com a@example.com dt0x00.SCRUBBED`)); len(found) != 0 {
		t.Errorf("the check refused the fake values: %v", found)
	}
}
