package grafana

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

var update = flag.Bool("update", false, "rewrite golden files")

func corpus(t *testing.T) []ir.Asset {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "datadog", "dashboards-snapshot.json"))
	if err != nil {
		t.Fatal(err)
	}
	var snap ir.Snapshot
	if err := json.Unmarshal(data, &snap); err != nil {
		t.Fatal(err)
	}
	return snap.Assets
}

func find(t *testing.T, assets []ir.Asset, originID string) ir.Asset {
	t.Helper()
	for _, a := range assets {
		if a.Origin.ID == originID {
			return a
		}
	}
	t.Fatalf("no dashboard %s in the corpus", originID)
	return ir.Asset{}
}

// Golden: the hand-built overview (groups, notes, toplist, table, heatmap,
// template variables) and one generated dashboard (formulas).
func TestGolden(t *testing.T) {
	assets := corpus(t)
	for _, id := range []string{"otd-ovr-001", "syn-000"} {
		res, err := WriteDashboard(find(t, assets, id), prometheus.Options{})
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join("testdata", id+".json")
		if *update {
			if err := os.WriteFile(path, res.JSON, 0o644); err != nil {
				t.Fatal(err)
			}
		}
		want, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("%v (run go test -update)", err)
		}
		if !bytes.Equal(res.JSON, want) {
			t.Errorf("%s is out of date (run go test ./internal/target/grafana -update and review the diff)", path)
		}
	}
}

type gPanel struct {
	ID      int    `json:"id"`
	Type    string `json:"type"`
	Title   string `json:"title"`
	GridPos struct{ H, W, X, Y int }
	Targets []struct {
		RefID      string `json:"refId"`
		Expr       string `json:"expr"`
		Query      string `json:"query"`
		Datasource struct {
			Type string `json:"type"`
			UID  string `json:"uid"`
		} `json:"datasource"`
	} `json:"targets"`
	Options map[string]any `json:"options"`
}

// Every dashboard in the corpus renders to valid JSON with unique panel
// ids, panels inside the 24-column grid, parseable PromQL, and a text panel
// in place of every manual panel.
func TestCorpusInvariants(t *testing.T) {
	uids := map[string]bool{}
	for _, a := range corpus(t) {
		res, err := WriteDashboard(a, prometheus.Options{})
		if err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		if err := res.Asset.ValidateGraded(); err != nil {
			t.Errorf("%s: %v", a.ID, err)
		}
		var d struct {
			UID           string   `json:"uid"`
			SchemaVersion int      `json:"schemaVersion"`
			Panels        []gPanel `json:"panels"`
			Templating    struct {
				List []struct {
					Name string `json:"name"`
				} `json:"list"`
			} `json:"templating"`
		}
		if err := json.Unmarshal(res.JSON, &d); err != nil {
			t.Fatalf("%s: %v", a.ID, err)
		}
		if uids[d.UID] || len(d.UID) > 40 {
			t.Errorf("%s: uid %q duplicate or too long", a.ID, d.UID)
		}
		uids[d.UID] = true
		if d.SchemaVersion != SchemaVersion || d.Templating.List[0].Name != "datasource" {
			t.Errorf("%s: schema %d, first variable %q", a.ID, d.SchemaVersion, d.Templating.List[0].Name)
		}
		ids := map[int]bool{}
		for _, p := range d.Panels {
			if ids[p.ID] {
				t.Errorf("%s: duplicate panel id %d", a.ID, p.ID)
			}
			ids[p.ID] = true
			if p.GridPos.X < 0 || p.GridPos.X+p.GridPos.W > 24 || p.GridPos.H < 1 {
				t.Errorf("%s: panel %q at %+v is outside the grid", a.ID, p.Title, p.GridPos)
			}
			for _, tg := range p.Targets {
				switch tg.Datasource.Type {
				case "prometheus":
					if _, err := prometheus.ParsePromQL(strings.ReplaceAll(tg.Expr, "$env", "prod")); err != nil {
						t.Errorf("%s: panel %q: %v", a.ID, p.Title, err)
					}
				case "loki", "tempo":
					// LogQL and TraceQL are checked by the conformance cases
					// and against Loki and Tempo; here, only that the query is
					// set and its data source variable exists.
					q := tg.Expr + tg.Query
					v := map[string]string{"loki": lokiVariable, "tempo": tempoVariable}[tg.Datasource.Type]
					if q == "" || tg.Datasource.UID != "${"+v+"}" || !hasVariable(d.Templating.List, v) {
						t.Errorf("%s: panel %q: %s target %+v without query or data source variable", a.ID, p.Title, tg.Datasource.Type, tg)
					}
				default:
					t.Errorf("%s: panel %q: target data source %q", a.ID, p.Title, tg.Datasource.Type)
				}
			}
			if p.Type != "text" && p.Type != "row" && len(p.Targets) == 0 {
				t.Errorf("%s: %s panel %q has no targets", a.ID, p.Type, p.Title)
			}
		}
	}
}

