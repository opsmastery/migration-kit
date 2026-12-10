# Writes a synthetic Datadog estate modeled on the OpenTelemetry demo app.
# All names and values are invented. No customer data.
import json, os, sys
out = sys.argv[1]
wid = [1000]
def W(defn, layout=None):
    wid[0] += 1
    w = {"id": wid[0], "definition": defn}
    if layout: w["layout"] = dict(zip(["x","y","width","height"], layout))
    return w
def ts(title, q=None, requests=None, **kw):
    d = {"type": "timeseries", "title": title, "requests": requests or [{"q": q, "display_type": "line"}]}
    d.update(kw); return d
def newreq(queries, formulas, **kw):
    r = {"queries": queries, "formulas": formulas, "response_format": "timeseries"}; r.update(kw); return r
def mq(name, q): return {"name": name, "data_source": "metrics", "query": q}
tv = [{"name": "env", "prefix": "env", "default": "prod"}, {"name": "service", "prefix": "service", "defaults": ["*"]}]

dashboards = []
dashboards.append({"id": "otd-ovr-001", "title": "OTel Demo: Overview", "description": "Service health for the Astronomy Shop demo.",
  "layout_type": "ordered", "template_variables": tv, "widgets": [
  W({"type": "note", "content": "## Astronomy Shop\nOwned by the platform team. Synthetic fixture.", "background_color": "white"}, [0,0,4,2]),
  W(ts("CPU by host", "avg:system.cpu.user{$env} by {host}", markers=[{"value": "y = 80", "display_type": "warning dashed"}, {"value": "y = 95", "display_type": "error dashed"}], yaxis={"min": "0", "max": "100", "scale": "linear"}), [4,0,8,2]),
  W({"type": "query_value", "title": "Checkout error rate", "precision": 2, "requests": [newreq(
      [mq("a", "sum:trace.grpc.server.errors{service:checkout,$env}.as_count()"), mq("b", "sum:trace.grpc.server.hits{service:checkout,$env}.as_count()")],
      [{"formula": "a / b * 100", "number_format": {"unit": {"type": "canonical_unit", "unit_name": "percent"}}}],
      conditional_formats=[{"comparator": ">", "value": 1, "palette": "white_on_yellow"}, {"comparator": ">", "value": 5, "palette": "white_on_red"}], response_format="scalar")]}, [0,2,3,2]),
  W({"type": "toplist", "title": "Busiest services", "requests": [{"q": "top(sum:trace.http.request.hits{$env} by {service}.as_rate(), 10, 'mean', 'desc')"}]}, [3,2,3,2]),
  W({"type": "query_table", "title": "Memory by host", "requests": [{"q": "avg:system.mem.used{$env} by {host}", "aggregator": "avg", "alias": "used"}, {"q": "avg:system.mem.total{$env} by {host}", "aggregator": "avg", "alias": "total"}]}, [6,2,6,2]),
  W({"type": "group", "title": "Cart service", "layout_type": "ordered", "widgets": [
     W(ts("Cart request rate", requests=[newreq([mq("a", "sum:trace.grpc.server.hits{service:cart,$env}.as_rate()")], [{"formula": "a", "alias": "req/s"}])]), [0,0,6,2]),
     W(ts("Cart error ratio", requests=[newreq([mq("a", "sum:trace.grpc.server.errors{service:cart}.as_count()"), mq("b", "sum:trace.grpc.server.hits{service:cart}.as_count()")], [{"formula": "100 * a / b"}])]), [6,0,6,2]),
     W({"type": "heatmap", "title": "Valkey command latency", "requests": [{"q": "avg:valkey.command.latency{service:cart} by {command}"}]}, [0,2,12,2]),
  ]}, [0,4,12,5]),
  W({"type": "free_text", "text": "Dashboards migrated by omk carry a fidelity note on every panel.", "font_size": "14"}, [0,9,12,1]),
]})

dashboards.append({"id": "otd-apm-002", "title": "OTel Demo: Frontend APM", "layout_type": "ordered", "template_variables": tv[:1], "widgets": [
  W({"type": "trace_service", "title": "frontend", "service": "frontend", "env": "prod", "span_name": "http.request", "show_hits": True, "show_errors": True, "show_latency": True}, [0,0,12,3]),
  W(ts("Requests and errors", requests=[newreq([mq("a", "sum:trace.http.request.hits{service:frontend,$env} by {resource_name}.as_rate()")], [{"formula": "a"}]),
                                         newreq([mq("b", "sum:trace.http.request.errors{service:frontend,$env} by {resource_name}.as_rate()")], [{"formula": "b"}])]), [0,3,6,2]),
  W({"type": "distribution", "title": "Frontend latency", "requests": [{"q": "p95:trace.http.request{service:frontend,$env}"}]}, [6,3,6,2]),
  W({"type": "slo", "title": "Checkout availability", "slo_id": "a1b2c3d4e5f60718293a4b5c6d7e8f90", "view_type": "detail", "time_windows": ["30d"]}, [0,5,4,2]),
  W({"type": "alert_graph", "title": "Frontend error rate alert", "alert_id": "300003", "viz_type": "timeseries"}, [4,5,8,2]),
]})

dashboards.append({"id": "otd-log-003", "title": "OTel Demo: Logs and traces", "layout_type": "ordered", "widgets": [
  W({"type": "log_stream", "title": "Checkout errors", "query": "service:checkout status:error", "indexes": ["*"], "columns": ["host", "service"]}, [0,0,12,3]),
  W(ts("Errors by service", requests=[newreq([{"name": "a", "data_source": "logs", "search": {"query": "status:error"}, "compute": {"aggregation": "count"}, "group_by": [{"facet": "service"}], "indexes": ["*"]}], [{"formula": "a"}])]), [0,3,6,2]),
  W({"type": "query_value", "title": "Payment p95 duration (logs)", "requests": [newreq([{"name": "a", "data_source": "logs", "search": {"query": "service:payment"}, "compute": {"aggregation": "pc95", "metric": "@duration"}, "indexes": ["*"]}], [{"formula": "a"}], response_format="scalar")]}, [6,3,3,2]),
  W({"type": "query_value", "title": "Slow spans (indexed)", "requests": [newreq([{"name": "a", "data_source": "spans", "search": {"query": "service:frontend @duration:>1s"}, "compute": {"aggregation": "count"}}], [{"formula": "a"}], response_format="scalar")]}, [9,3,3,2]),
  W({"type": "event_stream", "title": "Deploy events", "query": "sources:github tags:service:frontend", "event_size": "s"}, [0,5,6,2]),
  W({"type": "manage_status", "title": "Monitor status", "query": "tag:team:platform", "summary_type": "monitors"}, [6,5,6,2]),
]})

dashboards.append({"id": "otd-inf-004", "title": "OTel Demo: Infrastructure", "layout_type": "free", "widgets": [
  W({"type": "hostmap", "title": "Hosts by CPU", "requests": {"fill": {"q": "avg:system.cpu.user{*} by {host}"}}, "node_type": "host"}, [0,0,47,15]),
  W(ts("Load by host", "avg:system.load.1{*} by {host}, avg:system.load.5{*} by {host}"), [48,0,47,15]),
  W({"type": "query_value", "title": "Disk in use", "custom_unit": "%", "requests": [{"q": "max:system.disk.in_use{*}", "aggregator": "max"}]}, [0,16,23,15]),
  W(ts("Network in", "sum:system.net.bytes_rcvd{*} by {host}"), [24,16,47,15]),
  W({"type": "image", "url": "https://example.com/architecture.png", "sizing": "contain"}, [72,16,23,15]),
  W({"type": "iframe", "url": "https://example.com/status"}, [0,32,47,20]),
  W({"type": "geomap", "title": "Shoppers by country", "requests": [{"q": "sum:app.frontend.sessions{*} by {country}"}]}, [48,32,47,20]),
  W(ts("Pod restarts", "sum:kubernetes.containers.restarts{kube_namespace:otel-demo} by {pod_name}"), [0,53,95,15]),
]})

