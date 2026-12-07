// Package target holds one writer per output format: Prometheus alerting
// rules, Perses dashboards, Grafana JSON, OpenSLO and Alertmanager routes.
// Each consumes ir assets and its output is validated by the standard's own
// tooling (promtool, percli, oslo). Milestones M1, M2.
//
// Not implemented yet; see docs/PLAN.md.
package target
