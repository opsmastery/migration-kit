package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"
)

// The snapshot is written owner-only, through a temporary file: a failed
// write leaves the previous snapshot as it was, and no temporary file.
func TestWriteSnapshot(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "snapshot.json")
	if err := writeSnapshot(out, map[string]int{"assets": 1}); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(out)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && fi.Mode().Perm() != 0o600 {
		t.Errorf("mode %v, want 0600", fi.Mode().Perm())
	}
	if err := writeSnapshot(out, map[string]any{"bad": func() {}}); err == nil {
		t.Fatal("encoding a function succeeded")
	}
	data, _ := os.ReadFile(out)
	if !strings.Contains(string(data), `"assets": 1`) {
		t.Errorf("the previous snapshot was changed: %s", data)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Errorf("%d files left in the folder, want 1", len(entries))
	}
}

// A symlink to a file is refused: a planted link must not overwrite the
// file it points to.
func TestWriteSnapshotSymlink(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "victim.conf")
	if err := os.WriteFile(target, []byte("keep"), 0o600); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "snapshot.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if err := writeSnapshot(link, map[string]int{"assets": 2}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("err = %v", err)
	}
	if data, _ := os.ReadFile(target); string(data) != "keep" {
		t.Errorf("the link's target was changed: %s", data)
	}
}

// A dangling symlink is refused, not followed to create a file where it
// points (it may be planted in a shared folder).
func TestWriteSnapshotDanglingSymlink(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "snapshot.json")
	target := filepath.Join(dir, "elsewhere", "config.json")
	if err := os.Symlink(target, link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	if err := writeSnapshot(link, map[string]int{"assets": 3}); err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("err = %v", err)
	}
	if _, err := os.Stat(target); err == nil {
		t.Error("created the dangling link's target")
	}
}

// A bad output path fails before any Datadog call (no keys are set here).
func TestExtractChecksOutputFirst(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "snapshot.json")
	if err := os.Symlink(filepath.Join(dir, "x"), link); err != nil {
		t.Skip("symlinks not available:", err)
	}
	t.Setenv("DATADOG_API_KEY", "")
	err := extractRun(context.Background(), "datadog", link, ddConn{}, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Errorf("err = %v", err)
	}
}

// A missing output in a writable folder passes the check and leaves no
// probe file behind.
func TestCheckOutputProbe(t *testing.T) {
	dir := t.TempDir()
	if err := checkOutput(filepath.Join(dir, "snapshot.json")); err != nil {
		t.Fatal(err)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("%d files left", len(entries))
	}
	if err := checkOutput(filepath.Join(dir, "missing", "snapshot.json")); err == nil {
		t.Error("a missing folder passed the check")
	}
}

// extract --source dynatrace against a local server holding the recorded
// tenant answers writes the golden snapshot, apart from the time.
func TestExtractDynatrace(t *testing.T) {
	const fixtures = "../../testdata/dynatrace"
	const docs = "/platform/document/v1/documents"
	files := map[string]string{
		"/platform/classic/environment-api/v2/settings/objects": "settings_builtin_davis_anomaly-detectors.json",
		"/platform/slo/v1/slos":                                 "slos.json",
		docs:                                                    "documents.json",
		docs + "/00000000-0000-4000-8000-000000000002/content": "document_1_content.json",
		docs + "/00000000-0000-4000-8000-000000000003/content": "document_2_content.json",
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		name, ok := files[r.URL.Path]
		if !ok || r.Method != http.MethodGet || r.Header.Get("Authorization") != "Bearer a-platform-token" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		b, err := os.ReadFile(filepath.Join(fixtures, "platform", name))
		if err != nil {
			t.Error(err)
		}
		_, _ = w.Write(b)
	}))
	defer srv.Close()

	conn := ddConn{apiURL: srv.URL, caFile: writeCA(t, srv)}
	out := filepath.Join(t.TempDir(), "snapshot.json")
	var summary bytes.Buffer

	t.Setenv("DT_ENVIRONMENT", "")
	t.Setenv("DT_PLATFORM_TOKEN", "a-platform-token")
	if err := extractRun(context.Background(), "dynatrace", out, conn, &summary); err == nil || !strings.Contains(err.Error(), "DT_ENVIRONMENT") {
		t.Errorf("without an environment: err = %v", err)
	}
	t.Setenv("DT_ENVIRONMENT", "abc12345.apps.dynatrace.com")
	if err := extractRun(context.Background(), "dynatrace", out, conn, &summary); err == nil || !strings.Contains(err.Error(), "invalid environment") {
		t.Errorf("with a host for an environment: err = %v", err)
	}
	t.Setenv("DT_ENVIRONMENT", "abc12345")
	if err := extractRun(context.Background(), "dynatrace", out, ddConn{apiURL: "http://127.0.0.1:1"}, &summary); err == nil || !strings.Contains(err.Error(), "https only") {
		t.Errorf("with a plain http --api-url: err = %v", err)
	}
	if _, err := os.Stat(out); err == nil {
		t.Fatal("a failed run left a snapshot")
	}

	if err := extractRun(context.Background(), "dynatrace", out, conn, &summary); err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"Extracted 4 assets from Dynatrace", "Left out 4 ready-made documents", "Not read: classic dashboards, metric events and classic SLOs"} {
		if !strings.Contains(summary.String(), s) {
			t.Errorf("summary lacks %q:\n%s", s, summary.String())
		}
	}
	var got, want map[string]any
	for path, v := range map[string]*map[string]any{out: &got, filepath.Join(fixtures, "snapshot.json"): &want} {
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
		t.Errorf("the snapshot differs from %s/snapshot.json", fixtures)
	}
	if fi, err := os.Stat(out); err != nil || fi.Mode().Perm() != 0o600 {
		t.Errorf("snapshot mode = %v, %v; want owner-only", fi.Mode(), err)
	}
}
