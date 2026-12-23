package loki

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"

	"github.com/opsmastery/migration-kit/internal/grade"
	"github.com/opsmastery/migration-kit/internal/ir"
	"github.com/opsmastery/migration-kit/internal/lang"
	"github.com/opsmastery/migration-kit/internal/target/prometheus"
)

// GroupName is the name of the single rule group WriteRules emits.
const GroupName = "opsmk-datadog-log-monitors"

// Result is the output of WriteRules.
type Result struct {
	// RuleFile is a Loki ruler rule file (the Prometheus rule format with
	// LogQL expressions).
	RuleFile []byte
	// Assets holds every input asset in order, regraded, with writer notes
	// appended to the reader's notes.
	Assets []ir.Asset
	// Manual holds the assets graded manual; they have no rule.
	Manual []ir.Asset
	// Exprs maps the ID of each translated asset to its critical rule's
	// LogQL expression.
	Exprs map[string]string
}

// IsLogMonitor reports whether a monitor asset's query is a logs(...)
// monitor query, which this writer translates.
func IsLogMonitor(a ir.Asset) bool {
	if a.Kind != ir.KindMonitor || len(a.Queries) != 1 {
		return false
	}
	m, err := lang.ParseDatadogEventMonitor(a.Queries[0].Text)
	if errors.Is(err, lang.ErrNotEventMonitor) {
		return false
	}
	// A logs(...) query that does not parse is still a log monitor: it
	// gets a manual grade here, with the parse error.
	return err != nil || m.Source == lang.SourceLogs
}

// WriteRules translates Datadog log monitor assets into one Loki alerting
// rule group. Monitors that cannot be translated safely get no rule; they
// are listed as comments at the top of the file and returned in
// Result.Manual.
func WriteRules(assets []ir.Asset) (Result, error) {
	res := Result{Exprs: map[string]string{}}
	group := ruleGroup{Name: GroupName, Rules: []rule{}}
	alerts := map[string]string{}
	for _, a := range assets {
		if a.Kind != ir.KindMonitor {
			return Result{}, fmt.Errorf("loki: asset %s is a %s, not a monitor", a.ID, a.Kind)
		}
		out, rules, err := writeMonitor(a)
		if err != nil {
			return Result{}, fmt.Errorf("loki: asset %s: %w", a.ID, err)
		}
		if err := out.ValidateGraded(); err != nil {
			return Result{}, fmt.Errorf("loki: %w", err)
		}
		for _, r := range rules {
			if prev, dup := alerts[r.Alert]; dup {
				return Result{}, fmt.Errorf("loki: assets %s and %s give the same alert name %s", prev, a.ID, r.Alert)
			}
			alerts[r.Alert] = a.ID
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
	res.RuleFile = file
	return res, nil
}

// writeMonitor grades one log monitor and returns its rules (none if
// manual).
func writeMonitor(a ir.Asset) (ir.Asset, []rule, error) {
	out := a
	out.Notes = append([]ir.Note(nil), a.Notes...)
	manual := func(blockers ...ir.Note) (ir.Asset, []rule, error) {
		out.Notes = append(out.Notes, blockers...)
		out.Grade = ir.GradeManual
		return out, nil, nil
	}
	if a.Grade == ir.GradeManual {
		return manual() // the reader already explained why
	}
	if len(a.Queries) != 1 {
		return manual(ir.Note{Code: prometheus.NoteUnexpectedQueryCount,
			Message: fmt.Sprintf("A monitor should have exactly one query; this one has %d.", len(a.Queries))})
	}
	m, err := lang.ParseDatadogEventMonitor(a.Queries[0].Text)
	if err != nil {
		return manual(ir.Note{Code: NoteQueryParseFailed, Message: fmt.Sprintf("The log monitor query could not be parsed: %v", err)})
	}
	if m.Comparator == "" || m.Threshold == "" {
		return manual(ir.Note{Code: prometheus.NoteNoThreshold, Message: "The monitor query has no threshold comparison, so no alert condition can be written."})
	}
	if m.Comparator == "==" || m.Comparator == "!=" {
		return manual(ir.Note{Code: prometheus.NoteNoThreshold, Message: fmt.Sprintf("The comparison %s on a count is not a threshold Datadog log monitors evaluate; rebuild it by hand.", m.Comparator)})
	}
	tr := TranslateMonitor(m)
	if len(tr.Blockers) > 0 {
		return manual(tr.Blockers...)
	}
	notes := tr.Notes
	add := func(code, format string, args ...any) {
		notes = append(notes, ir.Note{Code: code, Message: fmt.Sprintf(format, args...)})
	}

	critical, err := strconv.ParseFloat(m.Threshold, 64)
	if err != nil {
		return ir.Asset{}, nil, fmt.Errorf("bad threshold %q: %w", m.Threshold, err)
	}
	raw, err := readRawMonitor(a.Raw)
	if err != nil {
		return ir.Asset{}, nil, err
	}
	if raw.critical != nil && *raw.critical != critical {
		add(prometheus.NoteThresholdMismatch, "The monitor options set critical to %v but the query uses %v; the query's value was used.", *raw.critical, critical)
	}
	if m.Comparator == "<" || m.Comparator == "<=" {
		add(NoteNoLinesNoSeries, "LogQL returns no series when no line matches, so this below-threshold alert does not fire when the logs stop entirely, where Datadog counts 0; add an absent_over_time() rule for that case.")
	}
	if raw.notifyNoData {
		add(prometheus.NoteNoDataNotTranslated, "The monitor alerts on missing logs; no absent_over_time() rule was written, so missing logs will not alert.")
	}
	if strings.Contains(a.Title, "{{") {
		add(prometheus.NoteTemplateVarsLiteral, "The monitor name uses Datadog template variables; they are kept as literal text in the alert summary, not filled in per series.")
	}
	if len(notes) == 0 {
		add(prometheus.NoteUnverified, "Translation has not been checked against fixture data.")
	}
	out.Notes = append(out.Notes, notes...)
	out.Grade = ir.GradeApproximate
	if a.Grade != "" {
		if out.Grade, err = grade.Worst(a.Grade, ir.GradeApproximate); err != nil {
			return ir.Asset{}, nil, err
		}
	}

	name := prometheus.AlertName(a)
	levels := []struct {
		suffix, severity string
		value            float64
	}{{"", "critical", critical}}
	if raw.warning != nil {
		levels = append(levels, struct {
			suffix, severity string
			value            float64
		}{"_warning", "warning", *raw.warning})
	}
	var rules []rule
	for _, l := range levels {
		rules = append(rules, rule{
			Alert: name + l.suffix,
			Expr:  tr.Query + " " + m.Comparator + " " + strconv.FormatFloat(l.value, 'f', -1, 64),
			Labels: map[string]string{
				"severity":        l.severity,
				"opsmk_source":    "datadog",
				"opsmk_source_id": a.Origin.ID,
				"opsmk_grade":     string(out.Grade),
			},
			Annotations: map[string]string{
				"summary":     prometheus.EscapeTemplate(a.Title),
				"opsmk_notes": strings.Join(noteCodes(out.Notes), ","),
			},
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
	buf.WriteString("# Generated by opsmk from Datadog log monitors. Load it into the Loki ruler. Review before use.\n")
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
		return nil, fmt.Errorf("loki: encoding rule file: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("loki: encoding rule file: %w", err)
	}
	return buf.Bytes(), nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }
