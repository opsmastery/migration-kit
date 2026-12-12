package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"time"
)

// The mock answers only requests carrying these keys. They are fixed test
// values, not secrets, so the mock never needs a real key.
const (
	APIKey = "mockdd-api-key-not-a-secret"
	AppKey = "mockdd-app-key-not-a-secret"
)

// estate is a Datadog estate as files: one JSON object per monitor,
// dashboard and SLO in the shape the API returns, and monitor events in
// history.json (testdata/datadog/estate).
type estate struct {
	monitors   []json.RawMessage
	dashboards map[string]json.RawMessage
	dashIDs    []string
	titles     map[string]string
	slos       []json.RawMessage
	events     []event
}

// event is one monitor state change from history.json.
type event struct {
	ID        int64    `json:"id"`
	MonitorID int64    `json:"monitor_id"`
	AlertType string   `json:"alert_type"`
	Date      int64    `json:"date_happened"`
	Groups    []string `json:"monitor_groups"`
}

func readDir(dir, sub string) ([]string, []json.RawMessage, error) {
	files, err := filepath.Glob(filepath.Join(dir, sub, "*.json"))
	if err != nil {
		return nil, nil, err
	}
	if len(files) == 0 {
		return nil, nil, fmt.Errorf("%s: no %s", dir, sub)
	}
	sort.Strings(files)
	var ids []string
	var out []json.RawMessage
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, nil, err
		}
		if !json.Valid(b) {
			return nil, nil, fmt.Errorf("%s: not JSON", f)
		}
		ids = append(ids, strings.TrimSuffix(filepath.Base(f), ".json"))
		out = append(out, b)
	}
	return ids, out, nil
}

func loadEstate(dir string) (*estate, error) {
	e := &estate{dashboards: map[string]json.RawMessage{}, titles: map[string]string{}}
	var err error
	if _, e.monitors, err = readDir(dir, "monitors"); err != nil {
		return nil, err
	}
	if _, e.slos, err = readDir(dir, "slos"); err != nil {
		return nil, err
	}
	_, dashes, err := readDir(dir, "dashboards")
	if err != nil {
		return nil, err
	}
	for _, d := range dashes {
		var head struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		}
		if err := json.Unmarshal(d, &head); err != nil {
			return nil, fmt.Errorf("dashboard: %w", err)
		}
		if head.ID == "" {
			return nil, fmt.Errorf("%s: a dashboard has no id", dir)
		}
		e.dashIDs = append(e.dashIDs, head.ID)
		e.dashboards[head.ID] = d
		e.titles[head.ID] = head.Title
	}
	if b, err := os.ReadFile(filepath.Join(dir, "history.json")); err == nil {
		var h struct {
			Events []event `json:"events"`
		}
		if err := json.Unmarshal(b, &h); err != nil {
			return nil, fmt.Errorf("history.json: %w", err)
		}
		e.events = h.Events
		sort.SliceStable(e.events, func(i, j int) bool { return e.events[i].Date < e.events[j].Date })
	} else if !os.IsNotExist(err) {
		return nil, err
	}
	return e, nil
}

// window returns items[lo:hi] for a page, clamped.
func window[T any](items []T, lo, n int) []T {
	if n <= 0 {
		n = 100
	}
	lo = max(0, min(lo, len(items)))
	return items[lo:min(lo+n, len(items))]
}

func atoi(s string) int { n, _ := strconv.Atoi(s); return n }

// handler serves the read endpoints opsmk calls, GET only, with the mock's
// keys only. It never accepts a write.
func (e *estate) handler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/monitor", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		n := atoi(q.Get("page_size"))
		if n <= 0 {
			n = 100
		}
		writeJSON(w, window(e.monitors, atoi(q.Get("page"))*n, n))
	})
	mux.HandleFunc("GET /api/v1/dashboard", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		var list []map[string]any
		for _, id := range window(e.dashIDs, atoi(q.Get("start")), atoi(q.Get("count"))) {
			list = append(list, map[string]any{"id": id, "title": e.titles[id], "layout_type": "ordered"})
		}
		writeJSON(w, map[string]any{"dashboards": list})
	})
	mux.HandleFunc("GET /api/v1/dashboard/{id}", func(w http.ResponseWriter, r *http.Request) {
		d, ok := e.dashboards[r.PathValue("id")]
		if !ok {
			http.Error(w, `{"errors":["Dashboard not found"]}`, http.StatusNotFound)
			return
		}
		_, _ = w.Write(d)
	})
	mux.HandleFunc("GET /api/v1/slo", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		writeJSON(w, map[string]any{"data": window(e.slos, atoi(q.Get("offset")), atoi(q.Get("limit")))})
	})
	mux.HandleFunc("GET /api/v2/events", e.serveEvents)
	mux.HandleFunc("GET /api/v1/query", func(w http.ResponseWriter, r *http.Request) {
		// No telemetry: every query returns no series.
		writeJSON(w, map[string]any{"status": "ok", "series": []any{}, "query": r.URL.Query().Get("query")})
	})
	return keyed(mux)
}

// serveEvents answers the v2 events search for one monitor
// (filter[query]=@monitor.id:<id>), from history.json, in one page.
func (e *estate) serveEvents(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	idText, ok := strings.CutPrefix(q.Get("filter[query]"), "@monitor.id:")
	id, err := strconv.ParseInt(idText, 10, 64)
	if !ok || err != nil {
		http.Error(w, `{"errors":["mockdd: only filter[query]=@monitor.id:<id> is supported"]}`, http.StatusBadRequest)
		return
	}
	from, _ := strconv.ParseInt(q.Get("filter[from]"), 10, 64)
	to, _ := strconv.ParseInt(q.Get("filter[to]"), 10, 64)
	status := map[string]string{"error": "error", "warning": "warn", "success": "ok"}
	data := []any{}
	for _, ev := range e.events {
		ms := ev.Date * 1000
		if ev.MonitorID != id || ms < from || (to > 0 && ms > to) {
			continue
		}
		st, ok := status[ev.AlertType]
		if !ok {
			continue
		}
		data = append(data, map[string]any{
			"id":   strconv.FormatInt(ev.ID, 10),
			"type": "event",
			"attributes": map[string]any{
				"timestamp": time.Unix(ev.Date, 0).UTC().Format(time.RFC3339),
				"attributes": map[string]any{
					"status":     st,
					"monitor_id": ev.MonitorID,
					"monitor":    map[string]any{"groups": ev.Groups},
				},
			},
		})
	}
	writeJSON(w, map[string]any{"data": data, "meta": map[string]any{"page": map[string]any{}}})
}

// keyed refuses requests without the mock's keys, as Datadog refuses
// requests without valid ones.
func keyed(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("DD-API-KEY") != APIKey || r.Header.Get("DD-APPLICATION-KEY") != AppKey {
			http.Error(w, `{"errors":["Forbidden"]}`, http.StatusForbidden)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		next.ServeHTTP(w, r)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	_ = json.NewEncoder(w).Encode(v)
}
