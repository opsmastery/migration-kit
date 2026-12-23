// Package source holds one reader per source system (datadog, newrelic,
// dynatrace, splunk, grafana, prometheus, zabbix, nagios, kibana). Each
// reads through documented, customer-authorized APIs, read-only, and emits
// an ir.Snapshot. Milestones M1 (datadog, grafana), M5, M6.
//
// Built: datadog, and dynatrace (extract only). See docs/PLAN.md.
package source
