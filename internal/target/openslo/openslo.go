// Package openslo writes Datadog metric SLOs as OpenSLO v1 files, one per
// time window. Queries go through the PromQL writer, so mapping packs, tag
// renames and their notes apply as for monitors and dashboards. See
// docs/design/slo-openslo.md.
package openslo

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/grade"
	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// Note codes the SLO writer adds.
const (
	NoteRatioFromIncrease    = "SLO_RATIO_FROM_INCREASE"
	NoteQueryUntranslated    = "SLO_QUERY_UNTRANSLATED"
	NoteNotMetricSLO         = "SLO_NOT_METRIC"
	NoteNoThresholds         = "SLO_NO_THRESHOLDS"
	NoteTimeframeUnsupported = "SLO_TIMEFRAME_UNSUPPORTED"
	NoteServiceUnknown       = "SLO_SERVICE_UNKNOWN"
	NoteUnexpectedQueryCount = "SLO_UNEXPECTED_QUERY_COUNT"
	NoteTimeframeRepeated    = "SLO_TIMEFRAME_REPEATED"
	// NoteFileCollision is added by callers that write several SLOs into
	// one folder, when two map to the same file.
	NoteFileCollision         = "SLO_FILE_COLLISION"
	unknownService            = "unknown"
	budgetingMethodOccurrence = "Occurrences"
)

// timeframes are the Datadog SLO timeframes with an OpenSLO duration.
var timeframes = map[string]bool{"7d": true, "30d": true, "90d": true}

// File is one OpenSLO document.
type File struct {
	// Name is the resource name; the file is openslo/<Name>.yaml.
	Name string
	YAML []byte
}

// Result is one translated SLO: the graded asset and its files (none when
// the asset is manual).
type Result struct {
	Asset ir.Asset
	Files []File
}

// rawSLO is the part of the reader's Datadog SLO the writer needs.
type rawSLO struct {
	Type       string   `json:"type"`
	Tags       []string `json:"tags"`
	Thresholds []struct {
		Target    float64  `json:"target"`
		Timeframe string   `json:"timeframe"`
		Warning   *float64 `json:"warning"`
	} `json:"thresholds"`
}

// Translate grades one SLO asset and writes its OpenSLO files.
func Translate(a ir.Asset, opts prometheus.Options) (Result, error) {
	out := a
	out.Notes = append([]ir.Note(nil), a.Notes...)
	note := func(code, format string, args ...any) {
		out.Notes = append(out.Notes, ir.Note{Code: code, Message: fmt.Sprintf(format, args...)})
	}
	manual := func(code, format string, args ...any) (Result, error) {
		if code != "" {
			note(code, format, args...)
		}
		out.Grade = ir.GradeManual
		return Result{Asset: out}, nil
	}
	if a.Kind != ir.KindSLO {
		return Result{}, fmt.Errorf("openslo: asset %s is a %s, not an SLO", a.ID, a.Kind)
	}
	var raw rawSLO
	if len(a.Raw) > 0 {
		if err := json.Unmarshal(a.Raw, &raw); err != nil {
			return Result{}, fmt.Errorf("openslo: asset %s: read raw SLO: %w", a.ID, err)
		}
	}
	if a.Grade == ir.GradeManual {
		return manual("", "") // the reader already explained why
	}
	if raw.Type != "" && raw.Type != "metric" {
		return manual(NoteNotMetricSLO, "A %s SLO has no metric query to translate; rebuild it by hand.", raw.Type)
	}
	if len(a.Queries) != 2 || a.Queries[0].Expr == nil || a.Queries[1].Expr == nil {
		return manual(NoteUnexpectedQueryCount, "A metric SLO should have a parsed numerator and denominator; this one has %d queries.", len(a.Queries))
	}

	// Numerator and denominator through the PromQL writer.
	var notes []ir.Note
	grades := []ir.Grade{ir.GradeApproximate}
	if a.Grade != "" {
		grades = append(grades, a.Grade)
	}
	promql := func(what string, e *ir.Expr) (string, bool, error) {
		q, ns, g, err := prometheus.Translate(e, opts)
		if err != nil {
			return "", false, fmt.Errorf("openslo: asset %s: %s: %w", a.ID, what, err)
		}
		notes = append(notes, ns...)
		if g == ir.GradeManual {
			return "", false, nil
		}
		grades = append(grades, g)
		return q, true, nil
	}
	num, den := a.Queries[0].Expr, a.Queries[1].Expr
	total, ok, err := promql("denominator", den)
	if err != nil || !ok {
		if err != nil {
			return Result{}, err
		}
		addUnique(&out, notes)
		return manual(NoteQueryUntranslated, "The denominator (%s) has no safe PromQL translation; see the notes.", short(a.Queries[1].Text))
	}
	field, goodOrBad := "good", ""
	if num.Kind == ir.ExprBinary && num.Name == "-" && len(num.Args) == 2 {
		// good = total - bad: write bad, when the left side is the total.
		if left, ok, err := promqlQuiet(&num.Args[0], opts); err == nil && ok && left == total {
			if bad, ok, err := promql("numerator", &num.Args[1]); err != nil {
				return Result{}, err
			} else if ok {
				field, goodOrBad = "bad", bad
			}
		}
	}
	if goodOrBad == "" {
		good, ok, err := promql("numerator", num)
		if err != nil {
			return Result{}, err
		}
		if !ok {
			addUnique(&out, notes)
			return manual(NoteQueryUntranslated, "The numerator (%s) has no safe PromQL translation; see the notes.", short(a.Queries[0].Text))
		}
		goodOrBad = good
	}
	addUnique(&out, notes)

	service := unknownService
	for _, t := range raw.Tags {
		if k, v, ok := strings.Cut(t, ":"); ok && k == "service" && v != "" {
			service = v
			break
		}
	}
	if service == unknownService {
		if s := serviceFilter(den); s != "" {
			service = s
		} else {
			note(NoteServiceUnknown, "The SLO has no service tag and its total has no single service filter; its OpenSLO service is %q.", unknownService)
		}
	}

	var files []File
	var skipped, repeated []string
	written := map[string]bool{}
	for _, th := range raw.Thresholds {
		if !timeframes[th.Timeframe] {
			skipped = append(skipped, th.Timeframe)
			continue
		}
		if written[th.Timeframe] {
			repeated = append(repeated, th.Timeframe)
			continue
		}
		written[th.Timeframe] = true
		doc := sloDoc(a, th.Timeframe, service, field, goodOrBad, total, th.Target, th.Warning)
		data, err := marshal(doc)
		if err != nil {
			return Result{}, fmt.Errorf("openslo: asset %s: %w", a.ID, err)
		}
		files = append(files, File{Name: doc.Metadata.Name, YAML: data})
	}
	if len(raw.Thresholds) == 0 {
		return manual(NoteNoThresholds, "The SLO has no target, so there is nothing to write.")
	}
	if len(skipped) > 0 {
		msg := fmt.Sprintf("Timeframe %s has no OpenSLO rolling window here (supported: 7d, 30d, 90d)", strings.Join(skipped, ", "))
		if len(files) == 0 {
			return manual(NoteTimeframeUnsupported, "%s; rebuild the SLO by hand.", msg)
		}
		note(NoteTimeframeUnsupported, "%s; that target was not written.", msg)
	}
	if len(repeated) > 0 {
		note(NoteTimeframeRepeated, "Timeframe %s has more than one target; the first was written.", strings.Join(repeated, ", "))
	}
	note(NoteRatioFromIncrease, "The queries give per-step event counts (a rate times the step), so the OpenSLO ratio is not a counter (counter: false). good or bad over total is right at any query step, but the counts themselves scale with it.")
	if out.Grade, err = grade.Worst(grades...); err != nil {
		return Result{}, err
	}
	return Result{Asset: out, Files: files}, nil
}

