package mapping

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"math"
	"net/url"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// Format identifiers.
const (
	APIVersion = "opsmk.dev/mapping/v1alpha1"
	Kind       = "MappingPack"
)

// Allowed values.
var (
	vendors   = []string{"datadog"}
	fromTypes = []string{"gauge", "count", "rate", "distribution"}
	toTypes   = []string{"gauge", "sum", "histogram"}
	foldOps   = []string{"sum", "avg", "min", "max"}

	// otelName: lowercase letters, digits and '_', in '.'-separated
	// segments, starting with a letter.
	otelName = regexp.MustCompile(`^[a-z][a-z0-9_]*(\.[a-z0-9_]+)*$`)
	// unitRe: UCUM-style symbols and balanced annotations such as
	// {packets}, e.g. By, 1, By/s, {thread}, {request}/s. No spaces.
	unitRe = regexp.MustCompile(`^([A-Za-z0-9%/.*^\[\]-]|\{[A-Za-z0-9_.\-]+\})+$`)
)

// Pack is one mapping pack.
type Pack struct {
	APIVersion string
	Kind       string
	Metadata   Metadata
	Attributes []Rename // pack-wide tag → attribute renames
	Metrics    []Metric
}

// Metadata describes a pack and where its names were checked.
type Metadata struct {
	Name        string
	Vendor      string
	Description string
	Sources     []Source
}

// Source is a published reference that entries cite.
type Source struct {
	ID    string `yaml:"id"`
	Title string `yaml:"title,omitempty"`
	URL   string `yaml:"url"`
}

// Rename maps a vendor tag name to an OTel attribute name. Resource is true
// when the attribute is a resource attribute (such as host.name), which a
// Prometheus backend stores as a label only when told to promote it.
type Rename struct {
	From     string `yaml:"from"`
	To       string `yaml:"to"`
	Resource bool   `yaml:"resource,omitempty"`
}

// Metric maps one vendor metric to an OTel metric.
type Metric struct {
	From       string
	FromType   string
	To         string
	ToType     string
	Monotonic  bool
	Unit       string
	Scale      float64 // OTel value = vendor value × Scale; 1 when not set
	Where      map[string]string
	Attributes []Rename // per-metric renames; override pack-wide ones
	// Read is how to read a cumulative OTel counter to get the vendor's
	// value. Only for from_type gauge to a monotonic sum, where it is
	// required ("rate": the gauge is a per-second rate). Count and rate
	// sources imply increase and rate.
	Read string
	// Fold names OTel attributes the vendor metric does not have, and how
	// to collapse them (sum, avg, min or max; one operation per entry).
	Fold    map[string]string
	Sources []string
	Note    string
}

// wire types are the YAML shape. Scale is a pointer so that a missing
// scale (default 1) can be told apart from an explicit 0 (invalid).
type wirePack struct {
	APIVersion string       `yaml:"apiVersion"`
	Kind       string       `yaml:"kind"`
	Metadata   wireMetadata `yaml:"metadata"`
	Attributes []Rename     `yaml:"attributes,omitempty"`
	Metrics    []wireMetric `yaml:"metrics"`
}

type wireMetadata struct {
	Name        string   `yaml:"name"`
	Vendor      string   `yaml:"vendor"`
	Description string   `yaml:"description,omitempty"`
	Sources     []Source `yaml:"sources"`
}

type wireMetric struct {
	From       string            `yaml:"from"`
	FromType   string            `yaml:"from_type"`
	To         string            `yaml:"to"`
	ToType     string            `yaml:"to_type"`
	Monotonic  bool              `yaml:"monotonic,omitempty"`
	Unit       string            `yaml:"unit"`
	Scale      *float64          `yaml:"scale,omitempty"`
	Where      map[string]string `yaml:"where,omitempty"`
	Attributes []Rename          `yaml:"attributes,omitempty"`
	Read       string            `yaml:"read,omitempty"`
	Fold       map[string]string `yaml:"fold,omitempty"`
	Sources    []string          `yaml:"sources,flow"`
	Note       string            `yaml:"note,omitempty"`
}

