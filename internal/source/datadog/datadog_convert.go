// Package datadog reads dashboards, monitors and SLOs from Datadog.
package datadog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strconv"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
)

// Note codes written by gradeQueries.
const (
	noteNoQuery       = "NO_QUERY"
	noteNotMetric     = "QUERY_NOT_METRIC"
	noteParseError    = "QUERY_PARSE_ERROR"
	noteParsedPartial = "QUERY_PARSED_UNVERIFIED"
	noteSLOType       = "SLO_TYPE_NOT_METRIC"
)

// monitorToAsset converts a Datadog monitor to an IR asset.
func (c *Client) monitorToAsset(_ context.Context, monitor Monitor) (*ir.Asset, error) {
	asset := newAsset(ir.KindMonitor, strconv.FormatInt(monitor.ID, 10), monitor.Name, c.app()+"/monitors/%s")
	asset.Origin.Tags = append([]string(nil), monitor.Tags...)
	addQuery(asset, monitor.Query, monitorSignal(monitor.Type))
	gradeQueries(asset)
	if monitor.Type == "composite" {
		var ids []string
		for _, id := range compositeMember.FindAllString(monitor.Query, -1) {
			ids = append(ids, monitorAssetID(id))
		}
		asset.DependsOn = sortedUnique(ids)
	}
	return asset, setRaw(asset, monitor)
}

// dashboardToAsset converts a Datadog dashboard to an IR asset.
func (c *Client) dashboardToAsset(_ context.Context, dashboard Dashboard) (*ir.Asset, error) {
	asset := newAsset(ir.KindDashboard, dashboard.ID, dashboard.Name, c.app()+"/dashboard/%s")
	asset.Panels, asset.Variables, asset.Queries = dashboardPanels(dashboard)
	asset.DependsOn = sortedUnique(widgetRefs(dashboard.Widgets, nil))
	if asset.Queries == nil {
		asset.Queries = []ir.Query{}
	}
	gradeDashboard(asset)
	return asset, setRaw(asset, dashboard)
}

// DashboardAsset converts a Datadog dashboard, as GET /api/v1/dashboard/{id}
// returns it, to an IR asset without calling the API. Conformance cases
// use it.
func DashboardAsset(d Dashboard) (*ir.Asset, error) {
	return (&Client{}).dashboardToAsset(context.Background(), d)
}

// sloToAsset converts a Datadog SLO to an IR asset.
func (c *Client) sloToAsset(_ context.Context, slo SLO) (*ir.Asset, error) {
	asset := newAsset(ir.KindSLO, slo.ID, slo.Name, c.app()+"/slo/%s")
	asset.Origin.Tags = append([]string(nil), slo.Tags...)
	if slo.Type == "metric" && slo.Query != nil {
		// A metric SLO is good events over total events: two metric queries.
		addQuery(asset, slo.Query.Numerator, ir.SignalMetrics)
		addQuery(asset, slo.Query.Denominator, ir.SignalMetrics)
	}
	gradeQueries(asset)
	var ids []string
	for _, id := range slo.MonitorIDs {
		ids = append(ids, monitorAssetID(strconv.FormatInt(id, 10)))
	}
	asset.DependsOn = sortedUnique(ids)
	if slo.Type == "monitor" || slo.Type == "time_slice" {
		addNote(asset, noteSLOType, fmt.Sprintf("A %s SLO has no metric query to translate; it is rebuilt by hand (OpenSLO translation covers metric SLOs).", slo.Type))
	}
	return asset, setRaw(asset, slo)
}

// newAsset builds an ungraded asset with its Datadog origin.
func newAsset(kind ir.AssetKind, id, name, urlFormat string) *ir.Asset {
	return &ir.Asset{
		ID:    fmt.Sprintf("datadog-%s-%s", kind, id),
		Kind:  kind,
		Title: name,
		Origin: ir.Origin{
			Vendor: "datadog",
			ID:     id,
			Name:   name,
			URL:    fmt.Sprintf(urlFormat, id),
		},
		Queries: []ir.Query{},
		Notes:   []ir.Note{},
	}
}

