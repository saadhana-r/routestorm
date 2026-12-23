// Package presets bundles the scenarios, router profiles and suites into the
// binary and loads them by name, or from a file when given a .json path.
package presets

import (
	"bytes"
	"embed"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path"
	"strings"

	"github.com/saadhana-r/routestorm/internal/runner"
)

//go:embed scenarios routers suites
var files embed.FS

// Router is a named router command. See runner.Run for the placeholders.
type Router struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Command     []string `json:"command"`
}

func (r Router) Validate() error {
	if r.Name == "" || len(r.Command) == 0 {
		return errors.New("name and command are required")
	}
	return nil
}

// Suite is a list of experiments with expected results.
type Suite struct {
	Name        string     `json:"name"`
	Description string     `json:"description"`
	Runs        []SuiteRun `json:"runs"`
}

type SuiteRun struct {
	Router   string   `json:"router"`
	Scenario string   `json:"scenario"`
	Seeds    []uint64 `json:"seeds"`
	Expect   string   `json:"expect"` // "pass", "any" or "fail:rule,rule"
}

func (s Suite) Validate() error {
	if s.Name == "" || len(s.Runs) == 0 {
		return errors.New("name and runs are required")
	}
	for _, r := range s.Runs {
		if len(r.Seeds) == 0 {
			return fmt.Errorf("%s/%s: seeds are required", r.Router, r.Scenario)
		}
		if r.Expect != "pass" && r.Expect != "any" && !strings.HasPrefix(r.Expect, "fail:") {
			return fmt.Errorf("%s/%s: expect must be pass, any or fail:<rules>", r.Router, r.Scenario)
		}
	}
	return nil
}

func LoadScenario(name string) (runner.Scenario, error) {
	return load[runner.Scenario]("scenarios", name)
}
func LoadRouter(name string) (Router, error) { return load[Router]("routers", name) }
func LoadSuite(name string) (Suite, error)   { return load[Suite]("suites", name) }

func load[T interface{ Validate() error }](kind, name string) (T, error) {
	var v T
	var b []byte
	var err error
	if strings.HasSuffix(name, ".json") {
		b, err = os.ReadFile(name)
	} else if b, err = files.ReadFile(path.Join(kind, name+".json")); err != nil {
		names, _ := Names(kind)
		err = fmt.Errorf("no bundled %s %q (have %s); give a .json path to use your own",
			strings.TrimSuffix(kind, "s"), name, strings.Join(names, ", "))
	}
	if err != nil {
		return v, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&v); err != nil {
		return v, fmt.Errorf("%s: %w", name, err)
	}
	if err := v.Validate(); err != nil {
		return v, fmt.Errorf("%s: %w", name, err)
	}
	return v, nil
}

// Names lists the bundled entries of a kind: scenarios, routers or suites.
func Names(kind string) ([]string, error) {
	entries, err := fs.ReadDir(files, kind)
	var out []string
	for _, e := range entries {
		out = append(out, strings.TrimSuffix(e.Name(), ".json"))
	}
	return out, err
}
