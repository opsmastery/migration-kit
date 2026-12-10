// Package collector generates the gateway OpenTelemetry Collector
// configuration for the dual-write window: one intake per signal, one
// pipeline and persistent queue per backend, and the temporality each
// backend needs (ADR 0003). See docs/design/collector-config.md.
package collector

import (
	"bytes"
	"fmt"
	"path"
	"slices"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/ir"
)

// Vendors the generator writes a vendor branch for.
const (
	VendorDatadog   = "datadog"
	VendorNewRelic  = "newrelic"
	VendorDynatrace = "dynatrace"
	VendorOTLP      = "otlp"
)

// Vendors lists the supported vendors.
var Vendors = []string{VendorDatadog, VendorNewRelic, VendorDynatrace, VendorOTLP}

// AllSignals in pipeline order.
var AllSignals = []ir.Signal{ir.SignalMetrics, ir.SignalLogs, ir.SignalTraces}

// Options configure the generated files.
type Options struct {
	Vendor           string
	Signals          []ir.Signal
	InputTemporality string // "cumulative" (default) or "delta"
	QueueDir         string // default /var/lib/otelcol
	LoadBalancer     string // DNS name of the gateway tier; empty: no load-balancer file
	// TierTLS is the transport between loadbalancer.yaml and the gateways,
	// set on both tiers so they always agree: "tls" (default) has the
	// gateway's OTLP receivers serve a certificate that the load-balancer
	// exporters verify against a CA; "insecure" is plaintext on both.
	// Only used with LoadBalancer.
	TierTLS string
}

// Tier transports.
const (
	TierTLS      = "tls"
	TierInsecure = "insecure"
)

// Files are the generated files, by name.
type Files map[string][]byte

// SignalsOf returns the signals an estate's queries read, in pipeline order.
func SignalsOf(snap ir.Snapshot) []ir.Signal {
	seen := map[ir.Signal]bool{}
	var walk func([]ir.Panel)
	walk = func(ps []ir.Panel) {
		for _, p := range ps {
			for _, q := range p.Queries {
				seen[q.Query.Signal] = true
			}
			walk(p.Panels)
		}
	}
	for _, a := range snap.Assets {
		for _, q := range a.Queries {
			seen[q.Signal] = true
		}
		walk(a.Panels)
	}
	var out []ir.Signal
	for _, s := range AllSignals {
		if seen[s] {
			out = append(out, s)
		}
	}
	return out
}

// Generate writes gateway.yaml, collector.env.example and, with a load
// balancer, loadbalancer.yaml.
func Generate(o Options) (Files, error) {
	if !slices.Contains(Vendors, o.Vendor) {
		return nil, fmt.Errorf("collector: unknown vendor %q (want one of %s)", o.Vendor, strings.Join(Vendors, ", "))
	}
	if len(o.Signals) == 0 {
		return nil, fmt.Errorf("collector: no signals to route")
	}
	for _, s := range o.Signals {
		if !slices.Contains(AllSignals, s) {
			return nil, fmt.Errorf("collector: unknown signal %q", s)
		}
	}
	switch o.InputTemporality {
	case "":
		o.InputTemporality = "cumulative"
	case "cumulative", "delta":
	default:
		return nil, fmt.Errorf("collector: input temporality %q (want cumulative or delta)", o.InputTemporality)
	}
	if o.QueueDir == "" {
		o.QueueDir = "/var/lib/otelcol"
	}
	if o.LoadBalancer != "" && strings.ContainsAny(o.LoadBalancer, " /:@?#${}") {
		return nil, fmt.Errorf("collector: load balancer %q must be a DNS name", o.LoadBalancer)
	}
	switch o.TierTLS {
	case "":
		o.TierTLS = TierTLS
	case TierTLS, TierInsecure:
	default:
		return nil, fmt.Errorf("collector: tier TLS %q (want %s or %s)", o.TierTLS, TierTLS, TierInsecure)
	}
	g := &gen{o: o, env: map[string]string{}}
	files := Files{}
	gw, err := g.gateway()
	if err != nil {
		return nil, err
	}
	files["gateway.yaml"] = gw
	if o.LoadBalancer != "" {
		lb, err := g.loadBalancer()
		if err != nil {
			return nil, err
		}
		files["loadbalancer.yaml"] = lb
	}
	files["collector.env.example"] = g.envExample()
	return files, nil
}

type gen struct {
	o   Options
	env map[string]string // env var -> what it is
}

type m = map[string]any

