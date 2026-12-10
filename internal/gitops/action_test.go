package gitops

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

type step struct {
	Name  string            `yaml:"name"`
	Uses  string            `yaml:"uses"`
	Run   string            `yaml:"run"`
	Shell string            `yaml:"shell"`
	Env   map[string]string `yaml:"env"`
	With  map[string]string `yaml:"with"`
}

var expr = regexp.MustCompile(`\$\{\{[^}]*\}\}`)

// The action is a composite action whose run steps never interpolate
// expressions into scripts (inputs go through env), and every input it
// reads is declared. The example workflow uses the action with valid inputs.
func TestAction(t *testing.T) {
	data, err := os.ReadFile(filepath.Join("..", "..", "action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var a struct {
		Name   string                       `yaml:"name"`
		Inputs map[string]map[string]string `yaml:"inputs"`
		Runs   struct {
			Using string `yaml:"using"`
			Steps []step `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal(data, &a); err != nil {
		t.Fatal(err)
	}
	if a.Name == "" || a.Runs.Using != "composite" || len(a.Runs.Steps) == 0 {
		t.Fatalf("not a composite action: %+v", a)
	}
	inputRef := regexp.MustCompile(`inputs\.([A-Za-z0-9_-]+)`)
	for _, s := range a.Runs.Steps {
		if s.Run != "" {
			if s.Shell == "" {
				t.Errorf("step %q: composite run steps need a shell", s.Name)
			}
			if m := expr.FindString(s.Run); m != "" {
				t.Errorf("step %q interpolates %s into its script; pass it through env", s.Name, m)
			}
		}
		var vals []string
		for _, v := range s.Env {
			vals = append(vals, v)
		}
		for _, v := range s.With {
			vals = append(vals, v)
		}
		for _, m := range inputRef.FindAllStringSubmatch(strings.Join(vals, " "), -1) {
			if _, ok := a.Inputs[m[1]]; !ok {
				t.Errorf("step %q reads undeclared input %s", s.Name, m[1])
			}
		}
	}
	for name, in := range a.Inputs {
		if in["description"] == "" {
			t.Errorf("input %s has no description", name)
		}
	}

	data, err = os.ReadFile(filepath.Join("..", "..", "examples", "github-actions", "migration-check.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var wf struct {
		On          map[string]any `yaml:"on"`
		Permissions map[string]string
		Jobs        map[string]struct {
			RunsOn string `yaml:"runs-on"`
			Steps  []step `yaml:"steps"`
		} `yaml:"jobs"`
	}
	if err := yaml.Unmarshal(data, &wf); err != nil {
		t.Fatal(err)
	}
	if wf.Permissions["contents"] != "read" || len(wf.On) == 0 {
		t.Errorf("workflow: permissions %v, on %v", wf.Permissions, wf.On)
	}
	used := false
	for _, j := range wf.Jobs {
		for _, s := range j.Steps {
			if strings.HasPrefix(s.Uses, "opsmastery/migration-kit@") {
				used = true
				for k := range s.With {
					if _, ok := a.Inputs[k]; !ok {
						t.Errorf("workflow passes unknown input %s", k)
					}
				}
			}
		}
	}
	if !used {
		t.Error("the example workflow does not use the action")
	}
}
