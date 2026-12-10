package main

import (
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/opsmastery/migration-kit/internal/synth"
)

// Marker is the tag on every seeded monitor and SLO, and the text in every
// seeded dashboard's description. Destroy only ever touches assets with it.
const Marker = "opsmk-seed:v1"

// keyTagPrefix tags each seeded asset with its plan key, so a rerun can tell
// which planned assets already exist.
const keyTagPrefix = "opsmk-seed-key:"

// seedMessage replaces every monitor message, so no seeded monitor can notify
// a person or an integration (the originals carry @-handles).
const seedMessage = "Synthetic monitor created by the opsmk lab seeder (lab/ddseed). It notifies no one."

// Kind is the type of a seeded asset.
type Kind string

// Asset kinds.
const (
	KindMonitor   Kind = "monitor"
	KindSLO       Kind = "slo"
	KindDashboard Kind = "dashboard"
)

// Item is one asset to create. Body is the API request body; a string value
// "@@ref:<key>@@" (whole or inside a longer string) is replaced by the ID of
// the asset with that key once it exists.
type Item struct {
	Key  string         `json:"key"`
	Kind Kind           `json:"kind"`
	Name string         `json:"name"`
	Deps []string       `json:"deps,omitempty"`
	Body map[string]any `json:"body"`
}

// Skipped is an estate asset left out of the plan, with the reason.
type Skipped struct {
	Key    string `json:"key"`
	Reason string `json:"reason"`
}

// Plan is the ordered list of assets to create: every item comes after the
// items it depends on.
type Plan struct {
	Items   []Item    `json:"items"`
	Skipped []Skipped `json:"skipped,omitempty"`
}

// Mix is the share of generated assets per kind, in percent.
type Mix struct{ Monitors, Dashboards, SLOs int }

// DefaultMix is 70% monitors, 20% dashboards and 10% SLOs.
var DefaultMix = Mix{70, 20, 10}

// ParseMix reads "70,20,10" (monitors, dashboards, SLOs), which must add to 100.
func ParseMix(s string) (Mix, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 3 {
		return Mix{}, fmt.Errorf("mix %q: want three percentages, monitors,dashboards,slos", s)
	}
	var v [3]int
	for i, p := range parts {
		n, err := strconv.Atoi(strings.TrimSpace(p))
		if err != nil || n < 0 {
			return Mix{}, fmt.Errorf("mix %q: %q is not a whole percentage", s, p)
		}
		v[i] = n
	}
	if v[0]+v[1]+v[2] != 100 {
		return Mix{}, fmt.Errorf("mix %q adds up to %d, want 100", s, v[0]+v[1]+v[2])
	}
	return Mix{v[0], v[1], v[2]}, nil
}

// split divides n generated assets by the mix; monitors take the rounding.
func (m Mix) split(n int) (monitors, dashboards, slos int) {
	dashboards = n * m.Dashboards / 100
	slos = n * m.SLOs / 100
	return n - dashboards - slos, dashboards, slos
}

// BuildPlan plans count assets: the estate in estateDir first (if not empty),
// then generated assets up to count, split by mix.
func BuildPlan(count int, estateDir string, mix Mix) (Plan, error) {
	if count < 1 {
		return Plan{}, fmt.Errorf("count must be at least 1")
	}
	var p Plan
	if estateDir != "" {
		var err error
		if p, err = estatePlan(estateDir); err != nil {
			return Plan{}, err
		}
		if count < len(p.Items) {
			return Plan{}, fmt.Errorf("count %d is smaller than the %d estate assets; raise --count or pass --estate=\"\"", count, len(p.Items))
		}
	}
	m, d, s := mix.split(count - len(p.Items))
	p.Items = append(p.Items, generatedPlan(m, d, s)...)
	return p.ordered()
}

// ordered puts monitors without dependencies first, then SLOs, then monitors
// that reference others, then dashboards, and checks every dependency is met
// by an earlier item.
func (p Plan) ordered() (Plan, error) {
	phase := func(it Item) int {
		switch {
		case it.Kind == KindMonitor && len(it.Deps) == 0:
			return 0
		case it.Kind == KindSLO:
			return 1
		case it.Kind == KindMonitor:
			return 2
		default:
			return 3
		}
	}
	sort.SliceStable(p.Items, func(i, j int) bool { return phase(p.Items[i]) < phase(p.Items[j]) })
	seen := map[string]bool{}
	for _, it := range p.Items {
		if seen[it.Key] {
			return Plan{}, fmt.Errorf("duplicate plan key %s", it.Key)
		}
		for _, d := range it.Deps {
			if !seen[d] {
				return Plan{}, fmt.Errorf("%s depends on %s, which is not planned before it", it.Key, d)
			}
		}
		seen[it.Key] = true
	}
	return p, nil
}

