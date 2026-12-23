package main

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
)

// Token is the only platform token the mock answers. It is a fixed test
// value, not a secret, so the mock never needs a real token.
const Token = "mockdt-platform-token-not-a-secret"

// Environment is the environment ID the fixtures are scrubbed to.
const Environment = "abc12345"

const (
	settingsPath  = "/platform/classic/environment-api/v2/settings/objects"
	slosPath      = "/platform/slo/v1/slos"
	documentsPath = "/platform/document/v1/documents"
	detectors     = "builtin:davis.anomaly-detectors"
)

// tenant is the recorded answers of a Dynatrace tenant, as files
// (testdata/dynatrace/platform): the detector list, the SLO list, the
// document list, and document_<n>_content.json for the n-th document of
// the list that no Dynatrace app shipped.
type tenant struct {
	detectors, slos, documents []byte
	content                    map[string][]byte // document id -> content
	readyMade                  map[string]bool
}

func loadTenant(dir string) (*tenant, error) {
	t := &tenant{content: map[string][]byte{}, readyMade: map[string]bool{}}
	read := func(name string) ([]byte, error) {
		b, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if !json.Valid(b) {
			return nil, fmt.Errorf("%s: not JSON", name)
		}
		return b, nil
	}
	var err error
	if t.detectors, err = read("settings_builtin_davis_anomaly-detectors.json"); err != nil {
		return nil, err
	}
	if t.slos, err = read("slos.json"); err != nil {
		return nil, err
	}
	if t.documents, err = read("documents.json"); err != nil {
		return nil, err
	}
	var list struct {
		Documents []struct {
			ID          string  `json:"id"`
			OriginAppID *string `json:"originAppId"`
		} `json:"documents"`
	}
	if err := json.Unmarshal(t.documents, &list); err != nil {
		return nil, fmt.Errorf("documents.json: %w", err)
	}
	n := 0
	for _, d := range list.Documents {
		if d.OriginAppID != nil && *d.OriginAppID != "" {
			t.readyMade[d.ID] = true
			continue
		}
		n++
		if t.content[d.ID], err = read(fmt.Sprintf("document_%d_content.json", n)); err != nil {
			return nil, err
		}
	}
	return t, nil
}

// fail answers in Dynatrace's error envelope.
func fail(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]any{"error": map[string]any{"code": status, "message": message}})
}

// handler serves the four endpoints the reader uses. It answers GET
// only, and only with the mock's token. The refusals are the mock's own
// words: no refusal of these endpoints was recorded from a tenant.
func (t *tenant) handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			fail(w, http.StatusMethodNotAllowed, "mockdt: GET only, the reader never writes")
			return
		}
		if r.Header.Get("Authorization") != "Bearer "+Token {
			fail(w, http.StatusUnauthorized, "mockdt: send the mock's token as a Bearer token")
			return
		}
		send := func(b []byte) {
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(b)
		}
		switch p := r.URL.Path; {
		case p == settingsPath:
			if r.URL.Query().Get("schemaIds") != detectors {
				// What the tenant answered for a schema with no objects.
				send([]byte(`{"items":[],"totalCount":0,"pageSize":500}`))
				return
			}
			send(t.detectors)
		case p == slosPath:
			send(t.slos)
		case p == documentsPath:
			send(t.documents)
		case strings.HasPrefix(p, documentsPath+"/") && strings.HasSuffix(p, "/content"):
			id := strings.TrimSuffix(strings.TrimPrefix(p, documentsPath+"/"), "/content")
			switch b, ok := t.content[id]; {
			case ok:
				send(b)
			case t.readyMade[id]:
				fail(w, http.StatusNotFound, "mockdt: the content of a ready-made document is not in the fixtures")
			default:
				fail(w, http.StatusNotFound, "mockdt: no such document")
			}
		default:
			fail(w, http.StatusNotFound, "mockdt: no such endpoint: "+p)
		}
	})
}