func (g *gen) has(s ir.Signal) bool { return slices.Contains(g.o.Signals, s) }

// ref records an environment variable and returns its reference.
func (g *gen) ref(name, what, def string) string {
	g.env[name] = what
	if def != "" {
		return "${env:" + name + ":-" + def + "}"
	}
	return "${env:" + name + "}"
}

// vendorDelta: the vendor prefers or requires delta (ADR 0003).
func (g *gen) vendorDelta() bool {
	return g.o.Vendor != VendorOTLP && g.o.InputTemporality == "cumulative"
}

func (g *gen) openCumulative() bool { return g.o.InputTemporality == "delta" }

func (g *gen) ddConnector() bool { return g.o.Vendor == VendorDatadog && g.has(ir.SignalTraces) }

func (g *gen) vendorExporter() string {
	if g.o.Vendor == VendorDatadog {
		return "datadog"
	}
	return "otlphttp/vendor"
}

func queue(storage string) m {
	return m{"enabled": true, "storage": storage}
}

func (g *gen) gateway() ([]byte, error) {
	processors := m{
		"memory_limiter": m{"check_interval": "1s", "limit_percentage": 80, "spike_limit_percentage": 20},
		"batch":          m{},
	}
	if g.has(ir.SignalMetrics) && g.vendorDelta() {
		processors["cumulativetodelta"] = m{}
	}
	if g.has(ir.SignalMetrics) && g.openCumulative() {
		processors["deltatocumulative"] = m{}
	}
	connectors := m{}
	exporters := m{}
	pipelines := m{}
	for _, s := range g.o.Signals {
		sig := string(s)
		connectors["forward/"+sig+"-open"] = m{}
		connectors["forward/"+sig+"-vendor"] = m{}
		exporters["otlphttp/"+sig+"-open"] = m{
			sig + "_endpoint": g.ref("OPEN_"+strings.ToUpper(sig)+"_ENDPOINT", "open backend OTLP/HTTP "+sig+" URL (for example Mimir /otlp/v1/metrics, Loki /otlp/v1/logs, Tempo /v1/traces)", ""),
			"sending_queue":   queue("file_storage/open"),
		}
		pipelines[sig+"/in"] = m{
			"receivers":  []string{"otlp"},
			"processors": []string{"memory_limiter"},
			"exporters":  []string{"forward/" + sig + "-open", "forward/" + sig + "-vendor"},
		}
		openProc := []string{"batch"}
		vendorProc := []string{"batch"}
		if s == ir.SignalMetrics && g.openCumulative() {
			openProc = []string{"deltatocumulative", "batch"}
		}
		if s == ir.SignalMetrics && g.vendorDelta() {
			vendorProc = []string{"cumulativetodelta", "batch"}
		}
		pipelines[sig+"/open"] = m{
			"receivers":  []string{"forward/" + sig + "-open"},
			"processors": openProc,
			"exporters":  []string{"otlphttp/" + sig + "-open"},
		}
		vendorRecv := []string{"forward/" + sig + "-vendor"}
		vendorExp := []string{g.vendorExporter()}
		if g.ddConnector() {
			if s == ir.SignalTraces {
				vendorExp = append(vendorExp, "datadog/connector")
			}
			if s == ir.SignalMetrics {
				vendorRecv = append(vendorRecv, "datadog/connector")
			}
		}
		pipelines[sig+"/vendor"] = m{
			"receivers":  vendorRecv,
			"processors": vendorProc,
			"exporters":  vendorExp,
		}
	}
	if g.ddConnector() {
		connectors["datadog/connector"] = m{}
		if !g.has(ir.SignalMetrics) {
			// The connector's trace metrics still need a metrics pipeline.
			pipelines["metrics/vendor-apm"] = m{
				"receivers":  []string{"datadog/connector"},
				"processors": []string{"batch"},
				"exporters":  []string{"datadog"},
			}
		}
	}
	exporters[g.vendorExporter()] = g.vendorExporterConfig()

	extensions := m{
		"health_check":        m{"endpoint": "0.0.0.0:13133"},
		"file_storage/open":   m{"directory": path.Join(g.o.QueueDir, "queue-open"), "create_directory": true},
		"file_storage/vendor": m{"directory": path.Join(g.o.QueueDir, "queue-vendor"), "create_directory": true},
	}
	grpcIn, httpIn := m{"endpoint": "0.0.0.0:4317"}, m{"endpoint": "0.0.0.0:4318"}
	if g.o.LoadBalancer != "" && g.o.TierTLS == TierTLS {
		// Behind loadbalancer.yaml, whose exporters verify this
		// certificate: the two tiers' transports match.
		srv := func() m {
			return m{
				"cert_file": g.ref("OTEL_GATEWAY_TLS_CERT_FILE", "gateway.yaml: the gateway's TLS certificate (PEM), valid for "+g.o.LoadBalancer, ""),
				"key_file":  g.ref("OTEL_GATEWAY_TLS_KEY_FILE", "gateway.yaml: the private key of that certificate (PEM)", ""),
			}
		}
		grpcIn["tls"], httpIn["tls"] = srv(), srv()
	}
	cfg := m{
		"receivers":  m{"otlp": m{"protocols": m{"grpc": grpcIn, "http": httpIn}}},
		"processors": processors,
		"connectors": connectors,
		"exporters":  exporters,
		"extensions": extensions,
		"service": m{
			"extensions": []string{"health_check", "file_storage/open", "file_storage/vendor"},
			"telemetry": m{"metrics": m{
				"level":   "normal",
				"readers": []any{m{"pull": m{"exporter": m{"prometheus": m{"host": "0.0.0.0", "port": 8888}}}}},
			}},
			"pipelines": pipelines,
		},
	}
	return render(g.gatewayHeader(), cfg)
}

