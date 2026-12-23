package presets

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func names(t *testing.T, kind string) []string {
	t.Helper()
	n, err := Names(kind)
	if err != nil || len(n) == 0 {
		t.Fatalf("%s: %v %v", kind, n, err)
	}
	return n
}

func TestBundledFilesAreValid(t *testing.T) {
	for _, n := range names(t, "scenarios") {
		if s, err := LoadScenario(n); err != nil || s.Name != n || s.Description == "" {
			t.Errorf("scenario %s: name %q, err %v", n, s.Name, err)
		}
	}
	for _, n := range names(t, "routers") {
		r, err := LoadRouter(n)
		if err != nil || r.Name != n || r.Description == "" {
			t.Errorf("router %s: name %q, err %v", n, r.Name, err)
		}
		if cmd := strings.Join(r.Command, " "); !strings.Contains(cmd, "{port}") || !strings.Contains(cmd, "{workers}") {
			t.Errorf("router %s lacks {port} or {workers}", n)
		}
	}
	for _, n := range names(t, "suites") {
		s, err := LoadSuite(n)
		if err != nil || s.Name != n {
			t.Errorf("suite %s: %v", n, err)
		}
		for _, r := range s.Runs {
			if _, err := LoadRouter(r.Router); err != nil {
				t.Errorf("suite %s: %v", n, err)
			}
			if _, err := LoadScenario(r.Scenario); err != nil {
				t.Errorf("suite %s: %v", n, err)
			}
		}
	}
}

func TestBadScenariosAreRejected(t *testing.T) {
	const head = `{"name":"x","engines":2,"rate_per_second":1,"length_ms":100,"tokens":1,"deadline_ms":1`
	for name, body := range map[string]string{
		"typo in field":          head + `,"rate":5}`,
		"missing values":         `{"name":"x"}`,
		"unknown engine":         head + `,"faults":[{"at_ms":1,"kind":"crash","engine":2}]}`,
		"unknown kind":           head + `,"faults":[{"at_ms":1,"kind":"explode","engine":0}]}`,
		"restart without crash":  head + `,"faults":[{"at_ms":1,"kind":"restart","engine":0}]}`,
		"restart after a freeze": head + `,"faults":[{"at_ms":1,"kind":"freeze","engine":0},{"at_ms":2,"kind":"restart","engine":0}]}`,
		"out of order":           head + `,"faults":[{"at_ms":9,"kind":"crash","engine":0},{"at_ms":2,"kind":"crash","engine":1}]}`,
	} {
		p := filepath.Join(t.TempDir(), "s.json")
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		if _, err := LoadScenario(p); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}