func TestLayoutScaling(t *testing.T) {
	w := &writer{nextID: 1}
	got := w.pos(&ir.Layout{X: 6, Y: 1, Width: 6, Height: 2, GridWidth: 12}, 0)
	if got != (gridPos{X: 12, Y: 4, W: 12, H: 8}) {
		t.Errorf("ordered: %+v", got)
	}
	got = w.pos(&ir.Layout{X: 90, Y: 0, Width: 40, Height: 10, GridWidth: 96}, 0)
	if got.X+got.W > 24 || got.W != 10 {
		t.Errorf("free: %+v", got)
	}
	a, b := w.pos(nil, 0), w.pos(nil, 0)
	if a.W != 12 || a.X == b.X {
		t.Errorf("flow: %+v %+v", a, b)
	}
}

func hasVariable(vs []struct {
	Name string `json:"name"`
}, name string) bool {
	for _, v := range vs {
		if v.Name == name {
			return true
		}
	}
	return false
}

// A template variable as the group-by or the measure has no field name. The
// reader grades such a query manual; a snapshot read before it did is
// refused here.
func TestEventVariableOutsideSearch(t *testing.T) {
	for _, c := range []struct{ text, words string }{
		{`logs("status:error").rollup("count").by("service,$env")`, "groups by $env"},
		{`logs("status:error").rollup("avg","@$m")`, "measures @$m"},
		{`trace-analytics("service:web").rollup("count").by("$env")`, "groups by $env"},
	} {
		p := ir.Panel{Type: ir.PanelTimeseries, Grade: ir.GradeApproximate, Queries: []ir.PanelQuery{
			{Name: "a", Query: ir.Query{Language: "datadog-query", Text: c.text, Signal: ir.SignalLogs}},
		}}
		r := TranslateEvents(p)
		if r.Grade != ir.GradeManual || len(r.Targets) != 0 || len(r.Notes) != 1 ||
			r.Notes[0].Code != NoteEventQueryFailed || !strings.Contains(r.Notes[0].Message, c.words) {
			t.Errorf("%s: grade %s, targets %v, notes %v", c.text, r.Grade, r.Targets, r.Notes)
		}
	}
	// A variable in the index is dropped with every index, and noted.
	p := ir.Panel{Type: ir.PanelTimeseries, Grade: ir.GradeApproximate, Queries: []ir.PanelQuery{
		{Name: "a", Query: ir.Query{Language: "datadog-query", Text: `logs("service:web").index("$idx").rollup("count")`, Signal: ir.SignalLogs}},
	}}
	r := TranslateEvents(p)
	found := false
	for _, n := range r.Notes {
		found = found || (n.Code == "LOG_INDEX_IGNORED" && strings.Contains(n.Message, "$idx"))
	}
	if r.Grade != ir.GradeApproximate || len(r.Targets) != 1 || !found ||
		r.Targets[0].Expr != `sum(count_over_time({service_name="web"} [$__auto]))` {
		t.Errorf("index: grade %s, targets %v, notes %v", r.Grade, r.Targets, r.Notes)
	}
}
