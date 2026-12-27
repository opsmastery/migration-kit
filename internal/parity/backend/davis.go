package backend

import (
	"encoding/json"
	"fmt"
	"sort"
	"time"
)

// DavisEvent is one record of a DQL read of dt.davis.events: the state of
// a Davis event as of Timestamp. An event that changes state is stored
// again under the same ID, so one event may come back as several records.
type DavisEvent struct {
	ID        string
	Timestamp time.Time
	// Status is ACTIVE or CLOSED.
	Status string
	Start  time.Time
	// End is the event's end. On an ACTIVE event it is not the end of the
	// firing: the event is still open.
	End time.Time
	// SettingsObjectID and SettingsSchemaID name the settings object that
	// raised the event. For a Davis anomaly detector the object id is the
	// id opsmk extract gives the monitor.
	SettingsObjectID string
	SettingsSchemaID string
	Name             string
	// Fields holds every string field of the record, the dimensions of
	// the detector's query among them.
	Fields map[string]string
}

// DecodeDavisEvents reads the result of a DQL query on dt.davis.events
// (the body of POST /platform/storage/query/v1/query:execute once its
// state is SUCCEEDED). Records are returned oldest first.
//
// Only the decoder exists: opsmk sends no DQL of its own. A query on
// events is billed by the bytes it scans, so the recorded result in
// testdata/dynatrace/platform was captured once, with approval.
func DecodeDavisEvents(body []byte) ([]DavisEvent, error) {
	var resp struct {
		State  string `json:"state"`
		Result *struct {
			Records []map[string]json.RawMessage `json:"records"`
		} `json:"result"`
	}
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("davis events: %w", err)
	}
	// A result that is not complete is a failed read, never a short one.
	if resp.State != "SUCCEEDED" || resp.Result == nil {
		return nil, fmt.Errorf("davis events: query state %q, not SUCCEEDED", resp.State)
	}
	out := make([]DavisEvent, 0, len(resp.Result.Records))
	for i, rec := range resp.Result.Records {
		e := DavisEvent{Fields: map[string]string{}}
		for name, raw := range rec {
			var text string
			if json.Unmarshal(raw, &text) == nil {
				e.Fields[name] = text
			}
		}
		e.ID, e.Status, e.Name = e.Fields["event.id"], e.Fields["event.status"], e.Fields["event.name"]
		e.SettingsObjectID, e.SettingsSchemaID = e.Fields["dt.settings.object_id"], e.Fields["dt.settings.schema_id"]
		if e.ID == "" {
			return nil, fmt.Errorf("davis events: record %d has no event.id", i+1)
		}
		if e.Status != "ACTIVE" && e.Status != "CLOSED" {
			return nil, fmt.Errorf("davis events: record %d (%s): event.status %q is neither ACTIVE nor CLOSED", i+1, e.ID, e.Status)
		}
		var err error
		if e.Start, err = time.Parse(time.RFC3339Nano, e.Fields["event.start"]); err != nil {
			return nil, fmt.Errorf("davis events: record %d (%s): event.start: %w", i+1, e.ID, err)
		}
		if e.Timestamp, err = time.Parse(time.RFC3339Nano, e.Fields["timestamp"]); err != nil {
			return nil, fmt.Errorf("davis events: record %d (%s): timestamp: %w", i+1, e.ID, err)
		}
		if end := e.Fields["event.end"]; end != "" {
			if e.End, err = time.Parse(time.RFC3339Nano, end); err != nil {
				return nil, fmt.Errorf("davis events: record %d (%s): event.end: %w", i+1, e.ID, err)
			}
		}
		if e.Status == "CLOSED" && (e.End.IsZero() || e.End.Before(e.Start)) {
			return nil, fmt.Errorf("davis events: record %d (%s): a closed event needs an end at or after its start", i+1, e.ID)
		}
		out = append(out, e)
	}
	sort.SliceStable(out, func(a, b int) bool {
		if !out[a].Timestamp.Equal(out[b].Timestamp) {
			return out[a].Timestamp.Before(out[b].Timestamp)
		}
		return out[a].ID < out[b].ID
	})
	return out, nil
}