// Counts returns the number of planned items per kind.
func (p Plan) Counts() map[Kind]int {
	c := map[Kind]int{}
	for _, it := range p.Items {
		c[it.Kind]++
	}
	return c
}

func ref(key string) string { return "@@ref:" + key + "@@" }

// refNum is a reference that resolves to a number, for monitor_ids.
func refNum(key string) string { return numPrefix + ref(key) }

func seedTags(key string, tags []string) []string {
	out := make([]string, 0, len(tags)+2)
	for _, t := range tags {
		if !strings.HasPrefix(t, "opsmk-seed") {
			out = append(out, t)
		}
	}
	return append(out, Marker, keyTagPrefix+key)
}

func dashboardDescription(key, desc string) string {
	desc = strings.TrimSpace(desc)
	if desc != "" {
		desc += "\n\n"
	}
	return desc + Marker + " key=" + key
}

var dashboardKeyRE = regexp.MustCompile(regexp.QuoteMeta(Marker) + ` key=(\S+)`)

// dashboardKey returns the plan key in a seeded dashboard's description.
func dashboardKey(description string) (string, bool) {
	m := dashboardKeyRE.FindStringSubmatch(description)
	if m == nil {
		return "", false
	}
	return m[1], true
}

// monitorBody is the create request for a monitor: no server-set fields, no
// notification handles, seed tags added.
func monitorBody(key, name, typ, query string, tags []string, options map[string]any, priority any) map[string]any {
	opts := map[string]any{}
	for k, v := range options {
		switch k {
		case "escalation_message", "notification_preset_name":
			// may carry @-handles; never copied
		default:
			opts[k] = v
		}
	}
	b := map[string]any{
		"name":    name,
		"type":    typ,
		"query":   query,
		"message": seedMessage,
		"tags":    seedTags(key, tags),
		"options": opts,
	}
	if priority != nil {
		b["priority"] = priority
	}
	return b
}

func generatedPlan(monitors, dashboards, slos int) []Item {
	var items []Item
	var plain []string // keys of generated non-composite monitors, for composites
	for i, m := range synth.Monitors(monitors) {
		key := fmt.Sprintf("gen-monitor-%04d", i)
		query, deps := m.Query, []string(nil)
		if m.Type == "composite" {
			if len(plain) < 2 {
				// Too few monitors to combine yet: seed a plain one instead.
				m.Type, m.Query = "metric alert", "avg(last_5m):avg:system.load.1{*} > 4"
				query = m.Query
			} else {
				a, b := plain[len(plain)-2], plain[len(plain)-1]
				query, deps = ref(a)+" && "+ref(b), []string{a, b}
			}
		}
		if m.Type != "composite" {
			plain = append(plain, key)
		}
		var prio any
		if m.Priority != nil {
			prio = *m.Priority
		}
		body := monitorBody(key, m.Name, m.Type, query, m.Tags, m.Options, prio)
		apiThresholds(m.Type, query, body["options"].(map[string]any))
		items = append(items, Item{Key: key, Kind: KindMonitor, Name: m.Name, Deps: deps, Body: body})
	}
	for i, d := range synth.Dashboards(dashboards) {
		key := fmt.Sprintf("gen-dashboard-%04d", i)
		body := toMap(d)
		body["description"] = dashboardDescription(key, d.Description)
		items = append(items, Item{Key: key, Kind: KindDashboard, Name: d.Title, Body: body})
	}
	for i, s := range synth.SLOs(slos) {
		key := fmt.Sprintf("gen-slo-%04d", i)
		body := toMap(s)
		body["tags"] = seedTags(key, s.Tags)
		items = append(items, Item{Key: key, Kind: KindSLO, Name: s.Name, Body: body})
	}
	return items
}

