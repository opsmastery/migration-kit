package lang

import (
	"slices"

	"github.com/opsmastery/tvt/pkg/parse/dql"
	"github.com/opsmastery/tvt/pkg/parse/dtselector"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// Dynatrace query languages, as ir.Query.Language holds them.
const (
	LanguageDQL                = "dql"
	LanguageDynatraceSelector  = "dynatrace-selector"
	dqlTableMetrics            = "metrics"
	dqlCommandDescribe         = "describe"
	dqlCommandLoad             = "load"
	dqlTableLogs, dqlTableSpan = "logs", "spans"
)

// ReadDQL lists what a Dynatrace Query Language query reads: metric keys
// with their dimensions, and tables. It is the reading Telemetry Value
// Tracker's extractor gives (github.com/opsmastery/tvt/pkg/parse/dql), so
// both tools read a query the same way. It is a list of names, not a
// syntax tree, and nothing here translates.
//
// A query the extractor cannot fully read is never "reads nothing": Assumed
// is set and every name it could still find is kept. The error, when there
// is one, says what was not understood.
func ReadDQL(query string) (ir.Reads, ir.Signal, error) {
	res, err := dql.Parse(query)
	reads := ir.Reads{Assumed: res.Assumed || err != nil}
	for _, m := range res.Metrics {
		reads.Metrics = append(reads.Metrics, ir.MetricRead{
			Key: m.Key, By: m.By, Filtered: m.Filtered,
			// An assumed reading may depend on any dimension.
			AllDimensions: m.AllDims || reads.Assumed,
		})
	}
	metricsCommand := false
	for _, t := range res.Tables {
		switch {
		case t.Command == dqlCommandDescribe || t.Command == dqlCommandLoad:
			// describe reads a schema and load a lookup file: neither
			// reads telemetry.
		case t.Table == dqlTableMetrics:
			metricsCommand = true
		case !slices.Contains(reads.Tables, t.Table):
			reads.Tables = append(reads.Tables, t.Table)
		}
	}
	slices.Sort(reads.Tables)
	return reads, dqlSignal(reads, metricsCommand), err
}

// dqlSignal names the signal when the query reads one and only one.
// A query that mixes signals, reads another table (events, entities) or
// was not understood gets none.
func dqlSignal(r ir.Reads, metricsCommand bool) ir.Signal {
	if r.Assumed {
		return ""
	}
	metrics := len(r.Metrics) > 0 || metricsCommand
	switch {
	case metrics && len(r.Tables) == 0:
		return ir.SignalMetrics
	case !metrics && len(r.Tables) == 1 && r.Tables[0] == dqlTableLogs:
		return ir.SignalLogs
	case !metrics && len(r.Tables) == 1 && r.Tables[0] == dqlTableSpan:
		return ir.SignalTraces
	}
	return ""
}

// ReadDynatraceSelector lists the metric keys and dimensions a Dynatrace
// metric selector reads (the Metrics API v2 metricSelector syntax of the
// classic tier), as Telemetry Value Tracker's extractor reads it
// (github.com/opsmastery/tvt/pkg/parse/dtselector).
//
// A selector that does not parse returns the error and an assumed reading
// of every token that looks like a metric key.
func ReadDynatraceSelector(selector string) (ir.Reads, error) {
	res, err := dtselector.Parse(selector)
	reads := ir.Reads{Assumed: err != nil}
	for _, m := range res.Metrics {
		reads.Metrics = append(reads.Metrics, ir.MetricRead{
			Key: m.Key, By: m.SplitBy, Filtered: m.Filtered,
			// An entity selector picks series by entity attributes, which
			// the dimension lists do not show.
			AllDimensions: m.AllDims || reads.Assumed || len(m.EntitySelectors) > 0,
		})
	}
	return reads, err
}
