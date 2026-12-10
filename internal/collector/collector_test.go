package collector

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/ir"
)

var update = flag.Bool("update", false, "rewrite golden files")

type config struct {
	Receivers  map[string]any `yaml:"receivers"`
	Processors map[string]any `yaml:"processors"`
	Exporters  map[string]any `yaml:"exporters"`
	Connectors map[string]any `yaml:"connectors"`
	Extensions map[string]any `yaml:"extensions"`
	Service    struct {
		Extensions []string `yaml:"extensions"`
		Pipelines  map[string]struct {
			Receivers  []string `yaml:"receivers"`
			Processors []string `yaml:"processors"`
			Exporters  []string `yaml:"exporters"`
		} `yaml:"pipelines"`
	} `yaml:"service"`
}

// Matrix returns every option combination the generator supports.
func Matrix() []Options {
	sigSets := [][]ir.Signal{
		{ir.SignalMetrics}, {ir.SignalLogs}, {ir.SignalTraces},
		{ir.SignalMetrics, ir.SignalLogs, ir.SignalTraces}, {ir.SignalLogs, ir.SignalTraces},
	}
	var out []Options
	for _, v := range Vendors {
		for _, s := range sigSets {
			for _, temp := range []string{"cumulative", "delta"} {
				out = append(out, Options{Vendor: v, Signals: s, InputTemporality: temp})
				for _, tier := range []string{TierTLS, TierInsecure} {
					out = append(out, Options{Vendor: v, Signals: s, InputTemporality: temp, LoadBalancer: "gateway.otel.svc.cluster.local", TierTLS: tier})
				}
			}
		}
	}
	return out
}

func name(o Options) string {
	s := make([]string, len(o.Signals))
	for i, x := range o.Signals {
		s[i] = string(x)
	}
	lb := ""
	if o.LoadBalancer != "" {
		lb = "-lb"
		if o.TierTLS == TierInsecure {
			lb += "-insecure"
		}
	}
	return fmt.Sprintf("%s-%s-%s%s", o.Vendor, strings.Join(s, "+"), o.InputTemporality, lb)
}

var secretLike = regexp.MustCompile(`(?im)^\s*(key|token|authorization|api-key):\s*['"]?([^$'"\s{][^'"\s]*)`)

func checkRefs(t *testing.T, label string, data []byte) config {
	t.Helper()
	var c config
	if err := yaml.Unmarshal(data, &c); err != nil {
		t.Fatalf("%s: %v", label, err)
	}
	for _, e := range c.Service.Extensions {
		if _, ok := c.Extensions[e]; !ok {
			t.Errorf("%s: extension %s not defined", label, e)
		}
	}
	usedAsExp, usedAsRecv := map[string]bool{}, map[string]bool{}
	for pn, p := range c.Service.Pipelines {
		for _, r := range p.Receivers {
			_, rec := c.Receivers[r]
			_, con := c.Connectors[r]
			if !rec && !con {
				t.Errorf("%s: %s: receiver %s not defined", label, pn, r)
			}
			usedAsRecv[r] = true
		}
		for _, x := range p.Processors {
			if _, ok := c.Processors[x]; !ok {
				t.Errorf("%s: %s: processor %s not defined", label, pn, x)
			}
		}
		if len(p.Processors) > 0 && strings.HasSuffix(pn, "/in") && p.Processors[0] != "memory_limiter" {
			t.Errorf("%s: %s: memory_limiter is not first", label, pn)
		}
		for _, e := range p.Exporters {
			_, exp := c.Exporters[e]
			_, con := c.Connectors[e]
			if !exp && !con {
				t.Errorf("%s: %s: exporter %s not defined", label, pn, e)
			}
			usedAsExp[e] = true
		}
	}
	for cn := range c.Connectors {
		if !usedAsExp[cn] || !usedAsRecv[cn] {
			t.Errorf("%s: connector %s is not used on both sides", label, cn)
		}
	}
	for en := range c.Exporters {
		if !usedAsExp[en] {
			t.Errorf("%s: exporter %s defined but unused", label, en)
		}
	}
	for _, m := range secretLike.FindAllStringSubmatch(string(data), -1) {
		if !strings.HasPrefix(m[2], "Api-Token") {
			t.Errorf("%s: literal value for %s: %q", label, m[1], m[2])
		}
	}
	return c
}

func TestMatrix(t *testing.T) {
	for _, o := range Matrix() {
		files, err := Generate(o)
		if err != nil {
			t.Fatalf("%s: %v", name(o), err)
		}
		c := checkRefs(t, name(o)+"/gateway", files["gateway.yaml"])
		for _, s := range o.Signals {
			for _, side := range []string{"/open", "/vendor"} {
				if _, ok := c.Service.Pipelines[string(s)+side]; !ok {
					t.Errorf("%s: no %s%s pipeline", name(o), s, side)
				}
			}
		}
		metrics := c.Service.Pipelines["metrics/vendor"]
		if hasMetrics := len(metrics.Receivers) > 0; hasMetrics {
			delta := o.Vendor != VendorOTLP && o.InputTemporality == "cumulative"
			if got := strings.Contains(strings.Join(metrics.Processors, ","), "cumulativetodelta"); got != delta {
				t.Errorf("%s: cumulativetodelta on vendor branch = %v, want %v", name(o), got, delta)
			}
			open := c.Service.Pipelines["metrics/open"]
			if got := strings.Contains(strings.Join(open.Processors, ","), "deltatocumulative"); got != (o.InputTemporality == "delta") {
				t.Errorf("%s: deltatocumulative on open branch = %v", name(o), got)
			}
		}
		if lb, ok := files["loadbalancer.yaml"]; ok != (o.LoadBalancer != "") {
			t.Errorf("%s: loadbalancer.yaml present = %v", name(o), ok)
		} else if ok {
			checkRefs(t, name(o)+"/loadbalancer", lb)
		}
		env := string(files["collector.env.example"])
		for _, l := range strings.Split(env, "\n") {
			if l != "" && !strings.HasPrefix(l, "#") && !strings.HasSuffix(l, "=") {
				t.Errorf("%s: env example has a value: %q", name(o), l)
			}
		}
	}
}

