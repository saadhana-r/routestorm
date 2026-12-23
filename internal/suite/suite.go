// Package suite runs experiments, in parallel where asked, and compares each
// verdict with what was expected.
package suite

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/saadhana-r/routestorm/internal/checker"
	"github.com/saadhana-r/routestorm/internal/history"
	"github.com/saadhana-r/routestorm/internal/runner"
)

type Job struct {
	Name     string // also the output subdirectory
	Router   string
	Command  []string
	Scenario runner.Scenario
	Seed     uint64
	Expect   string // "pass", "any" or "fail:rule,rule"
}

type Result struct {
	Job    Job
	Run    history.Run
	Report checker.Report
	Err    error
}

// Verdict is ERROR, FAIL, INCONCLUSIVE or PASS.
func (r Result) Verdict() string {
	switch {
	case r.Err != nil:
		return "ERROR"
	case len(r.Report.Violations) > 0:
		return "FAIL"
	case r.Report.Inconclusive != "":
		return "INCONCLUSIVE"
	}
	return "PASS"
}

// Rules lists the broken rules, sorted, each once.
func (r Result) Rules() []string {
	var out []string
	for _, v := range r.Report.Violations {
		out = append(out, v.Rule)
	}
	slices.Sort(out)
	return slices.Compact(out)
}

// AsExpected compares the verdict with Job.Expect. Errors and inconclusive
// runs never count as expected: they carry no evidence either way.
func (r Result) AsExpected() bool {
	v := r.Verdict()
	if v == "ERROR" || v == "INCONCLUSIVE" {
		return false
	}
	if want, ok := strings.CutPrefix(r.Job.Expect, "fail:"); ok {
		rules := strings.Split(want, ",")
		slices.Sort(rules)
		return slices.Equal(rules, r.Rules())
	}
	return r.Job.Expect == "any" || v == "PASS"
}

// Run executes jobs, at most parallel at a time, and calls done after each.
func Run(jobs []Job, parallel int, out string, done func(Result)) []Result {
	results := make([]Result, len(jobs))
	slots := make(chan struct{}, parallel)
	var wg sync.WaitGroup
	var mu sync.Mutex
	for i, j := range jobs {
		wg.Go(func() {
			slots <- struct{}{}
			defer func() { <-slots }()
			r := one(j, filepath.Join(out, j.Name))
			results[i] = r
			mu.Lock()
			defer mu.Unlock()
			done(r)
		})
	}
	wg.Wait()
	return results
}

func one(j Job, dir string) Result {
	r := Result{Job: j}
	if r.Err = os.MkdirAll(dir, 0o755); r.Err != nil {
		return r
	}
	routerLog, err := os.Create(filepath.Join(dir, "router.log"))
	if err != nil {
		r.Err = err
		return r
	}
	defer routerLog.Close()
	if r.Run, r.Err = runner.Run(j.Scenario, j.Command, j.Seed, routerLog); r.Err != nil {
		r.Err = fmt.Errorf("%w (see %s)", r.Err, routerLog.Name())
		return r
	}
	r.Report = checker.Check(r.Run, j.Scenario.Engines, j.Scenario.Budgets())
	for name, v := range map[string]any{"history.json": r.Run, "report.json": r.Report} {
		b, err := json.MarshalIndent(v, "", " ")
		if err == nil {
			err = os.WriteFile(filepath.Join(dir, name), b, 0o644)
		}
		if err != nil {
			r.Err = err
		}
	}
	return r
}