// addQuery appends a non-empty source query to the asset.
func addQuery(asset *ir.Asset, text string, signal ir.Signal) {
	if text == "" {
		return
	}
	asset.Queries = append(asset.Queries, ir.Query{Language: "datadog-query", Text: text, Signal: signal})
}

// gradeQueries parses every metric query, and every log and trace-analytics
// monitor query, on the asset and grades it.
//
// The asset is approximate only when it has queries and every one of them
// parsed: nothing has been translated or checked against a target yet, so
// it is never exact. Any other query, or one that fails to parse,
// keeps the whole asset manual. Every outcome leaves a note, so the result
// always passes ir.ValidateGraded.
func gradeQueries(asset *ir.Asset) {
	asset.Grade = ir.GradeManual
	if len(asset.Queries) == 0 {
		addNote(asset, noteNoQuery, "No query found; review by hand.")
		return
	}
	allParsed := true
	for i := range asset.Queries {
		q := &asset.Queries[i]
		if q.Signal == ir.SignalLogs || q.Signal == ir.SignalTraces {
			// A logs(...) or trace-analytics(...) monitor query is read by
			// the event parser; the LogQL and TraceQL writers translate it.
			_, err := lang.ParseDatadogEventMonitor(q.Text)
			switch {
			case err == nil:
				continue
			case !errors.Is(err, lang.ErrNotEventMonitor):
				allParsed = false
				addNote(asset, noteParseError, fmt.Sprintf("Query %d could not be parsed: %v", i+1, err))
				continue
			}
		}
		if q.Signal != "" && q.Signal != ir.SignalMetrics {
			allParsed = false
			addNote(asset, noteNotMetric, fmt.Sprintf("Query %d reads %s, which the Datadog metric query parser does not handle.", i+1, q.Signal))
			continue
		}
		expr, err := lang.ParseDatadogQuery(q.Text)
		if err != nil {
			allParsed = false
			addNote(asset, noteParseError, fmt.Sprintf("Query %d could not be parsed: %v", i+1, err))
			continue
		}
		q.Expr = expr
	}
	if allParsed {
		asset.Grade = ir.GradeApproximate
		addNote(asset, noteParsedPartial, "All queries parsed into the IR, but no translation has been checked against a target yet.")
	}
}

func addNote(asset *ir.Asset, code, message string) {
	asset.Notes = append(asset.Notes, ir.Note{Code: code, Message: message})
}

// setRaw stores the source object for later stages.
func setRaw(asset *ir.Asset, v any) error {
	raw, err := json.Marshal(v)
	if err != nil {
		return fmt.Errorf("failed to marshal %s %s: %w", asset.Kind, asset.Origin.ID, err)
	}
	asset.Raw = raw
	return nil
}

// monitorSignal maps a Datadog monitor type to the signal its query reads.
func monitorSignal(monitorType string) ir.Signal {
	switch monitorType {
	case "metric alert", "query alert":
		return ir.SignalMetrics
	case "log alert":
		return ir.SignalLogs
	case "trace-analytics alert", "apm alert":
		return ir.SignalTraces
	}
	return ""
}

// compositeMember finds the monitor ids in a composite monitor's query,
// such as "300003 && !(300004 || 300005)".
var compositeMember = regexp.MustCompile(`\b[0-9]+\b`)

func monitorAssetID(id string) string { return "datadog-" + string(ir.KindMonitor) + "-" + id }

// widgetRefs collects the monitors and SLOs that widgets show, groups
// included.
func widgetRefs(ws []Widget, ids []string) []string {
	for _, w := range ws {
		d := w.Definition
		if d.AlertID != "" {
			ids = append(ids, monitorAssetID(d.AlertID))
		}
		if d.SLOID != "" {
			ids = append(ids, "datadog-"+string(ir.KindSLO)+"-"+d.SLOID)
		}
		ids = widgetRefs(d.Widgets, ids)
	}
	return ids
}

// sortedUnique sorts ids and drops repeats; nil for none.
func sortedUnique(ids []string) []string {
	if len(ids) == 0 {
		return nil
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}
