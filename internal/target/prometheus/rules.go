package prometheus

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strconv"
	"strings"

	"github.com/prometheus/common/model"
	"github.com/prometheus/prometheus/model/rulefmt"
	"github.com/prometheus/prometheus/promql/parser"
	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/grade"
	"github.com/opsmastery/migration-kit/internal/ir"
)

// GroupName is the name of the single rule group WriteRules emits.
const GroupName = "opsmk-datadog-monitors"

// Result is the output of WriteRules.
type Result struct {
	// RuleFile is a Prometheus rule file, validated with rulefmt.
	RuleFile []byte
	// Assets holds every input asset in order, regraded, with writer notes
	// appended to the reader's notes.
	Assets []ir.Asset
	// Manual holds the assets graded manual; they have no rule.
	Manual []ir.Asset
	// Exprs maps the ID of each translated asset to its critical rule's
	// PromQL expression. Manual assets have no entry.
	Exprs map[string]string
}

// WriteRules translates Datadog monitor assets into one Prometheus alerting
// rule group. Monitors that cannot be translated safely get no rule; they are
// listed as comments at the top of the file and returned in Result.Manual.
func WriteRules(assets []ir.Asset, opts Options) (Result, error) {
	res := Result{Exprs: map[string]string{}}
	group := ruleGroup{Name: GroupName, Rules: []rule{}}
	for _, a := range assets {
		if a.Kind != ir.KindMonitor {
			return Result{}, fmt.Errorf("prometheus: asset %s is a %s, not a monitor", a.ID, a.Kind)
		}
		out, rules, err := writeMonitor(a, opts)
		if err != nil {
			return Result{}, fmt.Errorf("prometheus: asset %s: %w", a.ID, err)
		}
		if err := out.ValidateGraded(); err != nil {
			return Result{}, fmt.Errorf("prometheus: %w", err)
		}
		res.Assets = append(res.Assets, out)
		if out.Grade == ir.GradeManual {
			res.Manual = append(res.Manual, out)
		}
		if len(rules) > 0 {
			res.Exprs[out.ID] = rules[0].Expr
		}
		group.Rules = append(group.Rules, rules...)
	}

	file, err := render(ruleFile{Groups: []ruleGroup{group}}, res.Manual)
	if err != nil {
		return Result{}, err
	}
	if _, errs := ParseRuleFile(file); len(errs) > 0 {
		return Result{}, fmt.Errorf("prometheus: generated rule file is invalid: %w", errors.Join(errs...))
	}
	res.RuleFile = file
	return res, nil
}