dashboards.append({"id": "otd-biz-005", "title": "OTel Demo: Business KPIs", "layout_type": "ordered", "widgets": [
  W(ts("Orders (with anomaly bands)", "anomalies(sum:app.checkout.orders{env:prod}.as_count(), 'agile', 2)")),
  W(ts("Orders forecast", "forecast(sum:app.checkout.orders{env:prod}.as_count(), 'linear', 1)")),
  W({"type": "query_value", "title": "Orders today", "requests": [{"q": "sum:app.checkout.orders{env:prod}.as_count().rollup(sum, 86400)", "aggregator": "sum"}]}),
  W(ts("Orders vs last week", "sum:app.checkout.orders{env:prod}.as_count(), week_before(sum:app.checkout.orders{env:prod}.as_count())")),
  W(ts("Smoothed ad requests", "ewma_10(sum:app.ad.requests{*} by {ad_type}.as_rate())")),
  W({"type": "funnel", "title": "Checkout funnel", "requests": [{"query": {"data_source": "rum", "query_string": "@type:view"}, "request_type": "funnel"}]}),
  W({"type": "topology_map", "title": "Service map", "requests": [{"query": {"data_source": "service_map", "service": "frontend"}, "request_type": "topology"}]}),
  W({"type": "alert_value", "title": "CPU alert value", "alert_id": "300001", "precision": 1}),
]})

def mon(id, name, typ, query, crit=None, warn=None, tags=(), msg="", nodata=False, **opts):
    o = {"thresholds": {}, "notify_no_data": nodata}
    if crit is not None: o["thresholds"]["critical"] = crit
    if warn is not None: o["thresholds"]["warning"] = warn
    o.update(opts)
    return {"id": id, "name": name, "type": typ, "query": query, "message": msg, "tags": list(tags), "options": o, "priority": None}
