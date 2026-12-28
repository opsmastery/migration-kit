package backend

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func grailFixture(t *testing.T, name string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Join("..", "..", "..", "testdata", "dynatrace", "platform", name))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

// The recorded results of the three seeded metrics, 2026-12-19 22:00 to
// 23:30 UTC at one minute. Each has a pinned reading.
func TestDecodeGrailTimeseriesFixtures(t *testing.T) {
	start := time.Date(2026, 12, 19, 22, 0, 0, 0, time.UTC)
	for _, c := range []struct {
		file    string
		keys    []string
		points  int // of the first series
		firstAt time.Duration
		first   float64
	}{
		{"query_timeseries_requests.json", []string{`{region="eu-central"}`, `{region="us-east"}`, `{region="us-west"}`}, 0, 0, 0},
		{"query_timeseries_errors.json", []string{`{region="eu-central"}`, `{region="us-east"}`, `{region="us-west"}`}, 0, 0, 0},
		{"query_timeseries_cart_value.json", []string{`{region="us-east"}`}, 32, 27 * time.Minute, 40.5},
	} {
		ss, err := DecodeGrailTimeseries(grailFixture(t, c.file))
		if err != nil {
			t.Fatalf("%s: %v", c.file, err)
		}
		var keys []string
		for _, s := range ss {
			keys = append(keys, s.Key())
			if len(s.Points) == 0 {
				t.Errorf("%s: series %s has no points", c.file, s.Key())
			}
			for _, p := range s.Points {
				if p.T.Before(start) || !p.T.Before(start.Add(90*time.Minute)) {
					t.Errorf("%s: point at %s is outside the window", c.file, p.T)
				}
			}
		}
		if strings.Join(keys, " ") != strings.Join(c.keys, " ") {
			t.Errorf("%s: series %v, want %v", c.file, keys, c.keys)
		}
		if c.points > 0 {
			s := ss[0]
			if len(s.Points) != c.points || !s.Points[0].T.Equal(start.Add(c.firstAt)) || s.Points[0].V != c.first {
				t.Errorf("%s: %d points, first %v", c.file, len(s.Points), s.Points[0])
			}
		}
	}
}

func TestDecodeGrailTimeseriesRefuses(t *testing.T) {
	for name, body := range map[string]string{
		"running":      `{"state":"RUNNING","progress":40}`,
		"no result":    `{"state":"SUCCEEDED"}`,
		"no records":   `{"state":"SUCCEEDED","result":{"records":[]}}`,
		"no timeframe": `{"state":"SUCCEEDED","result":{"records":[{"interval":"60000000000","a":[1]}]}}`,
		"bad interval": `{"state":"SUCCEEDED","result":{"records":[{"timeframe":{"start":"2026-12-19T22:00:00Z"},"interval":"0","a":[1]}]}}`,
		"no array":     `{"state":"SUCCEEDED","result":{"records":[{"timeframe":{"start":"2026-12-19T22:00:00Z"},"interval":"60000000000","region":"x"}]}}`,
		"odd field":    `{"state":"SUCCEEDED","result":{"records":[{"timeframe":{"start":"2026-12-19T22:00:00Z"},"interval":"60000000000","a":{"b":1}}]}}`,
		"not json":     `<html>`,
	} {
		if _, err := DecodeGrailTimeseries([]byte(body)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

func TestDecodeGrailTimeseriesTwoAggregations(t *testing.T) {
	ss, err := DecodeGrailTimeseries([]byte(`{"state":"SUCCEEDED","result":{"records":[{"timeframe":{"start":"2026-12-19T22:00:00Z"},"interval":"60000000000","region":"x","a":[1,null,3],"b":[null,2]}]}}`))
	if err != nil {
		t.Fatal(err)
	}
	if len(ss) != 2 || ss[0].Key() != `{field="a",region="x"}` || len(ss[0].Points) != 2 || ss[0].Points[1].V != 3 ||
		!ss[0].Points[1].T.Equal(time.Date(2026, 12, 19, 22, 2, 0, 0, time.UTC)) || len(ss[1].Points) != 1 {
		t.Errorf("series = %+v", ss)
	}
}