func (g *gen) vendorExporterConfig() m {
	switch g.o.Vendor {
	case VendorDatadog:
		return m{
			"api": m{
				"key":  g.ref("DD_API_KEY", "Datadog API key (ingest)", ""),
				"site": g.ref("DD_SITE", "Datadog site", "datadoghq.com"),
			},
			"sending_queue": queue("file_storage/vendor"),
		}
	case VendorNewRelic:
		return m{
			"endpoint":      g.ref("NEW_RELIC_OTLP_ENDPOINT", "New Relic OTLP endpoint (https://otlp.eu01.nr-data.net in the EU)", "https://otlp.nr-data.net"),
			"headers":       m{"api-key": g.ref("NEW_RELIC_LICENSE_KEY", "New Relic license (ingest) key", "")},
			"sending_queue": queue("file_storage/vendor"),
		}
	case VendorDynatrace:
		return m{
			"endpoint":      g.ref("DT_ENDPOINT", "Dynatrace environment URL, for example https://<id>.live.dynatrace.com", "") + "/api/v2/otlp",
			"headers":       m{"Authorization": "Api-Token " + g.ref("DT_API_TOKEN", "Dynatrace access token with the ingest scopes", "")},
			"sending_queue": queue("file_storage/vendor"),
		}
	default:
		return m{
			"endpoint":      g.ref("VENDOR_OTLP_ENDPOINT", "the current backend's OTLP/HTTP base URL", ""),
			"headers":       m{"authorization": g.ref("VENDOR_OTLP_AUTHORIZATION", "the current backend's authorization header value", "")},
			"sending_queue": queue("file_storage/vendor"),
		}
	}
}

func (g *gen) gatewayHeader() string {
	var b strings.Builder
	sigs := make([]string, len(g.o.Signals))
	for i, s := range g.o.Signals {
		sigs[i] = string(s)
	}
	fmt.Fprintf(&b, "# Generated by opsmk collector-config: dual-write gateway, %s -> %s and the open backend.\n", strings.Join(sigs, ", "), g.o.Vendor)
	b.WriteString("# Shape: <signal>/in fans out through forward connectors to <signal>/open and\n")
	b.WriteString("# <signal>/vendor, each with its own exporter and persistent queue, so one slow\n")
	b.WriteString("# backend cannot starve the other (docs/design/collector-config.md, ADR 0003).\n")
	b.WriteString("# Endpoints and keys come from the environment: see collector.env.example.\n")
	b.WriteString("# Validate: otelcol-contrib validate --config=gateway.yaml\n")
	if g.has(ir.SignalMetrics) && g.vendorDelta() {
		b.WriteString("#\n# Temporality: the SDKs send cumulative; the vendor branch converts to delta\n")
		b.WriteString("# (cumulativetodelta). Histogram min and max are lost in that conversion.\n")
	}
	if g.has(ir.SignalMetrics) && g.openCumulative() {
		b.WriteString("#\n# Temporality: the SDKs send delta; the open branch converts to cumulative\n")
		b.WriteString("# (deltatocumulative), which Prometheus-compatible stores need.\n")
	}
	if g.has(ir.SignalMetrics) && (g.vendorDelta() || g.openCumulative()) {
		b.WriteString("# The conversion is stateful: every point of a series must reach the same\n")
		b.WriteString("# gateway instance. Run more than one only behind loadbalancer.yaml\n")
		b.WriteString("# (opsmk collector-config --load-balancer), which routes by stream.\n")
	}
	if g.has(ir.SignalTraces) {
		b.WriteString("#\n# Tail sampling, if used, goes in traces/in before the split so both backends\n")
		b.WriteString("# keep the same traces; behind the load balancer whole traces reach one instance.\n")
	}
	if g.ddConnector() {
		b.WriteString("# datadog/connector computes APM trace metrics from the vendor trace branch;\n")
		b.WriteString("# they differ from the Datadog Agent's, so panels on them are graded approximate.\n")
	}
	return b.String()
}