monitors = [
  mon(300001, "High CPU on {{host.name}}", "metric alert", "avg(last_5m):avg:system.cpu.user{env:prod} by {host} > 90", 90, 80, ["team:platform", "env:prod"],
      "{{#is_alert}}CPU is {{value}} on {{host.name}}.{{/is_alert}} @slack-platform-alerts @pagerduty-platform", True, no_data_timeframe=10),
  mon(300002, "Low usable memory", "metric alert", "min(last_15m):avg:system.mem.pct_usable{env:prod} by {host} < 0.1", 0.1, 0.2, ["team:platform"], "Memory is low on {{host.name}}. @slack-platform-alerts"),
  mon(300003, "Frontend error rate above 5%", "query alert", "sum(last_10m):sum:trace.http.request.errors{service:frontend,env:prod}.as_count() / sum:trace.http.request.hits{service:frontend,env:prod}.as_count() > 0.05", 0.05, 0.02, ["team:web", "service:frontend"], "Error rate is {{value}}. @pagerduty-web"),
  mon(300004, "Checkout p95 latency", "query alert", "avg(last_5m):p95:trace.grpc.server{service:checkout,env:prod} > 0.5", 0.5, None, ["team:checkout", "service:checkout"], "p95 above {{threshold}}s. @slack-checkout"),
  mon(300005, "Order volume anomaly", "query alert", "avg(last_4h):anomalies(sum:app.checkout.orders{env:prod}.as_count(), 'agile', 2, direction='below') >= 1", 1, None, ["team:checkout"], "Orders look abnormal. @slack-checkout"),
  mon(300006, "Disk will fill within a week", "query alert", "max(next_1w):forecast(max:system.disk.in_use{env:prod} by {host,device}, 'linear', 1) >= 0.95", 0.95, None, ["team:platform"]),
  mon(300007, "Recommendation pod outlier", "query alert", "avg(last_15m):outliers(avg:kubernetes.cpu.usage.total{service:recommendation} by {pod_name}, 'DBSCAN', 3) > 0", 0, None, ["team:ml"]),
  mon(300008, "Kafka consumer lag jump", "query alert", "change(avg(last_5m),last_1h):avg:kafka.consumer_lag{service:fraud-detection} > 1000", 1000, None, ["team:data", "service:fraud-detection"]),
  mon(300009, "Cart traffic drop", "query alert", "pct_change(sum(last_10m),last_1d):sum:trace.grpc.server.hits{service:cart}.as_count() < -50", -50, None, ["team:checkout", "service:cart"]),
  mon(300010, "Disk almost full", "metric alert", "max(last_5m):max:system.disk.in_use{env:prod} by {host,device} > 0.9", 0.9, 0.8, ["team:platform"], "{{device.name}} on {{host.name}} is {{value}} full. @ops@example.com"),
  mon(300011, "Pod restart loop", "query alert", "max(last_10m):sum:kubernetes.containers.restarts{kube_namespace:otel-demo} by {pod_name} > 5", 5, None, ["team:platform"], "@slack-platform-alerts"),
  mon(300012, "Checkout error logs", "log alert", "logs(\"service:checkout status:error\").index(\"*\").rollup(\"count\").by(\"service\").last(\"5m\") > 100", 100, 50, ["team:checkout"], "Too many checkout errors. @slack-checkout"),
  mon(300013, "Payment timeouts", "log alert", "logs(\"service:payment \\\"timeout\\\"\").index(\"main\").rollup(\"count\").last(\"15m\") > 10", 10, None, ["team:payments"], "@pagerduty-payments", True),
  mon(300014, "Checkout down (composite)", "composite", "300003 && 300004", None, None, ["team:checkout"]),
  mon(300015, "Slow page loads", "rum alert", "rum(\"@type:view @view.loading_time:>3s\").rollup(\"count\").last(\"5m\") > 50", 50, None, ["team:web"]),
  mon(300016, "API key created", "audit alert", "audit(\"@action:created @asset.type:api_key\").rollup(\"count\").last(\"5m\") > 0", 0, None, ["team:security"]),
  mon(300017, "Deploy failed", "event-v2 alert", "events(\"source:github status:error\").rollup(\"count\").last(\"5m\") > 0", 0, None, ["team:platform"]),
  mon(300018, "Shop URL reachable", "service check", "\"http.can_connect\".over(\"url:https://shop.example.com\").by(\"*\").last(2).count_by_status()", 1, None, ["team:web"]),
  mon(300019, "Checkout journey test", "synthetics alert", "synthetics(\"abc-123-xyz\").over(\"*\").last(2).count_by_status()", 1, None, ["team:web"]),
  mon(300020, "Slow ad spans", "trace-analytics alert", "trace-analytics(\"service:ad @duration:>2s\").rollup(\"count\").last(\"5m\") > 20", 20, None, ["team:ads"]),
  mon(300021, "Checkout SLO burn", "slo alert", "burn_rate(\"a1b2c3d4e5f60718293a4b5c6d7e8f90\").over(\"30d\").long_window(\"1h\").short_window(\"5m\") > 14.4", 14.4, None, ["team:checkout"]),
  mon(300022, "Accounting queue backlog", "query alert", "avg(last_5m):sum:app.accounting.queue.depth{service:accounting}.rollup(max, 60) > 500", 500, 200, ["team:data", "service:accounting"], "Queue depth {{value}}. @slack-data"),
]