// writeMonitor grades one monitor and returns its rules (none if manual).
func writeMonitor(a ir.Asset, opts Options) (ir.Asset, []rule, error) {
	out := a
	out.Notes = append([]ir.Note(nil), a.Notes...)
	t := newTranslator(opts)

	// manual reports only the notes that block translation.
	manual := func() (ir.Asset, []rule, error) {
		out.Notes = append(out.Notes, t.blockers...)
		out.Grade = ir.GradeManual
		return out, nil, nil
	}

	if a.Grade == ir.GradeManual {
		return manual() // the reader already explained why
	}
	if len(a.Queries) != 1 {
		_ = t.unsupported(NoteUnexpectedQueryCount, "A monitor should have exactly one query; this one has %d.", len(a.Queries))
		return manual()
	}
	q := a.Queries[0]
	if q.Signal != ir.SignalMetrics || q.Expr == nil {
		_ = t.unsupported(NoteNotAMetricQuery, "Only parsed metric queries are translated to PromQL; this query's signal is %q.", q.Signal)
		return manual()
	}
	top := q.Expr
	op, isCmp := binaryOps[top.Name]
	if top.Kind != ir.ExprBinary || !isCmp || !op.IsComparisonOperator() || len(top.Args) != 2 || top.Args[1].Kind != ir.ExprNumber {
		_ = t.unsupported(NoteNoThreshold, "The monitor query has no threshold comparison, so no alert condition can be written.")
		return manual()
	}
	critical, err := strconv.ParseFloat(top.Args[1].Value, 64)
	if err != nil {
		return ir.Asset{}, nil, fmt.Errorf("bad threshold %q: %w", top.Args[1].Value, err)
	}

	lhs, err := t.translate(top.Args[0], rangeMode{})
	if errors.Is(err, errUnsupported) {
		return manual()
	}
	if err != nil {
		return ir.Asset{}, nil, err
	}
	if lhs.scalar {
		_ = t.unsupported(NoteUnsupportedCombination, "The left side of the threshold is a constant, so it cannot alert.")
		return manual()
	}

	raw, err := readRawMonitor(a.Raw)
	if err != nil {
		return ir.Asset{}, nil, err
	}
	if raw.critical != nil && *raw.critical != critical {
		t.note(NoteThresholdMismatch, "The monitor options set critical to %v but the query uses %v; the query's value was used.", *raw.critical, critical)
	}
	if raw.notifyNoData {
		t.note(NoteNoDataNotTranslated, "The monitor alerts on missing data; no absent() rule was written, so missing data will not alert.")
	}

	if strings.Contains(a.Title, "{{") {
		t.note(NoteTemplateVarsLiteral, "The monitor name uses Datadog template variables; they are kept as literal text in the alert summary, not filled in per series.")
	}

	writerGrade := t.grade()
	out.Notes = append(out.Notes, t.notes...)
	out.Grade = writerGrade
	if a.Grade != "" {
		if out.Grade, err = grade.Worst(a.Grade, writerGrade); err != nil {
			return ir.Asset{}, nil, err
		}
	}

	name := alertName(a)
	rules := []rule{}
	thresholds := []struct {
		suffix, severity string
		value            float64
	}{{"", "critical", critical}}
	if raw.warning != nil {
		thresholds = append(thresholds, struct {
			suffix, severity string
			value            float64
		}{"_warning", "warning", *raw.warning})
	}
	for _, th := range thresholds {
		expr, err := finish(binaryExpr(op, lhs.expr, &parser.NumberLiteral{Val: th.value}, false))
		if err != nil {
			return ir.Asset{}, nil, err
		}
		rules = append(rules, rule{
			Alert: name + th.suffix,
			Expr:  expr,
			Labels: map[string]string{
				"severity":        th.severity,
				"opsmk_source":    "datadog",
				"opsmk_source_id": a.Origin.ID,
				"opsmk_grade":     string(out.Grade),
			},
			Annotations: annotations(a.Title, out.Notes, t.labels),
		})
	}
	return out, rules, nil
}

// rawMonitor holds the monitor options the writer needs. Pointers tell
// "not set" apart from zero.
type rawMonitor struct {
	critical     *float64
	warning      *float64
	notifyNoData bool
}

func readRawMonitor(raw json.RawMessage) (rawMonitor, error) {
	if len(raw) == 0 {
		return rawMonitor{}, nil
	}
	var m struct {
		Options *struct {
			Thresholds *struct {
				Critical *float64 `json:"critical"`
				Warning  *float64 `json:"warning"`
			} `json:"thresholds"`
			NotifyNoData bool `json:"notify_no_data"`
		} `json:"options"`
	}
	if err := json.Unmarshal(raw, &m); err != nil {
		return rawMonitor{}, fmt.Errorf("reading raw monitor options: %w", err)
	}
	var r rawMonitor
	if m.Options != nil {
		r.notifyNoData = m.Options.NotifyNoData
		if th := m.Options.Thresholds; th != nil {
			r.critical, r.warning = th.Critical, th.Warning
		}
	}
	return r, nil
}

// AlertName is the alert name the writer gives a monitor. The Loki writer
// uses it too, so a monitor's alert has the same name in either rule file.
func AlertName(a ir.Asset) string { return alertName(a) }

// EscapeTemplate makes text literal inside a Prometheus or Loki annotation.
func EscapeTemplate(s string) string { return escapeTemplate(s) }

