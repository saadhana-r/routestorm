package report

import (
	"bytes"
	"strings"
	"testing"
	"time"

	"github.com/saadhana-r/routestorm/internal/checker"
	"github.com/saadhana-r/routestorm/internal/history"
	"github.com/saadhana-r/routestorm/internal/runner"
	"github.com/saadhana-r/routestorm/internal/suite"
)

func sample() suite.Result {
	return suite.Result{
		Job: suite.Job{Router: "r", Scenario: runner.Scenario{Name: "s"}, Seed: 7, Expect: "pass"},
		Run: history.Run{Length: 10 * time.Second,
			Requests: []history.Request{
				{ID: "a", End: time.Second, Outcome: history.OK},
				{ID: "b", End: time.Second, Outcome: history.TransportError},
				{ID: "c", End: time.Second, Outcome: history.HTTPError},
			},
			Faults: []history.Fault{{At: 2 * time.Second, Kind: history.Crash}, {At: 5 * time.Second, Kind: history.Restart}}},
		Report: checker.Report{Violations: []checker.Violation{{Rule: "failover", Req: "c", Detail: "</script><b>x"}}},
	}
}

func TestStatesAndWindows(t *testing.T) {
	r := toRow(sample())
	var states []string
	for _, b := range r.Chart.Bars {
		states = append(states, b.State)
	}
	if got := strings.Join(states, " "); got != "ok failed broken" {
		t.Errorf("states %s", got)
	}
	if w := r.Chart.Windows; len(w) != 1 || w[0].Start != 2000 || w[0].End != 5000 {
		t.Errorf("windows %+v", w)
	}
}

func TestOutput(t *testing.T) {
	var h, m bytes.Buffer
	if err := HTML(&h, "T", "dev", []suite.Result{sample()}); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(h.String(), "</script><b>") {
		t.Error("router output was not escaped")
	}
	if err := Markdown(&m, "T", []suite.Result{sample()}); err != nil {
		t.Fatal(err)
	}
	if want := "| r | s | 7 | FAIL | failover | 2 of 3 | **no** |"; !strings.Contains(m.String(), want) {
		t.Errorf("missing %q in\n%s", want, m.String())
	}
}
