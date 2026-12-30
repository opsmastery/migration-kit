package lang

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"testing"

	"github.com/opsmastery/tvt/pkg/parse/syntaxtree"
)

// The syntax trees of Dynatrace queries are a contract with Telemetry
// Value Tracker: its parsers write them (dql.ParseTree for DQL,
// dtselector.ParseTree for metric selectors) and opsmk reads them to
// translate a query. The contract is tvt's golden file, a corpus of
// inputs with the tree or the error for each (tvt:
// pkg/parse/syntaxtree/testdata/golden.json).
// testdata/contract/tvt-syntaxtree holds a copy.
// scripts/sync-tvt-contract.sh makes the copy and records the tvt commit
// and the SHA-256 in source.json.
//
// These tests hold three things: the copy is the file tvt published, the
// tvt version this module builds against gives exactly the trees in the
// copy, and the copy holds no node kind and no field that opsmk has not
// been taught. The last one is the reader's side of the contract: tvt
// may add a kind without changing the format name, and a reader must
// refuse a kind it does not know.

const treeContractDir = "../../testdata/contract/tvt-syntaxtree"

// treeFormat is the form of the trees opsmk reads. It is written out
// here, and not taken from the tvt package, so that a new form in tvt
// fails this test until someone has read what changed.
const treeFormat = "tvt.syntaxtree/v1"

// The node kinds opsmk knows, per language, as docs/syntax-tree.md in
// tvt lists them. A kind that is not here is refused.
var (
	treeKindsDQL = []string{
		"alias", "binary", "boolean", "call", "dataObject", "duration", "field",
		"group", "identifier", "index", "list", "metricKey", "null", "number",
		"opaque", "order", "param", "string", "subquery", "unary", "variable",
	}
	treeKindsSelector = []string{
		"binary", "call", "duration", "group", "identifier", "metric", "number",
		"opaque", "string", "unary",
	}
)

// The JSON fields opsmk knows, per language, on a tree, a command, a
// transformation or a node.
var (
	treeFieldsDQL = []string{
		"args", "assumed", "commands", "dir", "end", "kind", "name", "ops",
		"pos", "reason", "text", "unknown", "value", "x",
	}
	treeFieldsSelector = []string{
		"args", "end", "hyphenated", "keys", "kind", "name", "ops", "pos",
		"selectors", "text", "transforms", "value", "x",
	}
)

type treeContractSource struct {
	Module  string            `json:"module"`
	Path    string            `json:"path"`
	Commit  string            `json:"commit"`
	Version string            `json:"version"`
	Files   map[string]string `json:"files"`
}

func readTreeContractSource(t *testing.T) treeContractSource {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(treeContractDir, "source.json"))
	if err != nil {
		t.Fatal(err)
	}
	var s treeContractSource
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&s); err != nil {
		t.Fatalf("source.json: %v", err)
	}
	return s
}

func treeContractFile(t *testing.T) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(treeContractDir, "golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// A copy that was edited by hand no longer matches the record the copy
// script wrote, and neither does a file the script did not copy.
func TestTVTSyntaxTreeContractCopyIsUnedited(t *testing.T) {
	s := readTreeContractSource(t)
	if s.Module != "github.com/opsmastery/tvt" || s.Path != "pkg/parse/syntaxtree/testdata" {
		t.Errorf("source.json names %q %q", s.Module, s.Path)
	}
	if s.Commit == "" && s.Version == "" {
		t.Error("source.json names neither a tvt commit nor a tvt version")
	}
	if s.Commit != "" && (len(s.Commit) != 40 || strings.Trim(s.Commit, "0123456789abcdef") != "") {
		t.Errorf("source.json commit %q is not a full commit id", s.Commit)
	}
	if _, ok := s.Files["golden.json"]; !ok {
		t.Error("source.json does not record golden.json")
	}
	entries, err := os.ReadDir(treeContractDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		name := e.Name()
		if name == "source.json" || name == "README.md" {
			continue
		}
		want, ok := s.Files[name]
		if !ok {
			t.Errorf("%s is not in source.json: copies come from scripts/sync-tvt-contract.sh only", name)
			continue
		}
		b, err := os.ReadFile(filepath.Join(treeContractDir, name))
		if err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(b)
		if got := hex.EncodeToString(sum[:]); got != want {
			t.Errorf("%s was changed after it was copied from tvt: SHA-256 %s, source.json records %s. "+
				"Do not edit a copy. Change the file in tvt and run scripts/sync-tvt-contract.sh", name, got, want)
		}
	}
}

// The copy was taken from the tvt version go.mod names. A go.mod that
// moves to another tvt without a fresh copy fails here, before the trees
// are compared, with what to run.
func TestTVTSyntaxTreeContractIsFromTheBuiltVersion(t *testing.T) {
	s := readTreeContractSource(t)
	if s.Version == "" {
		t.Skip("the copy was taken from a tvt checkout, not a module version: the trees are still compared")
	}
	mod, err := os.ReadFile("../../go.mod")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`(?m)^\s*github\.com/opsmastery/tvt\s+(\S+)`).FindSubmatch(mod)
	if m == nil {
		t.Fatal("go.mod does not require github.com/opsmastery/tvt")
	}
	if got := string(m[1]); got != s.Version {
		t.Errorf("go.mod builds against tvt %s and the copy is from tvt %s: run scripts/sync-tvt-contract.sh %s", got, s.Version, got)
	}
}

