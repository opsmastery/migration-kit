// Package target holds one writer per output format: Prometheus alerting
// rules, Perses dashboards, Grafana JSON, OpenSLO and Alertmanager routes.
// Each consumes ir assets and its output is validated by the standard's own
// tooling (promtool, percli, oslo). Milestones M1, M2.
//
// Implemented: prometheus (alerting rules from Datadog monitors, M1). The
// others are not implemented yet; see docs/limitations.md.
package target
