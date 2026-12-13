package mapping

import (
	"errors"
	"fmt"
	"io/fs"
	"path"
	"strings"
)

// Set is a group of packs loaded together, indexed by vendor and metric.
type Set struct {
	packs   []Pack
	entries map[string]map[string]Entry // vendor → vendor metric name → entry
}

// Entry is one metric mapping with the context of its pack.
type Entry struct {
	Metric
	Vendor         string
	Pack           string   // metadata.name of the pack
	PackAttributes []Rename // the pack-wide renames
}

// Load reads and validates every *.yaml file under dir in fsys, and checks
// the packs against each other. It reports every problem it finds.
func Load(fsys fs.FS, dir string) (*Set, error) {
	var packs []Pack
	var errs []error
	walkErr := fs.WalkDir(fsys, dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || path.Ext(p) != ".yaml" {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		pack, err := Parse(data)
		if err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", p, err))
			return nil
		}
		packs = append(packs, pack)
		return nil
	})
	if walkErr != nil {
		return nil, fmt.Errorf("mapping: %w", walkErr)
	}
	if len(errs) > 0 {
		return nil, errors.Join(errs...)
	}
	return NewSet(packs...)
}

// NewSet validates packs and indexes them. Two packs with the same name, or
// that map the same vendor metric, are a conflict.
func NewSet(packs ...Pack) (*Set, error) {
	s := &Set{entries: map[string]map[string]Entry{}}
	var errs []error
	names := map[string]bool{}
	for _, p := range packs {
		if verrs := p.Validate(); len(verrs) > 0 {
			errs = append(errs, fmt.Errorf("pack %q: %w", p.Metadata.Name, errors.Join(verrs...)))
			continue
		}
		if names[p.Metadata.Name] {
			errs = append(errs, fmt.Errorf("pack %q: metadata.name is used by another pack", p.Metadata.Name))
			continue
		}
		names[p.Metadata.Name] = true
		byName := s.entries[p.Metadata.Vendor]
		if byName == nil {
			byName = map[string]Entry{}
			s.entries[p.Metadata.Vendor] = byName
		}
		for _, m := range p.Metrics {
			if prev, dup := byName[m.From]; dup {
				errs = append(errs, fmt.Errorf("%s metric %q is mapped by both pack %q and pack %q", p.Metadata.Vendor, m.From, prev.Pack, p.Metadata.Name))
				continue
			}
			byName[m.From] = Entry{Metric: m, Vendor: p.Metadata.Vendor, Pack: p.Metadata.Name, PackAttributes: p.Attributes}
		}
		s.packs = append(s.packs, p)
	}
	if len(errs) > 0 {
		return nil, fmt.Errorf("mapping: %w", errors.Join(errs...))
	}
	return s, nil
}

// Packs returns the packs in load order.
func (s *Set) Packs() []Pack { return s.packs }

// Len is the number of entries across all packs.
func (s *Set) Len() int {
	n := 0
	for _, byName := range s.entries {
		n += len(byName)
	}
	return n
}

// Lookup finds the entry for a vendor metric name.
func (s *Set) Lookup(vendor, name string) (Entry, bool) {
	e, ok := s.entries[strings.ToLower(vendor)][name]
	return e, ok
}

// Simple reports whether the name is the only thing that changes, so a
// query can use the OTel metric with no other rewrite. See
// mappings/README.md for why each condition matters.
func (e Entry) Simple() bool {
	return e.Scale == 1 &&
		e.ToType != "histogram" &&
		len(e.Where) == 0 &&
		len(e.Attributes) == 0 &&
		len(e.PackAttributes) == 0 &&
		e.typesCompatible() &&
		e.counterRead() == ""
}

// counterRead is how a query must read the OTel metric when a vendor count
// or rate maps to a monotonic sum. A bare Datadog query on a count or rate
// returns the per-interval count or per-second rate, but the OTel metric is
// a cumulative counter: a bare selector would read its running total. The
// writer adds increase() or rate() only when the source query asks for it
// (.as_count(), .as_rate()), so these entries are not simple until it can
// rewrite bare queries itself. Empty for every other entry.
func (e Entry) counterRead() string {
	switch e.read() {
	case "increase":
		return "read the cumulative counter with increase() over the query interval"
	case "rate":
		return "read the cumulative counter with rate()"
	}
	return ""
}

// read is how the cumulative OTel counter gives the vendor's value:
// increase for a count, rate for a rate or a gauge marked read: rate, ""
// when the OTel metric is read as is (or the types do not fit).
func (e Entry) read() string {
	if e.ToType != "sum" || !e.Monotonic {
		return ""
	}
	switch e.FromType {
	case "count":
		return "increase"
	case "rate":
		return "rate"
	case "gauge":
		return e.Read
	}
	return ""
}

// Blockers lists, in words, what the PromQL writer cannot apply for this
// entry. When it is empty the writer uses the entry (with Mapping); when
// not, the metric is written unmapped and listed as needing a transform.
func (e Entry) Blockers() []string {
	if e.typesCompatible() {
		return nil
	}
	return []string{e.conversion()}
}

func (e Entry) conversion() string {
	to := e.ToType
	if e.ToType == "sum" {
		to = map[bool]string{true: "monotonic sum", false: "non-monotonic sum"}[e.Monotonic]
	}
	return fmt.Sprintf("convert %s to %s", e.FromType, to)
}

// typesCompatible: a gauge stays a gauge (Prometheus stores a non-monotonic
// sum as a gauge too) or, with read: rate, is a per-second rate of a
// monotonic counter; a count or rate becomes a monotonic counter.
func (e Entry) typesCompatible() bool {
	switch e.FromType {
	case "gauge":
		return e.ToType == "gauge" || (e.ToType == "sum" && !e.Monotonic) || (e.ToType == "sum" && e.Monotonic && e.Read == "rate")
	case "count", "rate":
		return e.ToType == "sum" && e.Monotonic
	case "distribution":
		return e.ToType == "histogram"
	default:
		return false
	}
}

// Transforms lists, in words, what a query needs besides the new name:
// what the writer applies, then any Blockers. It is empty exactly when
// Simple is true.
func (e Entry) Transforms() []string {
	var t []string
	if e.Scale != 1 {
		t = append(t, fmt.Sprintf("scale by %v", e.Scale))
	}
	if len(e.Where) > 0 {
		var parts []string
		for _, k := range sortedKeys(e.Where) {
			parts = append(parts, k+"="+e.Where[k])
		}
		t = append(t, "select "+strings.Join(parts, ","))
	}
	if len(e.Attributes) > 0 || len(e.PackAttributes) > 0 {
		t = append(t, "rename attributes")
	}
	if r := e.counterRead(); r != "" {
		t = append(t, r)
	}
	if e.FromType == "distribution" && e.ToType == "histogram" {
		t = append(t, "read the histogram's buckets, sum and count")
	}
	for _, k := range sortedKeys(e.Fold) {
		t = append(t, e.Fold[k]+" over "+k)
	}
	if !e.typesCompatible() {
		t = append(t, e.conversion())
	}
	return t
}
