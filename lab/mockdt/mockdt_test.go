package main

import (
	"bytes"
	"encoding/json"
	"encoding/pem"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/opsmastery/migration-kit/internal/cli"
)

var fixtures = filepath.Join("..", "..", "testdata", "dynatrace")

func mock(t *testing.T) *httptest.Server {
	t.Helper()
	tn, err := loadTenant(filepath.Join(fixtures, "platform"))
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewTLSServer(tn.handler())
	t.Cleanup(srv.Close)
	return srv
}

// opsmk extract --source dynatrace reads the mock through --api-url and
// --ca-file, and writes the golden snapshot, apart from the time.
func TestExtractFromMock(t *testing.T) {
	srv := mock(t)
	dir := t.TempDir()
	ca := filepath.Join(dir, "ca.pem")
	if err := os.WriteFile(ca, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: srv.Certificate().Raw}), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("DT_ENVIRONMENT", Environment)
	t.Setenv("DT_PLATFORM_TOKEN", Token)
	snap := filepath.Join(dir, "snapshot.json")
	root := cli.NewRoot()
	var out bytes.Buffer
	root.SetOut(&out)
	root.SetErr(&out)
	root.SetArgs([]string{"extract", "--source", "dynatrace", "--api-url", srv.URL, "--ca-file", ca, "-o", snap})
	if err := root.Execute(); err != nil {
		t.Fatal(err, out.String())
	}
	if !strings.Contains(out.String(), "Extracted 4 assets from Dynatrace") || !strings.Contains(out.String(), "Left out 4 ready-made documents") {
		t.Errorf("summary:\n%s", out.String())
	}
	var got, want map[string]any
	for path, v := range map[string]*map[string]any{snap: &got, filepath.Join(fixtures, "snapshot.json"): &want} {
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(b, v); err != nil {
			t.Fatal(err)
		}
		delete(*v, "extractedAt")
	}
	if !reflect.DeepEqual(got, want) {
		t.Error("the snapshot read from the mock differs from testdata/dynatrace/snapshot.json")
	}
}

func TestMockRefusals(t *testing.T) {
	srv := mock(t)
	do := func(method, path, token string) (int, string) {
		t.Helper()
		req, err := http.NewRequest(method, srv.URL+path, nil)
		if err != nil {
			t.Fatal(err)
		}
		if token != "" {
			req.Header.Set("Authorization", "Bearer "+token)
		}
		resp, err := srv.Client().Do(req)
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = resp.Body.Close() }()
		b, _ := io.ReadAll(resp.Body)
		return resp.StatusCode, string(b)
	}
	cases := []struct {
		method, path, token string
		status              int
		holds               string
	}{
		{"GET", slosPath, Token, 200, `"slos"`},
		{"GET", slosPath, "", 401, `"code":401`},
		{"GET", slosPath, "another-token", 401, "mockdt"},
		{"POST", slosPath, Token, 405, "GET only"},
		{"DELETE", documentsPath + "/00000000-0000-4000-8000-000000000002", Token, 405, "GET only"},
		{"POST", "/platform/storage/query/v1/query:execute", Token, 405, "GET only"},
		{"GET", settingsPath + "?schemaIds=builtin:davis.anomaly-detectors", Token, 200, "tvt seed: checkout errors high"},
		{"GET", settingsPath + "?schemaIds=builtin:anomaly-detection.metric-events", Token, 200, `"totalCount":0`},
		{"GET", documentsPath + "/dynatrace.clouds.AWS-overview-classic/content", Token, 404, "ready-made"},
		{"GET", documentsPath + "/nope/content", Token, 404, "no such document"},
		{"GET", "/platform/classic/config/v1/dashboards", Token, 404, "no such endpoint"},
	}
	for _, c := range cases {
		status, body := do(c.method, c.path, c.token)
		if status != c.status || !strings.Contains(body, c.holds) {
			t.Errorf("%s %s: %d %s; want %d holding %q", c.method, c.path, status, body, c.status, c.holds)
		}
	}
}

func TestLoopbackOnly(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:8444", "localhost:8444", "[::1]:8444"} {
		if err := loopback(addr); err != nil {
			t.Errorf("%s: %v", addr, err)
		}
	}
	for _, addr := range []string{"0.0.0.0:8444", ":8444", "192.0.2.1:8444", "example.com:8444"} {
		if err := loopback(addr); err == nil {
			t.Errorf("%s was accepted", addr)
		}
	}
	if err := run([]string{"-addr", "0.0.0.0:8444"}); err == nil || !strings.Contains(err.Error(), "loopback only") {
		t.Errorf("run on a public address: %v", err)
	}
}

func TestLoadTenantNeedsEveryFile(t *testing.T) {
	if _, err := loadTenant(t.TempDir()); err == nil {
		t.Error("an empty folder was accepted")
	}
}
