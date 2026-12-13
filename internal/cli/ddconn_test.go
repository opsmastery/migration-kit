package cli

import (
	"encoding/json"
	"encoding/pem"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// emptyDatadog serves an account with no assets over TLS and counts the
// requests that carried the API key.
func emptyDatadog(t *testing.T, keyed *int) *httptest.Server {
	t.Helper()
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("DD-API-KEY") == "k" {
			*keyed++
		}
		switch r.URL.Path {
		case "/proxy/api/v1/monitor":
			_, _ = w.Write([]byte(`[]`))
		case "/proxy/api/v1/dashboard":
			_, _ = w.Write([]byte(`{"dashboards":[]}`))
		case "/proxy/api/v1/slo":
			_, _ = w.Write([]byte(`{"data":[]}`))
		case "/proxy/api/v2/events":
			_ = json.NewEncoder(w).Encode(map[string]any{"data": []any{}})
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv
}

func writeCA(t *testing.T, srv *httptest.Server) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "ca.pem")
	b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw})
	if err := os.WriteFile(path, b, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestExtractAPIURLAndCAFile(t *testing.T) {
	t.Setenv("DATADOG_API_KEY", "k")
	t.Setenv("DATADOG_APP_KEY", "a")
	t.Setenv("DD_SITE", "")
	var keyed int
	srv := emptyDatadog(t, &keyed)
	ca := writeCA(t, srv)
	dir := t.TempDir()

	// Without the CA the server's certificate is not trusted.
	_, err := runCLI(t, "extract", "--api-url", srv.URL+"/proxy", "-o", filepath.Join(dir, "a.json"))
	if err == nil || !strings.Contains(err.Error(), "certificate") {
		t.Fatalf("without --ca-file: want a certificate error, got %v", err)
	}

	out := filepath.Join(dir, "b.json")
	got, err := runCLI(t, "extract", "--api-url", srv.URL+"/proxy/", "--ca-file", ca, "-o", out)
	if err != nil {
		t.Fatalf("with --ca-file: %v\n%s", err, got)
	}
	if !strings.Contains(got, "Extracted 0 assets") {
		t.Errorf("output: %s", got)
	}
	if _, err := os.Stat(out); err != nil {
		t.Errorf("snapshot not written: %v", err)
	}
	if keyed != 3 {
		t.Errorf("keyed requests = %d, want 3 (monitors, dashboards, SLOs)", keyed)
	}
}

func TestAPIURLRefused(t *testing.T) {
	t.Setenv("DATADOG_API_KEY", "k")
	t.Setenv("DATADOG_APP_KEY", "a")
	for _, tc := range []struct{ url, want string }{
		{"http://127.0.0.1:1", "https only"},
		{"https://", "no host"},
		{"https://user:pw@example.com", "user information"},
		{"https://example.com/?x=1", "query and fragment"},
		{"ftp://example.com", "https only"},
	} {
		_, err := runCLI(t, "extract", "--api-url", tc.url, "-o", filepath.Join(t.TempDir(), "x.json"))
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.url, tc.want, err)
		}
	}
}

func TestCAFileRefused(t *testing.T) {
	t.Setenv("DATADOG_API_KEY", "k")
	t.Setenv("DATADOG_APP_KEY", "a")
	bad := filepath.Join(t.TempDir(), "bad.pem")
	if err := os.WriteFile(bad, []byte("not a certificate"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err := runCLI(t, "extract", "--ca-file", bad, "-o", filepath.Join(t.TempDir(), "y.json"))
	if err == nil || !strings.Contains(err.Error(), "no PEM certificates") {
		t.Fatalf("want no PEM certificates, got %v", err)
	}
	_, err = runCLI(t, "extract", "--ca-file", filepath.Join(t.TempDir(), "missing.pem"), "-o", filepath.Join(t.TempDir(), "z.json"))
	if err == nil || !strings.Contains(err.Error(), "--ca-file") {
		t.Fatalf("want a --ca-file error, got %v", err)
	}
}

// The parity commands reach Datadog through the same flags.
func TestParityAlertsAPIURL(t *testing.T) {
	var keyed int
	srv := emptyDatadog(t, &keyed)
	ca := writeCA(t, srv)
	dir := t.TempDir()
	rules := filepath.Join(dir, "rules.yaml")
	if err := os.WriteFile(rules, []byte(testRules), 0o644); err != nil {
		t.Fatal(err)
	}
	prom := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{"status": "success", "data": map[string]any{"resultType": "matrix", "result": []any{}}})
	}))
	defer prom.Close()
	t0 := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	env := map[string]string{"DATADOG_API_KEY": "k", "DATADOG_APP_KEY": "a"}
	f := alertsFlags{conn: ddConn{apiURL: srv.URL + "/proxy", caFile: ca}, rules: rules, open: prom.URL,
		from: t0.Format(time.RFC3339), to: t0.Add(time.Hour).Format(time.RFC3339), step: time.Minute}
	var out strings.Builder
	if err := alertsRun(t.Context(), f, &out, func(k string) string { return env[k] }, time.Now); err != nil {
		t.Fatal(err, out.String())
	}
	if keyed == 0 {
		t.Error("no request reached the --api-url server")
	}
}
