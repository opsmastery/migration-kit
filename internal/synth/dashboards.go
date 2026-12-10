package synth

import "fmt"

// Dashboard is a dashboard in the shape POST /api/v1/dashboard accepts and
// GET /api/v1/dashboard/{id} returns (without server-set fields).
type Dashboard struct {
	Title             string           `json:"title"`
	Description       string           `json:"description,omitempty"`
	LayoutType        string           `json:"layout_type"`
	TemplateVariables []map[string]any `json:"template_variables,omitempty"`
	Widgets           []map[string]any `json:"widgets"`
}

var services = []string{"frontend", "checkout", "cart", "payment", "search", "recommendation", "shipping", "ad"}

// Dashboards builds n dashboards deterministically. Each has three to five
// widgets mixing the request styles a reader must handle: classic "q"
// requests, formula queries, a scalar query value, a toplist and, on some, a
// note with no query. A smaller n gives a prefix.
func Dashboards(n int) []Dashboard {
	out := make([]Dashboard, 0, n)
	for i := 0; i < n; i++ {
		svc := services[i%len(services)]
		team := teams[i%len(teams)]
		g := gauges[(i/2)%len(gauges)]
		c := counters[(i/3)%len(counters)]
		by := []string{" by {host}", " by {service}", ""}[i%3]

		widgets := []map[string]any{
			definition(map[string]any{
				"type":  "timeseries",
				"title": g.name + " by host",
				"requests": []map[string]any{{
					"q":            fmt.Sprintf("avg:%s{$env}%s", g.name, by),
					"display_type": "line",
				}},
			}),
			definition(map[string]any{
				"type":  "timeseries",
				"title": svc + " error ratio",
				"requests": []map[string]any{{
					"queries": []map[string]any{
						metricQuery("a", fmt.Sprintf("sum:trace.http.request.errors{service:%s,$env}.as_count()", svc)),
						metricQuery("b", fmt.Sprintf("sum:trace.http.request.hits{service:%s,$env}.as_count()", svc)),
					},
					"formulas":        []map[string]any{{"formula": "100 * a / b"}},
					"response_format": "timeseries",
					"display_type":    "line",
				}},
			}),
			definition(map[string]any{
				"type":  "query_value",
				"title": c.name + " rate",
				"requests": []map[string]any{{
					"q":          fmt.Sprintf("sum:%s{service:%s,$env}.as_rate()", c.name, svc),
					"aggregator": "avg",
				}},
				"precision": 2,
			}),
		}
		if i%2 == 0 {
			widgets = append(widgets, definition(map[string]any{
				"type":  "toplist",
				"title": "Busiest " + team + " hosts",
				"requests": []map[string]any{{
					"q": fmt.Sprintf("top(avg:%s{$env} by {host}, 10, 'mean', 'desc')", g.name),
				}},
			}))
		}
		if i%3 == 0 {
			widgets = append(widgets, definition(map[string]any{
				"type":    "note",
				"content": "Synthetic dashboard for the opsmk test estate.",
			}))
		}

		out = append(out, Dashboard{
			Title:       fmt.Sprintf("[%s] %s service overview (%d)", team, svc, i),
			Description: "Synthetic dashboard for the opsmk test estate.",
			LayoutType:  "ordered",
			TemplateVariables: []map[string]any{
				{"name": "env", "prefix": "env", "available_values": []string{}, "default": "prod"},
			},
			Widgets: widgets,
		})
	}
	return out
}

func definition(d map[string]any) map[string]any { return map[string]any{"definition": d} }

func metricQuery(name, q string) map[string]any {
	return map[string]any{"name": name, "data_source": "metrics", "query": q}
}

// SLO is a metric SLO in the shape POST /api/v1/slo accepts.
type SLO struct {
	Name        string      `json:"name"`
	Description string      `json:"description,omitempty"`
	Type        string      `json:"type"`
	Query       SLOQuery    `json:"query"`
	Tags        []string    `json:"tags"`
	Thresholds  []Threshold `json:"thresholds"`
}

// SLOQuery is a metric SLO's good-events and total-events queries.
type SLOQuery struct {
	Numerator   string `json:"numerator"`
	Denominator string `json:"denominator"`
}

// Threshold is an SLO target over a timeframe (7d, 30d or 90d).
type Threshold struct {
	Timeframe string   `json:"timeframe"`
	Target    float64  `json:"target"`
	Warning   *float64 `json:"warning,omitempty"`
}

// SLOs builds n metric SLOs deterministically: request success ratios per
// service, with varied targets and timeframes. A smaller n gives a prefix.
func SLOs(n int) []SLO {
	targets := []float64{99, 99.5, 99.9}
	timeframes := []string{"7d", "30d", "90d"}
	out := make([]SLO, 0, n)
	for i := 0; i < n; i++ {
		svc := services[i%len(services)]
		team := teams[i%len(teams)]
		scope := fmt.Sprintf("service:%s,env:prod", svc)
		target := targets[(i/2)%len(targets)]
		th := Threshold{Timeframe: timeframes[i%len(timeframes)], Target: target}
		if i%2 == 0 {
			w := target + (100-target)/2
			th.Warning = &w
		}
		out = append(out, SLO{
			Name:        fmt.Sprintf("[%s] %s request success (%d)", team, svc, i),
			Description: "Synthetic SLO for the opsmk test estate.",
			Type:        "metric",
			Query: SLOQuery{
				Numerator:   fmt.Sprintf("sum:trace.http.request.hits{%s}.as_count() - sum:trace.http.request.errors{%s}.as_count()", scope, scope),
				Denominator: fmt.Sprintf("sum:trace.http.request.hits{%s}.as_count()", scope),
			},
			Tags:       []string{"team:" + team, "service:" + svc, "corpus:synthetic"},
			Thresholds: []Threshold{th},
		})
	}
	return out
}