func TestGolden(t *testing.T) {
	cases := []Options{
		{Vendor: VendorDatadog, Signals: AllSignals, InputTemporality: "cumulative", LoadBalancer: "gateway.otel.svc.cluster.local"},
		{Vendor: VendorDynatrace, Signals: []ir.Signal{ir.SignalMetrics}, InputTemporality: "delta"},
	}
	for _, o := range cases {
		files, err := Generate(o)
		if err != nil {
			t.Fatal(err)
		}
		for fn, data := range files {
			golden := filepath.Join("testdata", name(o), fn)
			if *update {
				if err := os.MkdirAll(filepath.Dir(golden), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(golden, data, 0o644); err != nil {
					t.Fatal(err)
				}
				continue
			}
			want, err := os.ReadFile(golden)
			if err != nil {
				t.Fatalf("%v (run go test ./internal/collector -update)", err)
			}
			if !bytes.Equal(data, want) {
				t.Errorf("%s differs from the golden file", golden)
			}
		}
	}
}

func TestErrors(t *testing.T) {
	for _, o := range []Options{
		{Vendor: "splunk", Signals: AllSignals},
		{Vendor: VendorDatadog},
		{Vendor: VendorDatadog, Signals: []ir.Signal{"profiles"}},
		{Vendor: VendorDatadog, Signals: AllSignals, InputTemporality: "mixed"},
		{Vendor: VendorDatadog, Signals: AllSignals, InputTemporality: "cumulative", LoadBalancer: "http://x"},
	} {
		if _, err := Generate(o); err == nil {
			t.Errorf("%+v: no error", o)
		}
	}
}

func TestSignalsOf(t *testing.T) {
	snap := ir.Snapshot{Assets: []ir.Asset{
		{Queries: []ir.Query{{Signal: ir.SignalLogs}}},
		{Panels: []ir.Panel{{Panels: []ir.Panel{{Queries: []ir.PanelQuery{{Query: ir.Query{Signal: ir.SignalMetrics}}}}}}}},
	}}
	got := SignalsOf(snap)
	if len(got) != 2 || got[0] != ir.SignalMetrics || got[1] != ir.SignalLogs {
		t.Errorf("SignalsOf = %v", got)
	}
}

// With OPSMK_COLLECTOR_MATRIX set to a directory, write every combination
// there for scripts/collector-validate.sh (otelcol validate).
func TestWriteMatrix(t *testing.T) {
	dir := os.Getenv("OPSMK_COLLECTOR_MATRIX")
	if dir == "" {
		t.Skip("set OPSMK_COLLECTOR_MATRIX to write the matrix")
	}
	for _, o := range Matrix() {
		files, err := Generate(o)
		if err != nil {
			t.Fatal(err)
		}
		for fn, data := range files {
			p := filepath.Join(dir, name(o), fn)
			if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, data, 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// The two tiers' transports always match: TLS receivers on the gateway with
// CA-verifying exporters on the load balancer, or plaintext on both.
func TestTierTLSMatches(t *testing.T) {
	for _, mode := range []string{"", TierTLS, TierInsecure} {
		files, err := Generate(Options{Vendor: "datadog", Signals: AllSignals, LoadBalancer: "gw.example", TierTLS: mode})
		if err != nil {
			t.Fatal(err)
		}
		var gw, lb map[string]any
		if err := yaml.Unmarshal(files["gateway.yaml"], &gw); err != nil {
			t.Fatal(err)
		}
		if err := yaml.Unmarshal(files["loadbalancer.yaml"], &lb); err != nil {
			t.Fatal(err)
		}
		secure := mode != TierInsecure
		protos := gw["receivers"].(map[string]any)["otlp"].(map[string]any)["protocols"].(map[string]any)
		for name, p := range protos {
			_, hasTLS := p.(map[string]any)["tls"]
			if hasTLS != secure {
				t.Errorf("mode %q: gateway %s receiver tls=%v", mode, name, hasTLS)
			}
		}
		for name, e := range lb["exporters"].(map[string]any) {
			em := e.(map[string]any)
			tls, _ := em["tls"].(map[string]any)
			if proto, ok := em["protocol"].(map[string]any); ok {
				tls, _ = proto["otlp"].(map[string]any)["tls"].(map[string]any)
			}
			if tls == nil {
				t.Errorf("mode %q: exporter %s has no tls block", mode, name)
				continue
			}
			if insecure, _ := tls["insecure"].(bool); insecure == secure {
				t.Errorf("mode %q: exporter %s insecure=%v", mode, name, insecure)
			}
			if secure && tls["ca_file"] == nil {
				t.Errorf("mode %q: exporter %s verifies with no CA", mode, name)
			}
		}
	}
	// Without a load balancer the gateway receivers are unchanged.
	files, _ := Generate(Options{Vendor: "datadog", Signals: AllSignals})
	if strings.Contains(string(files["gateway.yaml"]), "cert_file") {
		t.Error("gateway without a load balancer has TLS receivers")
	}
	if _, err := Generate(Options{Vendor: "datadog", Signals: AllSignals, LoadBalancer: "gw", TierTLS: "mtls"}); err == nil {
		t.Error("unknown tier TLS accepted")
	}
}
