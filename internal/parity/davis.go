package parity

import (
	"sort"
	"time"

	"github.com/opsmastery/migration-kit/internal/parity/backend"
)

// AnomalyDetectorSchema is the settings schema of a Davis anomaly
// detector, the kind opsmk extract reads as a monitor.
const AnomalyDetectorSchema = "builtin:davis.anomaly-detectors"

// NoTranslatedRule is why a Dynatrace detector's parity is unproven: the
// source side's firings are known, and there is nothing to compare them
// with.
const NoTranslatedRule = "no translated rule yet: opsmk does not translate DQL, so the open side has no firings to compare"

// FiringsFromDavisEvents returns the firings of one Davis anomaly detector
// inside [start, end), by group. objectID is the detector's settings
// object id, the origin id of the monitor in the snapshot. dims are the
// dimensions the detector's query splits by; a group's key is those
// dimensions of the event, as LabelKey writes them.
//
// An event stored more than once counts once, in its latest state. An
// event still ACTIVE fires to the end of the window. Events of another
// detector, of another schema, or wholly outside the window are left out.
func FiringsFromDavisEvents(events []backend.DavisEvent, objectID string, dims []string, start, end time.Time) map[string][]Interval {
	latest := map[string]backend.DavisEvent{}
	for _, e := range events {
		if e.SettingsSchemaID != AnomalyDetectorSchema || e.SettingsObjectID != objectID {
			continue
		}
		if cur, ok := latest[e.ID]; !ok || !e.Timestamp.Before(cur.Timestamp) {
			latest[e.ID] = e
		}
	}
	ids := make([]string, 0, len(latest))
	for id := range latest {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	out := map[string][]Interval{}
	for _, id := range ids {
		e := latest[id]
		iv := Interval{Start: e.Start, End: e.End}
		if e.Status == "ACTIVE" {
			iv.End = end
		}
		if iv.Start.Before(start) {
			iv.Start = start
		}
		if iv.End.After(end) {
			iv.End = end
		}
		if !iv.Start.Before(iv.End) {
			continue
		}
		labels := map[string]string{}
		for _, d := range dims {
			if v, ok := e.Fields[d]; ok {
				labels[d] = v
			}
		}
		key := backend.LabelKey(labels)
		out[key] = append(out[key], iv)
	}
	for k := range out {
		out[k] = mergeIntervals(out[k])
	}
	return out
}

// SourceOnly is the result for an alert whose old firings are known and
// whose new side does not exist. It is unproven whatever the old side
// holds: with nothing to compare, no count of old firings is a pass or a
// fail.
func SourceOnly(old map[string][]Interval) Result {
	res := Result{Status: StatusUnproven}
	for _, ivs := range old {
		res.Old += len(ivs)
	}
	return res
}