// The parsers this module builds against give, for every input in the
// copy, the tree or the error the copy holds. tvt's own package reads
// the file and runs the comparison: Decode refuses another format, an
// unknown field and a case that is not well formed.
func TestTVTSyntaxTreeContractMatchesTheParsers(t *testing.T) {
	if syntaxtree.Format != treeFormat {
		t.Fatalf("tvt writes trees in the form %q and opsmk reads %q: read what changed in tvt's docs/syntax-tree.md, then move treeFormat",
			syntaxtree.Format, treeFormat)
	}
	g, err := syntaxtree.Decode(treeContractFile(t))
	if err != nil {
		t.Fatalf("the copy of tvt's golden file is refused: %v", err)
	}
	if g.Format != treeFormat {
		t.Errorf("the copy is in the form %q, opsmk reads %q", g.Format, treeFormat)
	}
	if err := g.Verify(); err != nil {
		t.Errorf("the tvt version in go.mod and the copy disagree: %v. "+
			"Refresh the copy with scripts/sync-tvt-contract.sh for the version in go.mod", err)
	}
	// A corpus without both languages, or without both outcomes, would
	// let half of the contract go untested without a failure.
	count := map[string]int{}
	for _, c := range g.Cases {
		outcome := "tree"
		if c.Error != "" {
			outcome = "error"
		}
		count[c.Language+" "+outcome]++
	}
	for _, want := range []string{
		syntaxtree.DQL + " tree", syntaxtree.DQL + " error",
		syntaxtree.Selector + " tree", syntaxtree.Selector + " error",
	} {
		if count[want] == 0 {
			t.Errorf("the copy has no case with a %s", want)
		}
	}
}

// The copy is read here as plain JSON, the way a reader in any language
// meets it, and not through tvt's Go types. Every node kind and every
// field in it is one opsmk has been taught, and every kind opsmk lists
// is in the corpus, so the list cannot hold a kind tvt no longer writes.
// When tvt adds a kind or a field, a refreshed copy fails here until the
// translator handles it or refuses it on purpose.
func TestTVTSyntaxTreeContractHoldsOnlyKnownKinds(t *testing.T) {
	var file struct {
		Format string `json:"format"`
		Cases  []struct {
			Name     string          `json:"name"`
			Language string          `json:"language"`
			Input    string          `json:"input"`
			DQL      json.RawMessage `json:"dql"`
			Selector json.RawMessage `json:"selector"`
			Error    string          `json:"error"`
		} `json:"cases"`
	}
	if err := json.Unmarshal(treeContractFile(t), &file); err != nil {
		t.Fatal(err)
	}
	if file.Format != treeFormat {
		t.Fatalf("the copy is in the form %q, opsmk reads %q", file.Format, treeFormat)
	}
	type seen struct{ kinds, fields map[string]bool }
	found := map[string]seen{
		"dql":        {map[string]bool{}, map[string]bool{}},
		"dtselector": {map[string]bool{}, map[string]bool{}},
	}
	known := map[string][2][]string{
		"dql":        {treeKindsDQL, treeFieldsDQL},
		"dtselector": {treeKindsSelector, treeFieldsSelector},
	}
	for _, c := range file.Cases {
		k, ok := known[c.Language]
		if !ok {
			t.Errorf("%s: language %q is not one opsmk reads", c.Name, c.Language)
			continue
		}
		raw := c.DQL
		if c.Language == "dtselector" {
			raw = c.Selector
		}
		if c.Error != "" {
			if len(c.DQL) != 0 || len(c.Selector) != 0 {
				t.Errorf("%s: an error and a tree", c.Name)
			}
			continue
		}
		if len(raw) == 0 {
			t.Errorf("%s: neither a tree nor an error", c.Name)
			continue
		}
		var tree any
		if err := json.Unmarshal(raw, &tree); err != nil {
			t.Errorf("%s: %v", c.Name, err)
			continue
		}
		var walk func(v any)
		walk = func(v any) {
			switch n := v.(type) {
			case []any:
				for _, e := range n {
					walk(e)
				}
			case map[string]any:
				for field, child := range n {
					found[c.Language].fields[field] = true
					if !slices.Contains(k[1], field) {
						t.Errorf("%s: field %q is not one opsmk knows in a %s tree", c.Name, field, c.Language)
					}
					walk(child)
				}
				kind, has := n["kind"]
				if !has {
					return // a tree, a command or a transformation
				}
				name, _ := kind.(string)
				found[c.Language].kinds[name] = true
				if !slices.Contains(k[0], name) {
					t.Errorf("%s: node kind %q is not one opsmk knows in a %s tree: a reader must refuse it", c.Name, kind, c.Language)
				}
				// The span is what a reader quotes when it refuses a node.
				pos, okPos := n["pos"].(float64)
				end, okEnd := n["end"].(float64)
				if !okPos || !okEnd || pos < 0 || end < pos || int(end) > len(c.Input) {
					t.Errorf("%s: a %s node has the span %v to %v in an input of %d bytes", c.Name, name, n["pos"], n["end"], len(c.Input))
				}
			}
		}
		walk(tree)
	}
	for lang, k := range known {
		for _, kind := range k[0] {
			if !found[lang].kinds[kind] {
				t.Errorf("no %s case in the copy has a %q node: the list here names a kind the contract does not show", lang, kind)
			}
		}
		var fields []string
		for f := range found[lang].fields {
			fields = append(fields, f)
		}
		sort.Strings(fields)
		if !slices.Equal(fields, k[1]) {
			t.Errorf("%s trees in the copy use the fields %v, opsmk lists %v", lang, fields, k[1])
		}
	}
}
