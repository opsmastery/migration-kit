package backend

import (
	"testing"
	"time"
)

// The recorded firing history of the seeded detector, 2026-12-24 21:00 to
// 22:00 UTC: one event, closed.
func TestDecodeDavisEventsFixture(t *testing.T) {
	evs, err := DecodeDavisEvents(grailFixture(t, "query_davis_events_detector.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 {
		t.Fatalf("%d events, want 1", len(evs))
	}
	e := evs[0]
	if e.Status != "CLOSED" || e.Name != "tvt seed: checkout errors high" || e.SettingsSchemaID != "builtin:davis.anomaly-detectors" ||
		e.SettingsObjectID == "" || e.Fields["region"] != "us-east" ||
		!e.Start.Equal(time.Date(2026, 12, 24, 21, 20, 0, 0, time.UTC)) || !e.End.Equal(time.Date(2026, 12, 24, 21, 36, 0, 0, time.UTC)) {
		t.Errorf("event = %+v", e)
	}
}

func TestDecodeDavisEventsRefuses(t *testing.T) {
	const head = `{"state":"SUCCEEDED","result":{"records":[`
	for name, body := range map[string]string{
		"running":      `{"state":"RUNNING"}`,
		"no result":    `{"state":"SUCCEEDED"}`,
		"no id":        head + `{"event.status":"CLOSED","event.start":"2026-12-24T21:20:00Z","event.end":"2026-12-24T21:36:00Z","timestamp":"2026-12-24T21:38:00Z"}]}}`,
		"odd status":   head + `{"event.id":"1","event.status":"MERGED","event.start":"2026-12-24T21:20:00Z","timestamp":"2026-12-24T21:38:00Z"}]}}`,
		"no start":     head + `{"event.id":"1","event.status":"ACTIVE","timestamp":"2026-12-24T21:38:00Z"}]}}`,
		"no timestamp": head + `{"event.id":"1","event.status":"ACTIVE","event.start":"2026-12-24T21:20:00Z"}]}}`,
		"closed open":  head + `{"event.id":"1","event.status":"CLOSED","event.start":"2026-12-24T21:20:00Z","timestamp":"2026-12-24T21:38:00Z"}]}}`,
		"end first":    head + `{"event.id":"1","event.status":"CLOSED","event.start":"2026-12-24T21:20:00Z","event.end":"2026-12-24T21:00:00Z","timestamp":"2026-12-24T21:38:00Z"}]}}`,
		"not json":     `<html>`,
	} {
		if _, err := DecodeDavisEvents([]byte(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// No record is a complete answer: the detector did not fire.
	if evs, err := DecodeDavisEvents([]byte(head + `]}}`)); err != nil || len(evs) != 0 {
		t.Errorf("empty result: %v %v", evs, err)
	}
}

// The recorded series that made the detector fire: us-east at 5000, over
// the threshold of 1000, from 21:20.
func TestFiringSeriesFixture(t *testing.T) {
	ss, err := DecodeGrailTimeseries(grailFixture(t, "query_timeseries_errors_firing.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 1 || ss[0].Key() != `{region="us-east"}` {
		t.Fatalf("series = %+v", ss)
	}
	var over []time.Time
	for _, p := range ss[0].Points {
		if p.V > 1000 {
			over = append(over, p.T)
		}
	}
	if len(over) < 3 || !over[0].Equal(time.Date(2026, 12, 24, 21, 20, 0, 0, time.UTC)) {
		t.Errorf("points over the threshold: %v", over)
	}
}
