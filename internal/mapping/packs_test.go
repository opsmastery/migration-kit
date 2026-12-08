package mapping

import (
	"bytes"
	"io/fs"
	"os"
	"path"
	"reflect"
	"testing"
)

// repo is the repository root, seen from this package's directory.
var repo = os.DirFS("../..")

// Every pack in the repository loads, with no conflicts, so CI rejects a
// broken pack.
func TestRepoPacksLoad(t *testing.T) {
	s, err := Load(repo, "mappings")
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Packs()) == 0 {
		t.Fatal("no packs found under mappings/")
	}
	e, ok := s.Lookup("datadog", "system.net.bytes_rcvd")
	if !ok || e.To != "system.network.io" || e.Where["direction"] != "receive" || e.Simple() {
		t.Errorf("system.net.bytes_rcvd = %+v, %v", e, ok)
	}
}

// The plan's gate: every shipped pack round-trips. Load → Marshal → Load
// gives a deep-equal pack, a second Marshal gives identical bytes, and the
// file on disk is already in canonical form (after its leading comments).
func TestRepoPacksRoundTrip(t *testing.T) {
	files := repoPackFiles(t)
	for _, f := range files {
		t.Run(f, func(t *testing.T) {
			data, err := fs.ReadFile(repo, f)
			if err != nil {
				t.Fatal(err)
			}
			first, err := Parse(data)
			if err != nil {
				t.Fatal(err)
			}
			out, err := Marshal(first)
			if err != nil {
				t.Fatal(err)
			}
			second, err := Parse(out)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(first, second) {
				t.Errorf("pack changed after Marshal:\n%+v\n%+v", first, second)
			}
			again, err := Marshal(second)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(out, again) {
				t.Error("second Marshal is not byte-identical")
			}
			if body := stripLeadingComments(data); !bytes.Equal(body, out) {
				t.Errorf("%s is not in canonical form; rewrite it with mapping.Marshal", f)
			}
		})
	}
}

func repoPackFiles(t *testing.T) []string {
	t.Helper()
	var files []string
	err := fs.WalkDir(repo, "mappings", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && path.Ext(p) == ".yaml" {
			files = append(files, p)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(files) == 0 {
		t.Fatal("no packs found")
	}
	return files
}

func stripLeadingComments(b []byte) []byte {
	for bytes.HasPrefix(b, []byte("#")) {
		i := bytes.IndexByte(b, '\n')
		if i < 0 {
			return nil
		}
		b = b[i+1:]
	}
	return b
}

// The first pack's entry types are as checked against the hostmetrics
// metadata: none is Simple, because the pack renames host to host.name and
// every entry needs at least one other transform as well.
func TestHostPackShape(t *testing.T) {
	s, err := Load(repo, "mappings")
	if err != nil {
		t.Fatal(err)
	}
	var host *Pack
	for i, p := range s.Packs() {
		if p.Metadata.Name == "datadog-host" {
			host = &s.Packs()[i]
		}
	}
	if host == nil {
		t.Fatal("datadog-host pack missing")
	}
	if n := len(host.Metrics); n < 25 || n > 40 {
		t.Errorf("datadog-host has %d entries, want 25–40", n)
	}
	for _, m := range host.Metrics {
		e, _ := s.Lookup("datadog", m.From)
		if e.Simple() {
			t.Errorf("%s is Simple; the pack-wide host rename should prevent that", m.From)
		}
	}
}