func (g *gen) loadBalancer() ([]byte, error) {
	exporters := m{}
	pipelines := m{}
	resolver := func() m {
		return m{"dns": m{"hostname": g.o.LoadBalancer, "port": "4317"}}
	}
	// The client side of the tier transport, matching gateway.yaml.
	tlsClient := func() m {
		if g.o.TierTLS == TierInsecure {
			return m{"insecure": true}
		}
		return m{"ca_file": g.ref("OTEL_GATEWAY_TLS_CA_FILE", "loadbalancer.yaml: the CA that signed the gateways' certificate (PEM)", "")}
	}
	otlp := func() m { return m{"otlp": m{"tls": tlsClient()}} }
	for _, s := range g.o.Signals {
		sig := string(s)
		var exp string
		switch s {
		case ir.SignalMetrics:
			exp = "loadbalancing/metrics"
			exporters[exp] = m{"routing_key": "streamID", "protocol": otlp(), "resolver": resolver()}
		case ir.SignalTraces:
			exp = "loadbalancing/traces"
			exporters[exp] = m{"routing_key": "traceID", "protocol": otlp(), "resolver": resolver()}
		default:
			exp = "otlp/" + sig
			exporters[exp] = m{"endpoint": "dns:///" + g.o.LoadBalancer + ":4317", "balancer_name": "round_robin", "tls": tlsClient()}
		}
		pipelines[sig] = m{
			"receivers":  []string{"otlp"},
			"processors": []string{"memory_limiter"},
			"exporters":  []string{exp},
		}
	}
	cfg := m{
		"receivers": m{"otlp": m{"protocols": m{
			"grpc": m{"endpoint": "0.0.0.0:4317"},
			"http": m{"endpoint": "0.0.0.0:4318"},
		}}},
		"processors": m{"memory_limiter": m{"check_interval": "1s", "limit_percentage": 80, "spike_limit_percentage": 20}},
		"exporters":  exporters,
		"extensions": m{"health_check": m{"endpoint": "0.0.0.0:13133"}},
		"service": m{
			"extensions": []string{"health_check"},
			"pipelines":  pipelines,
		},
	}
	header := "# Generated by opsmk collector-config: load-balancing tier in front of the\n" +
		"# dual-write gateways at " + g.o.LoadBalancer + " (a DNS name resolving to every gateway).\n" +
		"# Metrics route by stream, so delta conversion sees every point of a series on\n" +
		"# one gateway; traces route by trace ID, so tail sampling sees whole traces.\n" +
		"# Logs need no affinity and are spread round-robin.\n" +
		tierNote(g.o.TierTLS)
	return render(header, cfg)
}

func (g *gen) envExample() []byte {
	var b strings.Builder
	b.WriteString("# Environment for the generated configs (names only: set the values in your secret store).\n")
	names := make([]string, 0, len(g.env))
	for n := range g.env {
		names = append(names, n)
	}
	sort.Strings(names)
	for _, n := range names {
		fmt.Fprintf(&b, "# %s\n%s=\n", g.env[n], n)
	}
	return []byte(b.String())
}

func render(header string, cfg m) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString(header)
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(cfg); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

func tierNote(t string) string {
	if t == TierInsecure {
		return "# Tier transport: plaintext (--tier-tls insecure), in gateway.yaml too. Use\n" +
			"# it only on a network you trust, such as inside one cluster.\n"
	}
	return "# Tier transport: TLS (--tier-tls tls). gateway.yaml's receivers serve the\n" +
		"# certificate in OTEL_GATEWAY_TLS_CERT_FILE; these exporters verify it with\n" +
		"# OTEL_GATEWAY_TLS_CA_FILE. The certificate must name the gateway DNS name.\n"
}