// serviceFilter returns the one service the query's metrics filter on
// (service:<name>, no wildcard), or "".
func serviceFilter(e *ir.Expr) string {
	found := map[string]bool{}
	var walk func(ir.Expr)
	walk = func(x ir.Expr) {
		if x.Kind == ir.ExprMetric {
			found[x.Labels["service"]] = true
		}
		for _, a := range x.Args {
			walk(a)
		}
	}
	walk(*e)
	if len(found) != 1 {
		return ""
	}
	for s := range found {
		if !strings.ContainsAny(s, "*?") {
			return s
		}
	}
	return ""
}

// promqlQuiet translates e without keeping its notes, to compare queries.
func promqlQuiet(e *ir.Expr, opts prometheus.Options) (string, bool, error) {
	q, _, g, err := prometheus.Translate(e, opts)
	return q, err == nil && g != ir.GradeManual, err
}

func addUnique(a *ir.Asset, notes []ir.Note) {
	seen := map[string]bool{}
	for _, n := range a.Notes {
		seen[n.Code+"\x00"+n.Message] = true
	}
	for _, n := range notes {
		if k := n.Code + "\x00" + n.Message; !seen[k] {
			seen[k] = true
			a.Notes = append(a.Notes, n)
		}
	}
}

// Name is the resource and file name of an SLO's document for timeframe:
// at most 63 characters, always ending in the timeframe, so an SLO's
// windows never share a name. When the id has to be changed to fit (case,
// punctuation, length), a short hash of the full id keeps different ids
// apart; a plain Datadog id (lower-case hex) is used as it is.
func Name(a ir.Asset, timeframe string) string {
	suffix := "-" + dnsName(timeframe)
	base := "opsmk-" + a.Origin.Vendor + "-" + a.Origin.ID
	if clean := dnsName(base); clean == base && len(clean)+len(suffix) <= 63 {
		return clean + suffix
	}
	sum := sha256.Sum256([]byte(a.Origin.Vendor + "/" + a.Origin.ID))
	tag := "-" + hex.EncodeToString(sum[:4])
	return dnsName(truncate(dnsName(base), 63-len(suffix)-len(tag))) + tag + suffix
}

