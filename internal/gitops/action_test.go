package gitops

import (
	"errors"
	"os"
	"os/exec"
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

// The check step, run as GitHub runs it (bash -e), still writes the
// summary, annotations and ok=false when opsmk check fails, and report text
// in the output cannot issue workflow commands.
func TestActionCheckStepScript(t *testing.T) {
	bash, err := exec.LookPath("bash")
	if err != nil {
		t.Skip("no bash")
	}
	data, err := os.ReadFile(filepath.Join("..", "..", "action.yml"))
	if err != nil {
		t.Fatal(err)
	}
	var a struct {
		Runs struct {
			Steps []struct {
				ID  string `yaml:"id"`
				Run string `yaml:"run"`
			} `yaml:"steps"`
		} `yaml:"runs"`
	}
	if err := yaml.Unmarshal(data, &a); err != nil {
		t.Fatal(err)
	}
	script := ""
	for _, s := range a.Runs.Steps {
		if s.ID == "check" {
			script = s.Run
		}
	}
	if script == "" {
		t.Fatal("no check step")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	// A failing check whose output quotes a hostile monitor title.
	fake := "#!/usr/bin/env bash\n" +
		"echo 'error   prometheus/rules.yaml: no rule for monitor \"x\"'\n" +
		"echo '::add-mask::secret'\n" +
		"echo 'warning report/fidelity.json: 100% of a,b: c'\n" +
		"exit 1\n"
	if err := os.WriteFile(filepath.Join(bin, "opsmk"), []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	sp := filepath.Join(dir, "step.sh")
	if err := os.WriteFile(sp, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	outFile, summary := filepath.Join(dir, "output"), filepath.Join(dir, "summary")
	cmd := exec.Command(bash, "--noprofile", "--norc", "-eo", "pipefail", sp)
	cmd.Env = append(os.Environ(), "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"),
		"CHECK_PATH=migration", "REQUIRE_PARITY=true", "MIN_AUTO=0", "MAX_MANUAL=-1",
		"GITHUB_OUTPUT="+outFile, "GITHUB_STEP_SUMMARY="+summary)
	stdout, err := cmd.Output()
	var ee *exec.ExitError
	if !errors.As(err, &ee) || ee.ExitCode() != 1 {
		t.Fatalf("exit: %v\n%s", err, stdout)
	}
	got, _ := os.ReadFile(outFile)
	if strings.TrimSpace(string(got)) != "ok=false" {
		t.Errorf("GITHUB_OUTPUT = %q", got)
	}
	sum, _ := os.ReadFile(summary)
	if !strings.Contains(string(sum), "### opsmk check") || !strings.Contains(string(sum), "no rule for monitor") {
		t.Errorf("summary: %s", sum)
	}
	lines := strings.Split(string(stdout), "\n")
	stop := -1
	token := ""
	for i, l := range lines {
		if strings.HasPrefix(l, "::stop-commands::") {
			stop, token = i, strings.TrimPrefix(l, "::stop-commands::")
			break
		}
	}
	if stop < 0 || len(token) < 32 {
		t.Fatalf("raw output is not wrapped in stop-commands:\n%s", stdout)
	}
	resume := -1
	for i, l := range lines {
		if l == "::"+token+"::" {
			resume = i
		}
		if l == "::add-mask::secret" && (stop < 0 || i < stop || (resume >= 0 && i > resume)) {
			t.Errorf("a workflow command from the output runs outside stop-commands")
		}
	}
	if resume < stop {
		t.Fatalf("commands never resumed:\n%s", stdout)
	}
	for _, want := range []string{
		`::error file=migration/prometheus/rules.yaml::no rule for monitor "x"`,
		`::warning file=migration/report/fidelity.json::100%25 of a,b: c`,
	} {
		if !strings.Contains(string(stdout), want) {
			t.Errorf("missing annotation %s in:\n%s", want, stdout)
		}
	}
}
