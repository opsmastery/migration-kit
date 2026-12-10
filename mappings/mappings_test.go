package mappings

import (
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"testing"
)

// Every pack on disk is embedded, so a new vendor folder cannot be missed.
func TestEveryPackIsEmbedded(t *testing.T) {
	var onDisk, embedded []string
	if err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Ext(p) == ".yaml" {
			onDisk = append(onDisk, filepath.ToSlash(p))
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if err := fs.WalkDir(FS, ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			embedded = append(embedded, p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	sort.Strings(onDisk)
	sort.Strings(embedded)
	if len(onDisk) == 0 || len(onDisk) != len(embedded) {
		t.Fatalf("on disk %v, embedded %v", onDisk, embedded)
	}
	for i := range onDisk {
		if onDisk[i] != embedded[i] {
			t.Errorf("on disk %s, embedded %s", onDisk[i], embedded[i])
		}
	}
	if _, err := os.Stat("README.md"); err != nil {
		t.Error(err)
	}
}
