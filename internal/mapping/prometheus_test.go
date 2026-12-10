package mapping

import (
	"os"
	"reflect"
	"testing"

	"github.com/prometheus/otlptranslator"

	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// Namer must satisfy the writer's NameMapper. Checked here, in a test, so
// that the mapping package itself does not import the writer.
var _ prometheus.NameMapper = Namer{}

func TestStrategyValuesMatchUpstream(t *testing.T) {
	for ours, theirs := range map[Strategy]otlptranslator.TranslationStrategyOption{
		UnderscoreEscapingWithSuffixes:    otlptranslator.UnderscoreEscapingWithSuffixes,
		UnderscoreEscapingWithoutSuffixes: otlptranslator.UnderscoreEscapingWithoutSuffixes,
		NoUTF8EscapingWithSuffixes:        otlptranslator.NoUTF8EscapingWithSuffixes,
		NoTranslation:                     otlptranslator.NoTranslation,
	} {
		if string(ours) != string(theirs) {
			t.Errorf("%q != upstream %q", ours, theirs)
		}
	}
}

// Expected names follow the OTel-to-Prometheus compatibility spec as
// implemented and tested in otlptranslator (metric_namer_test.go): unit
// suffixes (By→bytes, s→seconds, By/s→bytes_per_second), "_ratio" for a
// gauge with unit 1, "_total" for monotonic counters only, and UCUM
// annotations such as {packets} dropped.
func TestPrometheusName(t *testing.T) {
	tests := []struct {
		to, toType string
		monotonic  bool
		unit       string
		strategy   Strategy
		want       string
	}{
		{"system.cpu.utilization", "gauge", false, "1", UnderscoreEscapingWithSuffixes, "system_cpu_utilization_ratio"},
		{"system.network.io", "sum", true, "By", UnderscoreEscapingWithSuffixes, "system_network_io_bytes_total"},
		{"system.cpu.time", "sum", true, "s", UnderscoreEscapingWithSuffixes, "system_cpu_time_seconds_total"},
		{"system.memory.usage", "sum", false, "By", UnderscoreEscapingWithSuffixes, "system_memory_usage_bytes"},
		{"system.cpu.load_average.1m", "gauge", false, "{thread}", UnderscoreEscapingWithSuffixes, "system_cpu_load_average_1m"},
		{"system.network.packets", "sum", true, "{packets}", UnderscoreEscapingWithSuffixes, "system_network_packets_total"},
		{"requests.count", "sum", true, "1", UnderscoreEscapingWithSuffixes, "requests_count_total"},
		{"throughput", "gauge", false, "By/s", UnderscoreEscapingWithSuffixes, "throughput_bytes_per_second"},
		{"http.server.request.duration", "histogram", false, "s", UnderscoreEscapingWithSuffixes, "http_server_request_duration_seconds"},
		{"system.network.io", "sum", true, "By", UnderscoreEscapingWithoutSuffixes, "system_network_io"},
		{"system.network.io", "sum", true, "By", NoTranslation, "system.network.io"},
		{"system.cpu.utilization", "gauge", false, "1", NoTranslation, "system.cpu.utilization"},
	}
	for _, tt := range tests {
		e := Entry{Metric: Metric{To: tt.to, ToType: tt.toType, Monotonic: tt.monotonic, Unit: tt.unit}}
		got, err := e.PrometheusName(tt.strategy)
		if err != nil || got != tt.want {
			t.Errorf("%s (%s, %s, %s) = %q, %v; want %q", tt.to, tt.toType, tt.unit, tt.strategy, got, err, tt.want)
		}
	}
}

func TestPrometheusNameErrors(t *testing.T) {
	e := Entry{Metric: Metric{To: "a", ToType: "gauge", Unit: "1"}}
	if _, err := e.PrometheusName("Bogus"); err == nil {
		t.Error("unknown strategy must be an error")
	}
	e.ToType = "summary"
	if _, err := e.PrometheusName(UnderscoreEscapingWithSuffixes); err == nil {
		t.Error("unknown to_type must be an error")
	}
}

func TestNamer(t *testing.T) {
	p := validPack() // a.gauge: gauge → gauge, simple
	p.Metrics = append(p.Metrics,
		Metric{From: "b.percent", FromType: "gauge", To: "b.ratio", ToType: "gauge", Unit: "1", Scale: 0.01, Sources: []string{"src"}},
		Metric{From: "c.split", FromType: "gauge", To: "c.usage", ToType: "sum", Unit: "By", Scale: 1, Where: map[string]string{"state": "free"}, Sources: []string{"src"}},
	)
	s, err := NewSet(p)
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.Namer("datadog", UnderscoreEscapingWithSuffixes, prometheus.SanitisingMapper{})
	if err != nil {
		t.Fatal(err)
	}
	tests := []struct {
		in     string
		want   string
		mapped bool
	}{
		{"a.gauge", "a_gauge_ratio", true},
		{"b.percent", "b_percent", false}, // needs a scale: fallback name
		{"c.split", "c_split", false},     // needs a where: fallback name
		{"d.unknown", "d_unknown", false},
	}
	for _, tt := range tests {
		got, mapped := n.MapMetric(tt.in)
		if got != tt.want || mapped != tt.mapped {
			t.Errorf("MapMetric(%q) = %q, %v; want %q, %v", tt.in, got, mapped, tt.want, tt.mapped)
		}
	}
}

func TestNamerPackWideRenameIsNotSimple(t *testing.T) {
	p := validPack()
	p.Attributes = []Rename{{From: "host", To: "host.name"}}
	s, err := NewSet(p)
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.Namer("datadog", UnderscoreEscapingWithSuffixes, prometheus.SanitisingMapper{})
	if err != nil {
		t.Fatal(err)
	}
	if got, mapped := n.MapMetric("a.gauge"); mapped || got != "a_gauge" {
		t.Errorf("got %q, %v; a pack-wide rename must keep the name unmapped", got, mapped)
	}
}

// A bare query on a vendor count or rate must not be told the OTel counter's
// name is mapped: it would read the counter's running total. The writer
// keeps the vendor name and notes it unmapped instead.
func TestNamerCountAndRateAreNotSimple(t *testing.T) {
	p := validPack()
	p.Metrics = append(p.Metrics,
		Metric{From: "b.count", FromType: "count", To: "b.requests", ToType: "sum", Monotonic: true, Unit: "1", Scale: 1, Sources: []string{"src"}},
		Metric{From: "c.rate", FromType: "rate", To: "c.requests", ToType: "sum", Monotonic: true, Unit: "1", Scale: 1, Sources: []string{"src"}},
	)
	s, err := NewSet(p)
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.Namer("datadog", UnderscoreEscapingWithSuffixes, prometheus.SanitisingMapper{})
	if err != nil {
		t.Fatal(err)
	}
	for in, want := range map[string]string{"b.count": "b_count", "c.rate": "c_rate"} {
		if got, mapped := n.MapMetric(in); mapped || got != want {
			t.Errorf("MapMetric(%q) = %q, %v; want %q, unmapped", in, got, mapped, want)
		}
	}
}

func TestNamerErrors(t *testing.T) {
	s, err := NewSet(validPack())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Namer("datadog", "Bogus", prometheus.SanitisingMapper{}); err == nil {
		t.Error("unknown strategy must be an error")
	}
	if _, err := s.Namer("datadog", NoTranslation, nil); err == nil {
		t.Error("nil fallback must be an error")
	}
}

// The host pack's entries in the backend's names: where, scale, renames
// (with host.name marked as a resource attribute), counter reads and fold.
func TestEntryMapping(t *testing.T) {
	set, err := Load(os.DirFS("../../mappings"), ".")
	if err != nil {
		t.Fatal(err)
	}
	n, err := set.Namer("datadog", UnderscoreEscapingWithSuffixes, prometheus.SanitisingMapper{})
	if err != nil {
		t.Fatal(err)
	}
	cpu, ok := n.MetricMapping("system.cpu.user")
	if !ok {
		t.Fatal("system.cpu.user has no mapping")
	}
	want := ir.MetricMapping{
		Name: "system_cpu_utilization_ratio", Pack: "datadog-host", Scale: 0.01,
		Where: map[string]string{"state": "user"}, Labels: map[string]string{"host": "host_name"},
		ResourceLabels: map[string]string{"host_name": "host.name"}, Gauge: true,
	}
	if !reflect.DeepEqual(cpu, want) {
		t.Errorf("cpu:\n got %+v\nwant %+v", cpu, want)
	}
	net, _ := n.MetricMapping("system.net.bytes_rcvd")
	if net.Name != "system_network_io_bytes_total" || net.Read != "rate" || net.Gauge || net.Where["direction"] != "receive" {
		t.Errorf("net: %+v", net)
	}
	swap, _ := n.MetricMapping("system.swap.used")
	if swap.Fold["device"] != "sum" {
		t.Errorf("swap: %+v", swap)
	}
	// Under a UTF-8 strategy the attribute keeps its dots.
	u, _ := set.Namer("datadog", NoUTF8EscapingWithSuffixes, prometheus.SanitisingMapper{})
	if m, _ := u.MetricMapping("system.cpu.user"); m.Labels["host"] != "host.name" {
		t.Errorf("utf-8 labels: %+v", m.Labels)
	}
	if _, ok := n.MetricMapping("no.such.metric"); ok {
		t.Error("unknown metric mapped")
	}
}
