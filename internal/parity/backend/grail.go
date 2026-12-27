package backend

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"time"
)

// DecodeGrailTimeseries reads the result of a Dynatrace DQL "timeseries"
// query (the body of POST /platform/storage/query/v1/query:execute once
// its state is SUCCEEDED) into series.
//
// A record holds a timeframe, an interval in nanoseconds, one string field
// per "by:" dimension and one array per aggregation, with a value or null
// for each interval. Each array becomes a series whose labels are the
// record's dimensions; with more than one array in a record, the label
// "field" names the aggregation. A null is a gap and gives no point.
//
// Only the decoder exists: opsmk sends no DQL of its own yet. It is here so
// the recorded results in testdata/dynatrace/platform have a pinned
// reading before the Dynatrace side of panel parity is built on them.
func DecodeGrailTimeseries(body []byte) ([]Series, error) {
	var resp struct {
		State  string `json:"state"`
		Result *struct {
			Records []map[string]json.RawMessage `json:"records"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("grail: %w", err)
	}
	// A result that is not complete is a failed read, never a short one.
	if resp.State != "SUCCEEDED" || resp.Result == nil {
		return nil, fmt.Errorf("grail: query state %q, not SUCCEEDED", resp.State)
	}
	var out []Series
	for i, rec := range resp.Result.Records {
		var tf struct {
			Start time.Time `json:"start"`
		}
		if err := json.Unmarshal(rec["timeframe"], &tf); err != nil || tf.Start.IsZero() {
			return nil, fmt.Errorf("grail: record %d has no timeframe", i+1)
		}
		var ivText string
		if err := json.Unmarshal(rec["interval"], &ivText); err != nil {
			return nil, fmt.Errorf("grail: record %d has no interval", i+1)
		}
		ns, err := strconv.ParseInt(ivText, 10, 64)
		if err != nil || ns <= 0 {
			return nil, fmt.Errorf("grail: record %d: interval %q is not a positive number of nanoseconds", i+1, ivText)
		}
		step := time.Duration(ns)

		labels := map[string]string{}
		arrays := map[string][]*float64{}
		var fields []string
		for name, raw := range rec {
			if name == "timeframe" || name == "interval" {
				continue
			}
			var text string
			if json.Unmarshal(raw, &text) == nil {
				labels[name] = text
				continue
			}
			var vals []*float64
			if json.Unmarshal(raw, &vals) == nil {
				arrays[name] = vals
				fields = append(fields, name)
				continue
			}
			if string(raw) == "null" {
				continue // a dimension with no value on this series
			}
			return nil, fmt.Errorf("grail: record %d: field %q is neither a string nor an array of numbers", i+1, name)
		}
		if len(fields) == 0 {
			return nil, fmt.Errorf("grail: record %d has no series array", i+1)
		}
		sort.Strings(fields)
		for _, f := range fields {
			s := Series{Labels: map[string]string{}}
			for k, v := range labels {
				s.Labels[k] = v
			}
			if len(fields) > 1 {
				s.Labels["field"] = f
			}
			for j, v := range arrays[f] {
				if v != nil {
					s.Points = append(s.Points, Point{T: tf.Start.Add(time.Duration(j) * step), V: *v})
				}
			}
			out = append(out, s)
		}
	}
	if out == nil {
		return nil, errors.New("grail: the result has no records")
	}
	sort.SliceStable(out, func(a, b int) bool { return out[a].Key() < out[b].Key() })
	return out, nil
}
