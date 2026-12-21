package dynatrace

import (
	"bytes"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
)

// LanguageDQL is the language of every query this reader finds.
const LanguageDQL = lang.LanguageDQL

// Note codes the reader writes.
const (
	noteNotTranslated   = "DQL_NOT_TRANSLATED"
	noteReadAssumed     = "QUERY_READ_ASSUMED"
	noteNoQuery         = "NO_QUERY"
	noteDisabled        = "DETECTOR_DISABLED"
	noteSLONoIndicator  = "SLO_NO_DQL_INDICATOR"
	noteContentUnknown  = "DOCUMENT_CONTENT_NOT_READ"
	noteTileUnknown     = "TILE_TYPE_NOT_READ"
	noteSectionUnknown  = "SECTION_TYPE_NOT_READ"
	noteVisualization   = "VISUALIZATION_NOT_MAPPED"
	noteVariablesUnread = "VARIABLES_NOT_READ"
)

// dashboardGridWidth is the number of columns of the Dashboards grid: the
// recorded dashboard places two tiles of width 12 side by side.
const dashboardGridWidth = 24

// newAsset builds an asset with its Dynatrace origin. idKind is the kind
// in the asset id, which for a Notebook differs from the IR kind.
func newAsset(kind ir.AssetKind, idKind, id, name string) *ir.Asset {
	return &ir.Asset{
		ID:      fmt.Sprintf("%s-%s-%s", Vendor, idKind, id),
		Kind:    kind,
		Title:   name,
		Origin:  ir.Origin{Vendor: Vendor, ID: id, Name: name},
		Queries: []ir.Query{},
		Notes:   []ir.Note{},
	}
}

// dqlQuery builds a query with what it reads (lang.ReadDQL). A query the
// extractor could not fully read keeps an assumed reading, and the asset
// says so.
func dqlQuery(a *ir.Asset, text string) ir.Query {
	reads, signal, err := lang.ReadDQL(text)
	q := ir.Query{Language: LanguageDQL, Text: text, Signal: signal, Reads: &reads}
	if reads.Assumed {
		why := "it uses something the extractor does not know"
		if err != nil {
			why = err.Error()
		}
		addNote(a, noteReadAssumed, fmt.Sprintf("Query %d was not fully read (%s). The metrics and tables listed for it are a lower bound.", len(a.Queries)+1, why))
	}
	return q
}

func addNote(a *ir.Asset, code, message string) {
	a.Notes = append(a.Notes, ir.Note{Code: code, Message: message})
}

// grade marks the asset manual. Nothing reads or translates DQL yet, so
// no asset can claim more, and every asset says why.
func grade(a *ir.Asset) {
	a.Grade = ir.GradeManual
	if len(a.Queries) == 0 {
		addNote(a, noteNoQuery, "No query found; review by hand.")
		return
	}
	addNote(a, noteNotTranslated, "opsmk does not translate DQL yet; rebuild this asset by hand.")
}

func setRaw(a *ir.Asset, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return err
	}
	a.Raw = raw
	return nil
}

// detectorToAsset converts a Davis anomaly detector to a monitor.
func detectorToAsset(d Detector) (*ir.Asset, error) {
	a := newAsset(ir.KindMonitor, string(ir.KindMonitor), d.ObjectID, d.Value.Title)
	for _, in := range d.Value.Analyzer.Input {
		if in.Key == "query" && in.Value != "" {
			a.Queries = append(a.Queries, dqlQuery(a, in.Value))
		}
	}
	if d.Value.Enabled != nil && !*d.Value.Enabled {
		addNote(a, noteDisabled, "The detector is switched off in Dynatrace.")
	}
	grade(a)
	return a, setRaw(a, d)
}

// sloToAsset converts a platform SLO.
func sloToAsset(s SLO) (*ir.Asset, error) {
	a := newAsset(ir.KindSLO, string(ir.KindSLO), s.ID, s.Name)
	if s.CustomSLI != nil && s.CustomSLI.Indicator != "" {
		a.Queries = append(a.Queries, dqlQuery(a, s.CustomSLI.Indicator))
	} else {
		addNote(a, noteSLONoIndicator, "The SLO has no customSli.indicator, the one indicator shape opsmk has a recorded answer for.")
	}
	grade(a)
	return a, setRaw(a, s)
}

// rawDocument is what a document asset keeps: the list entry and the
// content as the API returned it.
type rawDocument struct {
	Document Document        `json:"document"`
	Content  json.RawMessage `json:"content"`
}