// Parse decodes one pack strictly and validates it.
func Parse(data []byte) (Pack, error) {
	dec := yaml.NewDecoder(bytes.NewReader(data))
	dec.KnownFields(true)
	var w wirePack
	if err := dec.Decode(&w); err != nil {
		if errors.Is(err, io.EOF) {
			return Pack{}, errors.New("mapping: empty file")
		}
		return Pack{}, fmt.Errorf("mapping: %w", err)
	}
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		return Pack{}, errors.New("mapping: a file must hold exactly one YAML document")
	}
	p := fromWire(w)
	if errs := p.Validate(); len(errs) > 0 {
		return Pack{}, errors.Join(errs...)
	}
	return p, nil
}

func fromWire(w wirePack) Pack {
	p := Pack{
		APIVersion: w.APIVersion,
		Kind:       w.Kind,
		Metadata: Metadata{
			Name:        w.Metadata.Name,
			Vendor:      w.Metadata.Vendor,
			Description: w.Metadata.Description,
			Sources:     nilIfEmpty(w.Metadata.Sources),
		},
		Attributes: nilIfEmpty(w.Attributes),
	}
	for _, m := range w.Metrics {
		scale := 1.0
		if m.Scale != nil {
			scale = *m.Scale
		}
		where := m.Where
		if len(where) == 0 {
			where = nil
		}
		fold := m.Fold
		if len(fold) == 0 {
			fold = nil
		}
		p.Metrics = append(p.Metrics, Metric{
			From: m.From, FromType: m.FromType, To: m.To, ToType: m.ToType,
			Monotonic: m.Monotonic, Unit: m.Unit, Scale: scale, Where: where,
			Attributes: nilIfEmpty(m.Attributes), Read: m.Read, Fold: fold,
			Sources: nilIfEmpty(m.Sources), Note: m.Note,
		})
	}
	return p
}

func nilIfEmpty[T any](s []T) []T {
	if len(s) == 0 {
		return nil
	}
	return s
}

// Marshal writes a valid pack in canonical form: metrics sorted by From,
// defaults left out.
func Marshal(p Pack) ([]byte, error) {
	if errs := p.Validate(); len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	w := wirePack{
		APIVersion: p.APIVersion,
		Kind:       p.Kind,
		Metadata: wireMetadata{
			Name:        p.Metadata.Name,
			Vendor:      p.Metadata.Vendor,
			Description: p.Metadata.Description,
			Sources:     p.Metadata.Sources,
		},
		Attributes: p.Attributes,
	}
	metrics := slices.Clone(p.Metrics)
	slices.SortFunc(metrics, func(a, b Metric) int { return strings.Compare(a.From, b.From) })
	for _, m := range metrics {
		var scale *float64
		if m.Scale != 1 {
			scale = &m.Scale
		}
		w.Metrics = append(w.Metrics, wireMetric{
			From: m.From, FromType: m.FromType, To: m.To, ToType: m.ToType,
			Monotonic: m.Monotonic, Unit: m.Unit, Scale: scale, Where: m.Where,
			Attributes: m.Attributes, Read: m.Read, Fold: m.Fold, Sources: m.Sources, Note: m.Note,
		})
	}
	var buf bytes.Buffer
	enc := yaml.NewEncoder(&buf)
	enc.SetIndent(2)
	if err := enc.Encode(w); err != nil {
		return nil, fmt.Errorf("mapping: encoding pack: %w", err)
	}
	if err := enc.Close(); err != nil {
		return nil, fmt.Errorf("mapping: encoding pack: %w", err)
	}
	return buf.Bytes(), nil
}

