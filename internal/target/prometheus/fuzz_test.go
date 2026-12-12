package prometheus

import (
	"testing"

	"github.com/opsmastery/migration-kit/internal/lang"
)

// FuzzParseTranslate feeds arbitrary query text through the Datadog parser
// and the PromQL writer: neither may panic, and a query the writer does not
// grade manual must parse as PromQL. go test runs the seeds; run it longer
// with: go test -run '^$' -fuzz FuzzParseTranslate ./internal/target/prometheus
func FuzzParseTranslate(f *testing.F) {
	for _, s := range []string{
		"avg:system.cpu.user{host:a,!env:prod} by {host}",
		"sum:trace.http.request.hits{service:web}.as_count().rollup(sum, 60)",
		"max:k8s.pod.cpu{kube_namespace:pay*,pod:$pod} by {pod}.fill(zero)",
		"per_second(sum:x{a:b,c:d}) / 2 + abs(min:y{*})",
		"avg00{0:0*0000000\x810}", // invalid UTF-8 in a wildcard value: once a panic
	} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, q string) {
		e, err := lang.ParseDatadogQuery(q)
		if err != nil || e == nil {
			return
		}
		out, _, g, err := Translate(e, Options{})
		if err == nil && g != "manual" && out != "" {
			if _, perr := ParsePromQL(out); perr != nil {
				t.Fatalf("%q translated to invalid PromQL %q: %v", q, out, perr)
			}
		}
	})
}