// dnsName lowercases s and writes anything other than a-z, 0-9 and '-' as
// '-', trimmed to 63 characters without a leading or trailing '-'.
func dnsName(s string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(s) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else {
			b.WriteRune('-')
		}
	}
	out := b.String()
	if len(out) > 63 {
		out = out[:63]
	}
	out = strings.Trim(out, "-")
	if out == "" {
		out = "slo"
	}
	return out
}

type doc struct {
	APIVersion string   `yaml:"apiVersion"`
	Kind       string   `yaml:"kind"`
	Metadata   metadata `yaml:"metadata"`
	Spec       spec     `yaml:"spec"`
}

type metadata struct {
	Name        string `yaml:"name"`
	DisplayName string `yaml:"displayName,omitempty"`
}

type spec struct {
	Description     string       `yaml:"description,omitempty"`
	Service         string       `yaml:"service"`
	Indicator       indicator    `yaml:"indicator"`
	TimeWindow      []timeWindow `yaml:"timeWindow"`
	BudgetingMethod string       `yaml:"budgetingMethod"`
	Objectives      []objective  `yaml:"objectives"`
}

type indicator struct {
	Metadata metadata      `yaml:"metadata"`
	Spec     indicatorSpec `yaml:"spec"`
}

type indicatorSpec struct {
	RatioMetric ratioMetric `yaml:"ratioMetric"`
}

type ratioMetric struct {
	Counter bool         `yaml:"counter"`
	Good    *metricQuery `yaml:"good,omitempty"`
	Bad     *metricQuery `yaml:"bad,omitempty"`
	Total   metricQuery  `yaml:"total"`
}

type metricQuery struct {
	MetricSource metricSource `yaml:"metricSource"`
}

type metricSource struct {
	Type string            `yaml:"type"`
	Spec map[string]string `yaml:"spec"`
}

type timeWindow struct {
	Duration  string `yaml:"duration"`
	IsRolling bool   `yaml:"isRolling"`
}

type objective struct {
	DisplayName string  `yaml:"displayName"`
	Target      float64 `yaml:"target"`
}

func prom(q string) *metricQuery {
	return &metricQuery{MetricSource: metricSource{Type: "Prometheus", Spec: map[string]string{"query": q}}}
}

func sloDoc(a ir.Asset, timeframe, service, field, goodOrBad, total string, target float64, warning *float64) doc {
	name := Name(a, timeframe)
	rm := ratioMetric{Total: *prom(total)}
	if field == "bad" {
		rm.Bad = prom(goodOrBad)
	} else {
		rm.Good = prom(goodOrBad)
	}
	objectives := []objective{{DisplayName: "target", Target: fraction(target)}}
	if warning != nil {
		objectives = append(objectives, objective{DisplayName: "warning", Target: fraction(*warning)})
	}
	title := a.Title
	if title == "" {
		title = a.Origin.ID
	}
	return doc{
		APIVersion: "openslo/v1",
		Kind:       "SLO",
		Metadata:   metadata{Name: name, DisplayName: displayName(title, timeframe)},
		Spec: spec{
			Description:     fmt.Sprintf("%s. Translated by opsmk from %s SLO %s (%s). Review it with the fidelity report.", clip(title, 300), a.Origin.Vendor, a.Origin.ID, a.Origin.URL),
			Service:         dnsName(service),
			Indicator:       indicator{Metadata: metadata{Name: name}, Spec: indicatorSpec{RatioMetric: rm}},
			TimeWindow:      []timeWindow{{Duration: timeframe, IsRolling: true}},
			BudgetingMethod: budgetingMethodOccurrence,
			Objectives:      objectives,
		},
	}
}

// fraction turns a percentage into a fraction without float noise.
func fraction(percent float64) float64 {
	return math.Round(percent*1e7) / 1e9
}

func marshal(d doc) ([]byte, error) {
	var b bytes.Buffer
	b.WriteString("# Generated by opsmk translate. Do not edit: changes are overwritten.\n")
	enc := yaml.NewEncoder(&b)
	enc.SetIndent(2)
	if err := enc.Encode(d); err != nil {
		return nil, err
	}
	if err := enc.Close(); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// maxDisplayName is OpenSLO's limit on metadata.displayName (the Go SDK
// that oslo uses enforces it).
const maxDisplayName = 63

// displayName is the title with the timeframe, within maxDisplayName
// characters: the title is cut, never the timeframe.
func displayName(title, timeframe string) string {
	suffix := " (" + timeframe + ")"
	title = strings.Join(strings.Fields(title), " ")
	room := maxDisplayName - utf8.RuneCountInString(suffix)
	if utf8.RuneCountInString(title) > room {
		title = string([]rune(title)[:room-3]) + "..."
	}
	return title + suffix
}

// truncate cuts s to at most n bytes (s is ASCII here).
func truncate(s string, n int) string {
	if len(s) > n {
		return s[:n]
	}
	return s
}

// short keeps text to one line of at most 120 characters.
func short(s string) string { return clip(s, 120) }

// clip keeps text to one line of at most n characters, cut on a character
// boundary. (OpenSLO limits description to 1050.)
func clip(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > n {
		s = string(r[:n-3]) + "..."
	}
	return s
}