func toMap(v any) map[string]any {
	data, err := json.Marshal(v)
	if err != nil {
		panic(err) // synth types always marshal
	}
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		panic(err)
	}
	return m
}

// unsupportedEstateTypes are monitor types that reference resources the
// seeder cannot create, so the API would reject them.
var unsupportedEstateTypes = map[string]string{
	"synthetics alert": "references a Synthetics test that does not exist in the target account",
}

// estatePlan converts the prototype estate (testdata/datadog/estate) into
// create requests, rewriting references between its assets to plan keys.
func estatePlan(dir string) (Plan, error) {
	var p Plan
	monitors, err := readDir(filepath.Join(dir, "monitors"))
	if err != nil {
		return Plan{}, err
	}
	slos, err := readDir(filepath.Join(dir, "slos"))
	if err != nil {
		return Plan{}, err
	}
	dashboards, err := readDir(filepath.Join(dir, "dashboards"))
	if err != nil {
		return Plan{}, err
	}

	monitorKey := map[string]string{} // estate monitor ID → plan key
	for _, m := range monitors {
		id := fmt.Sprint(jsonNumber(m["id"]))
		monitorKey[id] = "estate-monitor-" + id
	}
	sloKey := map[string]string{}
	for _, s := range slos {
		id := fmt.Sprint(s["id"])
		sloKey[id] = "estate-slo-" + id
	}

	for _, m := range monitors {
		id := fmt.Sprint(jsonNumber(m["id"]))
		key := monitorKey[id]
		typ, _ := m["type"].(string)
		if reason, bad := unsupportedEstateTypes[typ]; bad {
			p.Skipped = append(p.Skipped, Skipped{Key: key, Reason: reason})
			continue
		}
		query, _ := m["query"].(string)
		var deps []string
		switch typ {
		case "composite":
			query, deps = replaceRefs(query, `\b\d+\b`, monitorKey)
		case "slo alert":
			query, deps = replaceRefs(query, `[0-9a-f]{32}`, sloKey)
		}
		name, _ := m["name"].(string)
		opts, _ := m["options"].(map[string]any)
		p.Items = append(p.Items, Item{
			Key: key, Kind: KindMonitor, Name: name, Deps: deps,
			Body: monitorBody(key, name, typ, query, stringList(m["tags"]), opts, m["priority"]),
		})
	}

	for _, s := range slos {
		id := fmt.Sprint(s["id"])
		key := sloKey[id]
		body := map[string]any{}
		for _, k := range []string{"name", "description", "type", "query", "thresholds"} {
			if v, ok := s[k]; ok {
				body[k] = v
			}
		}
		body["tags"] = seedTags(key, stringList(s["tags"]))
		var deps []string
		if ids, ok := s["monitor_ids"].([]any); ok {
			var refs []any
			for _, mid := range ids {
				mk, ok := monitorKey[fmt.Sprint(jsonNumber(mid))]
				if !ok {
					return Plan{}, fmt.Errorf("estate SLO %s references unknown monitor %v", id, mid)
				}
				refs = append(refs, refNum(mk))
				deps = append(deps, mk)
			}
			body["monitor_ids"] = refs
		}
		name, _ := s["name"].(string)
		p.Items = append(p.Items, Item{Key: key, Kind: KindSLO, Name: name, Deps: deps, Body: body})
	}

	for _, d := range dashboards {
		id := fmt.Sprint(d["id"])
		key := "estate-dashboard-" + id
		body := map[string]any{}
		for _, k := range []string{"title", "layout_type", "template_variables", "widgets", "notify_list", "reflow_type"} {
			if v, ok := d[k]; ok {
				body[k] = v
			}
		}
		desc, _ := d["description"].(string)
		body["description"] = dashboardDescription(key, desc)
		var deps []string
		body["widgets"] = rewriteWidgets(body["widgets"], monitorKey, sloKey, &deps)
		title, _ := d["title"].(string)
		p.Items = append(p.Items, Item{Key: key, Kind: KindDashboard, Name: title, Deps: dedupe(deps), Body: body})
	}
	return p, nil
}