slos = [
  {"id": "a1b2c3d4e5f60718293a4b5c6d7e8f90", "name": "Checkout availability", "type": "metric", "description": "Share of checkout gRPC calls without errors.",
   "query": {"numerator": "sum:trace.grpc.server.hits{service:checkout,env:prod}.as_count() - sum:trace.grpc.server.errors{service:checkout,env:prod}.as_count()",
             "denominator": "sum:trace.grpc.server.hits{service:checkout,env:prod}.as_count()"},
   "thresholds": [{"target": 99.9, "timeframe": "30d", "warning": 99.95}, {"target": 99.5, "timeframe": "7d"}], "tags": ["team:checkout"]},
  {"id": "b2c3d4e5f60718293a4b5c6d7e8f90a1", "name": "Frontend fast requests", "type": "metric", "description": "Share of frontend requests under 300 ms.",
   "query": {"numerator": "sum:app.frontend.requests.fast{env:prod}.as_count()", "denominator": "sum:app.frontend.requests{env:prod}.as_count()"},
   "thresholds": [{"target": 99.0, "timeframe": "7d"}], "tags": ["team:web"]},
  {"id": "c3d4e5f60718293a4b5c6d7e8f90a1b2", "name": "Platform CPU healthy", "type": "monitor", "monitor_ids": [300001],
   "thresholds": [{"target": 99.5, "timeframe": "30d"}], "tags": ["team:platform"]},
]

# State fields the Datadog API returns, used by omk prune. The snapshot was
# taken 2026-12-04, so 90 days back is 2026-09-05.
state = {
  300001: ("Alert", "2026-12-03T22:10:00Z", None),
  300002: ("OK", "2026-11-20T08:00:00Z", None),
  300005: ("No Data", "2026-07-01T00:00:00Z", None),            # broken for 5 months
  300007: ("OK", "2026-05-02T10:00:00Z", {"*": None}),           # muted everywhere since May
  300011: ("Warn", "2026-12-02T03:00:00Z", {"pod_name:loadgen": None}),  # muted for one scope only
  300017: ("OK", "2026-02-10T12:00:00Z", None),                  # quiet for 10 months
  300018: ("OK", "2026-06-15T00:00:00Z", None),                  # quiet, but a dashboard or SLO may use it
}
for m in monitors:
    st, changed, silenced = state.get(m["id"], ("OK", "2026-11-28T00:00:00Z", None))
    m["overall_state"] = st
    m["overall_state_modified"] = changed
    m["created"] = "2025-03-01T00:00:00Z"
    m["modified"] = "2026-01-15T00:00:00Z"
    if silenced is not None:
        m["options"]["silenced"] = silenced
dash_dates = {"otd-ovr-001": "2026-11-30T00:00:00Z", "otd-apm-002": "2026-10-01T00:00:00Z", "otd-log-003": "2026-08-01T00:00:00Z",
              "otd-inf-004": "2025-11-01T00:00:00Z", "otd-biz-005": "2026-03-01T00:00:00Z"}
for d in dashboards:
    d["created_at"] = "2025-03-01T00:00:00Z"
    d["modified_at"] = dash_dates[d["id"]]

def write(path, obj):
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as f:
        json.dump(obj, f, indent=2, sort_keys=True); f.write("\n")
for d in dashboards: write(f"{out}/dashboards/{d['id']}.json", d)
for m in monitors: write(f"{out}/monitors/{m['id']}.json", m)
for s in slos: write(f"{out}/slos/{s['id']}.json", s)
# A usage export, as omk prune reads it: one row per use (a dashboard view,
# a monitor notification), from Datadog's Audit Trail or any other source.
usage = [
  ("dashboard", "otd-ovr-001", "2026-12-03", "audit trail"),
  ("dashboard", "otd-ovr-001", "2026-11-02", "audit trail"),
  ("dashboard", "otd-apm-002", "2026-12-01", "audit trail"),
  ("dashboard", "otd-log-003", "2026-10-15", "audit trail"),
  ("dashboard", "otd-inf-004", "2026-06-01", "audit trail"),
  ("monitor", "300001", "2026-12-03", "notifications"),
  ("monitor", "300003", "2026-11-25", "notifications"),
  ("slo", "a1b2c3d4e5f60718293a4b5c6d7e8f90", "2026-12-02", "audit trail"),
]
with open(os.path.join(os.path.dirname(out.rstrip("/")) or ".", "estate-usage.csv"), "w") as f:
    f.write("kind,id,last_used,source\n")
    for row in usage: f.write(",".join(row) + "\n")
