package mapping

import (
	"fmt"
	"reflect"
	"testing"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
)

func asset(t *testing.T, id string, queries ...string) ir.Asset {
	t.Helper()
	a := ir.Asset{ID: id, Kind: ir.KindMonitor}
	for _, q := range queries {
		expr, err := lang.ParseDatadogQuery(q)
		if err != nil {
			t.Fatalf("%s: %v", q, err)
		}
		a.Queries = append(a.Queries, ir.Query{Language: "datadog-query", Text: q, Signal: ir.SignalMetrics, Expr: expr})
	}
	return a
}

func TestUnmapped(t *testing.T) {
	p := validPack() // a.gauge is simple
	p.Metrics = append(p.Metrics,
		// The writer applies a scale, so b.percent is not listed.
		Metric{From: "b.percent", FromType: "gauge", To: "b.ratio", ToType: "gauge", Unit: "1", Scale: 0.01, Sources: []string{"src"}},
		// A distribution to a histogram is beyond the writer.
		Metric{From: "f.latency", FromType: "distribution", To: "f.duration", ToType: "histogram", Unit: "s", Scale: 0.001, Sources: []string{"src"}},
	)
	s, err := NewSet(p)
	if err != nil {
		t.Fatal(err)
	}

	snap := ir.Snapshot{Vendor: "datadog", Assets: []ir.Asset{
		asset(t, "m-mapped", "avg(last_5m):avg:a.gauge{*} > 1"),
		asset(t, "m-transform", "avg(last_5m):avg:b.percent{*} + avg:c.unknown{*} > 80"),
		asset(t, "m-blocked", "avg(last_5m):avg:f.latency{*} > 0.5"),
		// The same name twice in one asset counts once.
		asset(t, "m-twice", "avg(last_5m):sum:c.unknown{*} - sum:c.unknown{env:prod} > 0"),
		// A query the reader could not parse has no tree; it is skipped.
		{ID: "m-unparsed", Kind: ir.KindMonitor, Queries: []ir.Query{{Language: "datadog-query", Text: "avg:d.hidden{!env:dev}"}}},
		// A dashboard with two queries.
		asset(t, "d-1", "avg:e.other{*}", "avg:c.unknown{*}"),
	}}
	for i := range 4 {
		snap.Assets = append(snap.Assets, asset(t, fmt.Sprintf("m-extra-%d", i), "avg(last_5m):avg:c.unknown{*} > 1"))
	}

	want := []Unmapped{
		{Name: "c.unknown", Kind: KindUnmapped, Assets: 7, AssetIDs: []string{"d-1", "m-extra-0", "m-extra-1", "m-extra-2", "m-extra-3"}},
		{Name: "e.other", Kind: KindUnmapped, Assets: 1, AssetIDs: []string{"d-1"}},
		{Name: "f.latency", Kind: KindNeedsTransform, Transforms: []string{"scale by 0.001", "convert distribution to histogram"}, Assets: 1, AssetIDs: []string{"m-blocked"}},
	}
	if got := s.Unmapped(snap); !reflect.DeepEqual(got, want) {
		t.Errorf("got\n %+v\nwant\n %+v", got, want)
	}
}

// The writer reads a count and a rate with increase() and rate(), so they
// are not listed; a gauge to a counter without read: rate cannot be built
// (validation refuses it), and a count to a gauge is listed.
func TestUnmappedCountAndRate(t *testing.T) {
	p := validPack()
	p.Metrics = append(p.Metrics,
		Metric{From: "b.count", FromType: "count", To: "b.requests", ToType: "sum", Monotonic: true, Unit: "1", Scale: 1, Sources: []string{"src"}},
		Metric{From: "c.rate", FromType: "rate", To: "c.requests", ToType: "sum", Monotonic: true, Unit: "1", Scale: 1, Sources: []string{"src"}},
		Metric{From: "d.count", FromType: "count", To: "d.level", ToType: "gauge", Unit: "1", Scale: 1, Sources: []string{"src"}},
	)
	s, err := NewSet(p)
	if err != nil {
		t.Fatal(err)
	}
	snap := ir.Snapshot{Vendor: "datadog", Assets: []ir.Asset{
		asset(t, "m-count", "sum(last_5m):sum:b.count{*} > 100"),
		asset(t, "m-rate", "avg(last_5m):avg:c.rate{*} > 5"),
		asset(t, "m-level", "avg(last_5m):avg:d.count{*} > 5"),
	}}
	want := []Unmapped{
		{Name: "d.count", Kind: KindNeedsTransform, Transforms: []string{"convert count to gauge"}, Assets: 1, AssetIDs: []string{"m-level"}},
	}
	if got := s.Unmapped(snap); !reflect.DeepEqual(got, want) {
		t.Errorf("got\n %+v\nwant\n %+v", got, want)
	}
}

func TestUnmappedEmpty(t *testing.T) {
	s, err := NewSet(validPack())
	if err != nil {
		t.Fatal(err)
	}
	if got := s.Unmapped(ir.Snapshot{Vendor: "datadog"}); got != nil {
		t.Errorf("got %v, want nil", got)
	}
}