// Validate returns every problem with the pack, in document order.
func (p Pack) Validate() []error {
	var errs []error
	bad := func(format string, args ...any) {
		errs = append(errs, fmt.Errorf(format, args...))
	}

	if p.APIVersion != APIVersion {
		bad("apiVersion: must be %q, got %q", APIVersion, p.APIVersion)
	}
	if p.Kind != Kind {
		bad("kind: must be %q, got %q", Kind, p.Kind)
	}
	if p.Metadata.Name == "" {
		bad("metadata.name: required")
	}
	switch {
	case p.Metadata.Vendor == "":
		bad("metadata.vendor: required")
	case !slices.Contains(vendors, p.Metadata.Vendor):
		bad("metadata.vendor: %q is not supported (allowed: %s)", p.Metadata.Vendor, strings.Join(vendors, ", "))
	}

	sourceIDs := map[string]bool{}
	for i, s := range p.Metadata.Sources {
		at := fmt.Sprintf("metadata.sources[%d]", i)
		switch {
		case s.ID == "":
			bad("%s.id: required", at)
		case sourceIDs[s.ID]:
			bad("%s.id: duplicate %q", at, s.ID)
		}
		sourceIDs[s.ID] = true
		if u, err := url.Parse(s.URL); s.URL == "" || err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
			bad("%s.url: an http(s) URL is required, got %q", at, s.URL)
		}
	}

	checkRenames := func(at string, rs []Rename) {
		seen := map[string]bool{}
		for i, r := range rs {
			if r.From == "" {
				bad("%s[%d].from: required", at, i)
			} else if seen[r.From] {
				bad("%s[%d].from: duplicate %q", at, i, r.From)
			}
			seen[r.From] = true
			if !otelName.MatchString(r.To) {
				bad("%s[%d].to: %q is not a valid OTel attribute name", at, i, r.To)
			}
		}
	}
	checkRenames("attributes", p.Attributes)

	if len(p.Metrics) == 0 {
		bad("metrics: at least one entry is required")
	}
	froms := map[string]int{}
	for i, m := range p.Metrics {
		at := fmt.Sprintf("metrics[%d]", i)
		if m.From != "" {
			at = fmt.Sprintf("metrics[%d] (%s)", i, m.From)
		}
		if m.From == "" {
			bad("%s.from: required", at)
		} else if j, dup := froms[m.From]; dup {
			bad("%s.from: duplicate of metrics[%d]", at, j)
		} else {
			froms[m.From] = i
		}
		if !slices.Contains(fromTypes, m.FromType) {
			bad("%s.from_type: %q is not one of %s", at, m.FromType, strings.Join(fromTypes, ", "))
		}
		if !otelName.MatchString(m.To) {
			bad("%s.to: %q is not a valid OTel metric name", at, m.To)
		}
		if !slices.Contains(toTypes, m.ToType) {
			bad("%s.to_type: %q is not one of %s", at, m.ToType, strings.Join(toTypes, ", "))
		}
		if m.Monotonic && m.ToType != "sum" {
			bad("%s.monotonic: only allowed with to_type sum", at)
		}
		if m.Unit == "" || !unitRe.MatchString(m.Unit) {
			bad("%s.unit: %q is not a valid UCUM unit", at, m.Unit)
		}
		if !(m.Scale > 0) || math.IsInf(m.Scale, 0) {
			bad("%s.scale: must be a finite number greater than 0, got %v", at, m.Scale)
		}
		for _, k := range sortedKeys(m.Where) {
			if !otelName.MatchString(k) {
				bad("%s.where: %q is not a valid OTel attribute name", at, k)
			}
			if m.Where[k] == "" {
				bad("%s.where.%s: value required", at, k)
			}
		}
		checkRenames(at+".attributes", m.Attributes)
		gaugeToCounter := m.FromType == "gauge" && m.ToType == "sum" && m.Monotonic
		switch {
		case m.Read != "" && m.Read != "rate":
			bad("%s.read: %q is not supported (allowed: rate)", at, m.Read)
		case m.Read != "" && !gaugeToCounter:
			bad("%s.read: only for from_type gauge to a monotonic sum (count and rate sources imply their read)", at)
		case m.Read == "" && gaugeToCounter:
			bad("%s.read: required for a gauge to a monotonic sum: say how the counter gives the gauge's value (rate)", at)
		}
		ops := map[string]bool{}
		for _, k := range sortedKeys(m.Fold) {
			if !otelName.MatchString(k) {
				bad("%s.fold: %q is not a valid OTel attribute name", at, k)
			}
			if _, ok := m.Where[k]; ok {
				bad("%s.fold.%s: also in where", at, k)
			}
			if !slices.Contains(foldOps, m.Fold[k]) {
				bad("%s.fold.%s: %q is not one of %s", at, k, m.Fold[k], strings.Join(foldOps, ", "))
			}
			ops[m.Fold[k]] = true
		}
		if len(ops) > 1 {
			bad("%s.fold: every attribute must use the same operation", at)
		}
		if len(m.Sources) == 0 {
			bad("%s.sources: at least one source is required", at)
		}
		for _, s := range m.Sources {
			if !sourceIDs[s] {
				bad("%s.sources: %q is not in metadata.sources", at, s)
			}
		}
	}
	return errs
}

func sortedKeys(m map[string]string) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