// documentToAsset converts a Dashboard or a Notebook. A Notebook has no
// IR kind of its own: it is a dashboard whose panels are its sections,
// under an id that says notebook, so a usage row for a dashboard can
// never match it by accident.
func documentToAsset(d Document, content json.RawMessage) (*ir.Asset, error) {
	a := newAsset(ir.KindDashboard, d.Type, d.ID, d.Name)
	a.Origin.Tags = []string{"type:" + d.Type}
	var known bool
	switch d.Type {
	case "dashboard":
		known = dashboardPanels(a, content)
	case "notebook":
		known = notebookPanels(a, content)
	}
	if !known {
		addNote(a, noteContentUnknown, fmt.Sprintf("The %s's content is not in a shape opsmk knows, so its queries were not read.", d.Type))
	}
	grade(a)
	var compact bytes.Buffer
	if err := json.Compact(&compact, content); err != nil {
		return nil, fmt.Errorf("content is not JSON: %w", err)
	}
	return a, setRaw(a, rawDocument{Document: d, Content: compact.Bytes()})
}

// dashboardPanels reads tiles.<n> and layouts.<n>. ok is false when the
// content has no tiles object.
func dashboardPanels(a *ir.Asset, content json.RawMessage) (ok bool) {
	var c struct {
		Variables []json.RawMessage `json:"variables"`
		Tiles     map[string]struct {
			Type          string `json:"type"`
			Title         string `json:"title"`
			Visualization string `json:"visualization"`
			Query         string `json:"query"`
		} `json:"tiles"`
		Layouts map[string]struct {
			X int `json:"x"`
			Y int `json:"y"`
			W int `json:"w"`
			H int `json:"h"`
		} `json:"layouts"`
	}
	if json.Unmarshal(content, &c) != nil || c.Tiles == nil {
		return false
	}
	if n := len(c.Variables); n > 0 {
		addNote(a, noteVariablesUnread, fmt.Sprintf("The dashboard has %d variables. No variable was recorded from a tenant, so they are not read.", n))
	}
	for _, key := range tileKeys(c.Tiles) {
		t := c.Tiles[key]
		p := ir.Panel{Title: t.Title, Source: t.Type}
		if l, has := c.Layouts[key]; has {
			p.Layout = &ir.Layout{X: l.X, Y: l.Y, Width: l.W, Height: l.H, GridWidth: dashboardGridWidth}
		}
		switch {
		case t.Type == "data" && t.Query != "":
			q := dqlQuery(a, t.Query)
			p.Queries = []ir.PanelQuery{{Name: "a", Query: q}}
			a.Queries = append(a.Queries, q)
			p.Type = panelType(&p, t.Visualization)
		default:
			p.Type = ir.PanelUnsupported
			p.Grade = ir.GradeManual
			p.Notes = append(p.Notes, ir.Note{Code: noteTileUnknown, Message: fmt.Sprintf("Tile %s has type %q, which opsmk has no recorded shape for; rebuild it by hand.", key, t.Type)})
		}
		a.Panels = append(a.Panels, p)
	}
	return true
}

// panelType maps a tile's visualization. lineChart is the one value
// recorded from a tenant. Any other keeps its query and is marked
// unsupported with a note that names it, never guessed.
func panelType(p *ir.Panel, visualization string) ir.PanelType {
	if visualization == "lineChart" {
		return ir.PanelTimeseries
	}
	p.Grade = ir.GradeManual
	p.Notes = append(p.Notes, ir.Note{Code: noteVisualization, Message: fmt.Sprintf("Visualization %q has no mapping yet; the query is kept, choose the panel type by hand.", visualization)})
	return ir.PanelUnsupported
}

// tileKeys orders tile keys by number, as Dashboards names them, and any
// that are not numbers after those, by text.
func tileKeys[T any](m map[string]T) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		ni, ei := strconv.Atoi(keys[i])
		nj, ej := strconv.Atoi(keys[j])
		switch {
		case ei == nil && ej == nil:
			return ni < nj
		case ei == nil:
			return true
		case ej == nil:
			return false
		}
		return keys[i] < keys[j]
	})
	return keys
}

// notebookPanels reads sections[]. ok is false when the content has no
// sections list. A dql section becomes a table panel: a section shows the
// records its query returns, and no section visualization was recorded.
func notebookPanels(a *ir.Asset, content json.RawMessage) (ok bool) {
	var c struct {
		Sections []struct {
			ID    string `json:"id"`
			Type  string `json:"type"`
			Title string `json:"title"`
			State struct {
				Input struct {
					Value string `json:"value"`
				} `json:"input"`
			} `json:"state"`
		} `json:"sections"`
	}
	if json.Unmarshal(content, &c) != nil || c.Sections == nil {
		return false
	}
	for i, s := range c.Sections {
		p := ir.Panel{Title: s.Title, Source: s.Type}
		if s.Type == "dql" && s.State.Input.Value != "" {
			q := dqlQuery(a, s.State.Input.Value)
			p.Type = ir.PanelTable
			p.Queries = []ir.PanelQuery{{Name: "a", Query: q}}
			a.Queries = append(a.Queries, q)
		} else {
			p.Type = ir.PanelUnsupported
			p.Grade = ir.GradeManual
			p.Notes = append(p.Notes, ir.Note{Code: noteSectionUnknown, Message: fmt.Sprintf("Section %d has type %q, which opsmk has no recorded shape for; rebuild it by hand.", i+1, s.Type)})
		}
		a.Panels = append(a.Panels, p)
	}
	return true
}
