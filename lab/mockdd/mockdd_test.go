package main

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/cli"
)

var estateDir = filepath.Join("..", "..", "testdata", "datadog", "estate")

// opsmk extract reads the whole estate from the mock through --api-url
// and --ca-file, and the snapshot holds every asset.
func TestExtractFromMock(t *testing.T) {
	e, err := loadEstate(estateDir)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(e.handler())
	defer srv.Close()
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DATADOG_API_KEY", APIKey)
	t.Setenv("DATADOG_APP_KEY", AppKey)
	t.Setenv("DD_SITE", "")
	snap := filepath.Join(dir, "snapshot.json")
	root := cli.NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"extract", "--api-url", srv.URL, "--ca-file", ca, "-o", snap})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	data, err := os.ReadFile(snap)
	if err != nil {
		t.Fatal(err)
	}
	var s struct {
		Assets []struct {
			Kind string `json:"kind"`
		} `json:"assets"`
	}
	if err := json.Unmarshal(data, &s); err != nil {
		t.Fatal(err)
	}
	kinds := map[string]int{}
	for _, a := range s.Assets {
		kinds[a.Kind]++
	}
	if kinds["monitor"] != len(e.monitors) || kinds["dashboard"] != len(e.dashIDs) || kinds["slo"] != len(e.slos) {
		t.Errorf("snapshot kinds %v, estate has %d monitors, %d dashboards, %d SLOs", kinds, len(e.monitors), len(e.dashIDs), len(e.slos))
	}
}

func TestMockRefusesWritesAndBadKeys(t *testing.T) {
	e, err := loadEstate(estateDir)
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(e.handler())
	defer srv.Close()
	do := func(method, key string) int {
		req, _ := http.NewRequest(method, srv.URL+"/api/v1/monitor", strings.NewReader("{}"))
		req.Header.Set("DD-API-KEY", key)
		req.Header.Set("DD-APPLICATION-KEY", AppKey)
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		_ = resp.Body.Close()
		return resp.StatusCode
	}
	if got := do(http.MethodGet, "wrong"); got != http.StatusForbidden {
		t.Errorf("bad key: HTTP %d, want 403", got)
	}
	if got := do(http.MethodPost, APIKey); got != http.StatusMethodNotAllowed {
		t.Errorf("POST: HTTP %d, want 405", got)
	}
	if got := do(http.MethodGet, APIKey); got != http.StatusOK {
		t.Errorf("GET: HTTP %d, want 200", got)
	}
}

// Monitor events come back in the v2 shape opsmk parity alerts reads.
func TestMockEvents(t *testing.T) {
	e, err := loadEstate(estateDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(e.events) == 0 {
		t.Fatal("estate has no events")
	}
	first := e.events[0]
	srv := httptest.NewServer(e.handler())
	defer srv.Close()
	req, _ := http.NewRequest(http.MethodGet, srv.URL+"/api/v2/events?filter[query]=@monitor.id:"+jsonNum(first.MonitorID), nil)
	req.Header.Set("DD-API-KEY", APIKey)
	req.Header.Set("DD-APPLICATION-KEY", AppKey)
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	var r struct {
		Data []struct {
			Attributes struct {
				Timestamp  string `json:"timestamp"`
				Attributes struct {
					Status    string `json:"status"`
					MonitorID int64  `json:"monitor_id"`
				} `json:"attributes"`
			} `json:"attributes"`
		} `json:"data"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&r); err != nil {
		t.Fatal(err)
	}
	if len(r.Data) == 0 {
		t.Fatal("no events for", first.MonitorID)
	}
	for _, d := range r.Data {
		if d.Attributes.Attributes.MonitorID != first.MonitorID || d.Attributes.Timestamp == "" {
			t.Errorf("event %+v", d)
		}
		switch d.Attributes.Attributes.Status {
		case "error", "warn", "ok":
		default:
			t.Errorf("status %q", d.Attributes.Attributes.Status)
		}
	}
}

func TestLoopbackOnly(t *testing.T) {
	if err := loopback("0.0.0.0:8443"); err == nil {
		t.Error("0.0.0.0 accepted")
	}
	for _, a := range []string{"127.0.0.1:8443", "localhost:1", "[::1]:2"} {
		if err := loopback(a); err != nil {
			t.Errorf("%s: %v", a, err)
		}
	}
}

func jsonNum(n int64) string { b, _ := json.Marshal(n); return string(b) }