// rewriteWidgets drops widget IDs (server-set) and points slo_id and
// alert_id at the seeded assets, recursing into group widgets.
func rewriteWidgets(v any, monitorKey, sloKey map[string]string, deps *[]string) any {
	ws, ok := v.([]any)
	if !ok {
		return v
	}
	out := make([]any, 0, len(ws))
	for _, w := range ws {
		wm, ok := w.(map[string]any)
		if !ok {
			continue
		}
		nw := map[string]any{}
		for k, val := range wm {
			if k != "id" {
				nw[k] = val
			}
		}
		if def, ok := nw["definition"].(map[string]any); ok {
			nd := map[string]any{}
			for k, val := range def {
				nd[k] = val
			}
			if sid, ok := nd["slo_id"].(string); ok {
				if k, ok := sloKey[sid]; ok {
					nd["slo_id"] = ref(k)
					*deps = append(*deps, k)
				}
			}
			if aid, ok := nd["alert_id"].(string); ok {
				if k, ok := monitorKey[aid]; ok {
					nd["alert_id"] = ref(k)
					*deps = append(*deps, k)
				}
			}
			if inner, ok := nd["widgets"]; ok {
				nd["widgets"] = rewriteWidgets(inner, monitorKey, sloKey, deps)
			}
			nw["definition"] = nd
		}
		out = append(out, nw)
	}
	return out
}

// replaceRefs replaces every match of pattern that is a known ID with a
// reference to its key.
func replaceRefs(s, pattern string, keys map[string]string) (string, []string) {
	var deps []string
	out := regexp.MustCompile(pattern).ReplaceAllStringFunc(s, func(id string) string {
		if k, ok := keys[id]; ok {
			deps = append(deps, k)
			return ref(k)
		}
		return id
	})
	return out, dedupe(deps)
}

func readDir(dir string) ([]map[string]any, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	if len(files) == 0 {
		return nil, fmt.Errorf("no JSON files in %s", dir)
	}
	sort.Strings(files)
	var out []map[string]any
	for _, f := range files {
		data, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var m map[string]any
		dec := json.NewDecoder(strings.NewReader(string(data)))
		dec.UseNumber()
		if err := dec.Decode(&m); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		out = append(out, m)
	}
	return out, nil
}

func jsonNumber(v any) any {
	if n, ok := v.(json.Number); ok {
		return n.String()
	}
	return v
}

func stringList(v any) []string {
	var out []string
	if l, ok := v.([]any); ok {
		for _, x := range l {
			if s, ok := x.(string); ok {
				out = append(out, s)
			}
		}
	}
	return out
}

func dedupe(s []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, x := range s {
		if !seen[x] {
			seen[x] = true
			out = append(out, x)
		}
	}
	return out
}

var trailingComparison = regexp.MustCompile(`(>=|<=|>|<)\s*(-?(?:[0-9]+\.?[0-9]*|\.[0-9]+)(?:[eE][-+]?[0-9]+)?)\s*$`)

// apiThresholds makes a generated monitor's thresholds acceptable to the
// monitor API. The synthetic corpus deliberately includes thresholds that
// disagree with the query (the reader's THRESHOLD_MISMATCH case), and
// shapes whose generic thresholds do not fit them; Datadog rejects both.
// So critical is taken from the query's own comparison, warning is kept
// only on the less severe side of it (mirrored when it is on the wrong
// side), composites carry no thresholds, and anomaly monitors get the
// threshold_windows they require. A query with no trailing comparison
// (a service check) keeps its thresholds.
func apiThresholds(typ, query string, opts map[string]any) {
	if typ == "composite" {
		delete(opts, "thresholds")
		return
	}
	m := trailingComparison.FindStringSubmatch(query)
	if m == nil {
		return
	}
	crit, err := strconv.ParseFloat(m[2], 64)
	if err != nil {
		return
	}
	th := map[string]any{"critical": crit}
	if old, ok := opts["thresholds"].(map[string]any); ok {
		if w, ok := toFloat(old["warning"]); ok {
			if d := math.Abs(crit - w); d > 0 {
				if m[1] == ">" || m[1] == ">=" {
					th["warning"] = crit - d
				} else {
					th["warning"] = crit + d
				}
			}
		}
	}
	opts["thresholds"] = th
	if strings.Contains(query, "anomalies(") {
		opts["threshold_windows"] = map[string]any{"trigger_window": "last_15m", "recovery_window": "last_15m"}
	}
}

func toFloat(v any) (float64, bool) {
	switch x := v.(type) {
	case float64:
		return x, true
	case int:
		return float64(x), true
	}
	return 0, false
}