// alertName is the monitor name with runs of other characters turned into
// one '_', suffixed with the Datadog ID.
func alertName(a ir.Asset) string {
	name := collapse(a.Title)
	if name == "" {
		name = "datadog_monitor"
	}
	return name + "_" + collapse(a.Origin.ID)
}

// collapse keeps [A-Za-z0-9_], turns every run of other characters or
// underscores into one '_', and trims '_' from both ends.
func collapse(s string) string {
	var b strings.Builder
	pending := false
	for _, r := range s {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') {
			if pending && b.Len() > 0 {
				b.WriteByte('_')
			}
			b.WriteRune(r)
			pending = false
		} else {
			pending = true
		}
	}
	return b.String()
}

// noteCodes returns the sorted, unique note codes.
func noteCodes(notes []ir.Note) []string {
	seen := map[string]bool{}
	var codes []string
	for _, n := range notes {
		if !seen[n.Code] {
			seen[n.Code] = true
			codes = append(codes, n.Code)
		}
	}
	sort.Strings(codes)
	return codes
}

type ruleFile struct {
	Groups []ruleGroup `yaml:"groups"`
}

type ruleGroup struct {
	Name  string `yaml:"name"`
	Rules []rule `yaml:"rules"`
}

type rule struct {
	Alert       string            `yaml:"alert"`
	Expr        string            `yaml:"expr"`
	Labels      map[string]string `yaml:"labels,omitempty"`
	Annotations map[string]string `yaml:"annotations,omitempty"`
}

// render writes the header, the manual-asset comments and the rule YAML.
func render(f ruleFile, manual []ir.Asset) ([]byte, error) {
	var buf bytes.Buffer
	buf.WriteString("# Generated by opsmk from Datadog monitors. Review before use.\n")
	buf.WriteString("# Grades and notes: see the opsmk_grade label and opsmk_notes annotation.\n")
	if len(manual) > 0 {
		buf.WriteString("#\n# Not translated (manual), for a person to handle:\n")
		for _, a := range manual {
			query := ""
			if len(a.Queries) > 0 {
				query = a.Queries[0].Text
			}
			fmt.Fprintf(&buf, "# - datadog monitor %s %q\n", oneLine(a.Origin.ID), oneLine(a.Title))
			fmt.Fprintf(&buf, "#   query: %s\n", oneLine(query))
			fmt.Fprintf(&buf, "#   notes: %s\n", strings.Join(noteCodes(a.Notes), ", "))
		}
	}
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(f); err != nil {
		return nil, fmt.Errorf("prometheus: encoding rule file: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("prometheus: encoding rule file: %w", err)
	}
	return buf.Bytes(), nil
}

// templateEscaper makes text literal inside a Prometheus annotation, which is
// a Go text/template: "{{" and "}}" become template actions that print them.
// strings.Replacer does not rescan its output, so the actions stay intact.
var templateEscaper = strings.NewReplacer("{{", `{{"{{"}}`, "}}", `{{"}}"}}`)

func escapeTemplate(s string) string { return templateEscaper.Replace(s) }

// oneLine keeps comment text on a single line.
func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}

// ParsePromQL parses a PromQL expression with the default function set.
func ParsePromQL(expr string) (parser.Expr, error) { return promParser.ParseExpr(expr) }

// ParseRuleFile parses and validates a Prometheus rule file with the
// default PromQL function set and legacy name validation.
func ParseRuleFile(data []byte) (*rulefmt.RuleGroups, []error) {
	return rulefmt.Parse(data, false, model.LegacyValidation, promParser, slog.New(slog.DiscardHandler))
}

func annotations(title string, notes []ir.Note, lbls map[string]string) map[string]string {
	an := map[string]string{
		"summary":     escapeTemplate(title),
		"opsmk_notes": strings.Join(noteCodes(notes), ","),
	}
	if len(lbls) > 0 {
		an[LabelsAnnotation] = FormatLabels(lbls)
	}
	return an
}