# Monitor event history, as omk extract datadog --history 14d saves it: a
# 14 day window ending at the extraction time. Synthetic events only.
import calendar
win_from, win_to = "2026-11-20T12:00:00Z", "2026-12-04T12:00:00Z"
base = calendar.timegm((2026, 11, 20, 12, 0, 0))
def at(day, hh, mm): return base + day * 86400 + hh * 3600 + mm * 60
names = {m["id"]: m["name"] for m in monitors}
events = []
def evt(mid, when, alert_type, verb, group=None):
    on = " on {" + group + "}" if group else ""
    e = {"id": 9000000 + len(events), "date_happened": when, "alert_type": alert_type,
         "title": f"[{verb}{on}] {names[mid]}", "monitor_id": mid, "source_type_name": "Monitor Alert",
         "tags": ["monitor", f"monitor_id:{mid}"]}
    if group: e["monitor_groups"] = [group]
    events.append(e)
# 300001 CPU: warning then critical on web-1, critical on web-2, a warning only on web-1.
evt(300001, at(1, 10, 0), "warning", "Warn", "host:web-1")
evt(300001, at(1, 10, 5), "error", "Triggered", "host:web-1")
evt(300001, at(1, 10, 30), "success", "Recovered", "host:web-1")
evt(300001, at(5, 3, 0), "error", "Triggered", "host:web-2")
evt(300001, at(5, 3, 20), "success", "Recovered", "host:web-2")
evt(300001, at(9, 14, 0), "warning", "Warn", "host:web-1")
evt(300001, at(9, 14, 15), "success", "Recovered", "host:web-1")
# 300002 memory: a no-data event only, which parity ignores.
evt(300002, at(2, 4, 0), "error", "No Data")
# 300003 frontend errors: two firings.
evt(300003, at(2, 8, 0), "error", "Triggered")
evt(300003, at(2, 8, 12), "success", "Recovered")
evt(300003, at(7, 19, 30), "error", "Triggered")
evt(300003, at(7, 19, 40), "success", "Recovered")
# 300004 checkout latency, 300008 Kafka lag, 300012 checkout error logs (Loki),
# 300022 accounting backlog: one firing each.
evt(300004, at(3, 12, 0), "error", "Triggered")
evt(300004, at(3, 12, 10), "success", "Recovered")
evt(300008, at(4, 1, 0), "error", "Triggered")
evt(300008, at(4, 1, 5), "success", "Recovered")
evt(300012, at(6, 9, 0), "error", "Triggered", "service:checkout")
evt(300012, at(6, 9, 15), "success", "Recovered", "service:checkout")
evt(300022, at(8, 22, 0), "error", "Triggered")
evt(300022, at(8, 22, 30), "success", "Recovered")
events.sort(key=lambda e: (e["date_happened"], e["id"]))
write(f"{out}/history.json", {"from": win_from, "to": win_to, "request": "GET /api/v1/events?sources=alert&unaggregated=true", "events": events})
write(f"{out}/manifest.json", {"source": "datadog", "site": "datadoghq.com", "extracted_at": "2026-12-04T12:00:00Z", "omk_version": "v0.0.0-fixture",
      "counts": {"dashboards": len(dashboards), "monitors": len(monitors), "slos": len(slos), "events": len(events)}})
print(len(dashboards), len(monitors), len(slos))
