// Package runner executes a scenario: it starts engines and a router as real
// processes, applies faults on schedule and records what happened.
package runner

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/saadhana-r/routestorm/internal/checker"
	"github.com/saadhana-r/routestorm/internal/engine"
	"github.com/saadhana-r/routestorm/internal/history"
	"github.com/saadhana-r/routestorm/internal/workload"
)

const model = "sim-model"

// Ports are handed out once each, so parallel runs never collide. The range
// sits below Linux's ephemeral ports, so an outgoing connection cannot take a
// crashed engine's port before it restarts.
var (
	portMu   sync.Mutex
	nextPort = 20000
)

func freePort() (int, error) {
	portMu.Lock()
	defer portMu.Unlock()
	for ; nextPort < 32000; nextPort++ {
		if l, err := net.Listen("tcp", fmt.Sprintf("127.0.0.1:%d", nextPort)); err == nil {
			l.Close()
			nextPort++
			return nextPort - 1, nil
		}
	}
	return 0, errors.New("no free port in 20000-31999")
}

// Scenario is the JSON file format. All times are milliseconds.
type Scenario struct {
	Name           string  `json:"name"`
	Description    string  `json:"description"`
	Engines        int     `json:"engines"`
	RatePerSecond  float64 `json:"rate_per_second"`
	LengthMS       int     `json:"length_ms"`
	Tokens         int     `json:"tokens"`
	FirstTokenMS   int     `json:"first_token_ms"`
	BetweenTokenMS int     `json:"between_token_ms"`
	DeadlineMS     int     `json:"deadline_ms"`
	DetectBudgetMS int     `json:"detect_budget_ms"`
	RejoinBudgetMS int     `json:"rejoin_budget_ms"`
	Faults         []struct {
		AtMS   int    `json:"at_ms"`
		Kind   string `json:"kind"`
		Engine int    `json:"engine"`
	} `json:"faults"`
}

func ms(n int) time.Duration { return time.Duration(n) * time.Millisecond }

func (s Scenario) Budgets() checker.Budgets {
	return checker.Budgets{Detect: ms(s.DetectBudgetMS), Rejoin: ms(s.RejoinBudgetMS)}
}

// Validate rejects scenarios that could not produce a meaningful run.
func (s Scenario) Validate() error {
	if s.Name == "" || s.Engines < 1 || s.RatePerSecond <= 0 || s.LengthMS < 1 || s.Tokens < 1 || s.DeadlineMS < 1 {
		return errors.New("name, engines, rate_per_second, length_ms, tokens and deadline_ms are required and must be positive")
	}
	undo := map[string]string{history.Restart: history.Crash, history.Resume: history.Freeze}
	state := make([]string, s.Engines) // the fault an engine is currently under
	last := 0
	for _, f := range s.Faults {
		if f.Engine < 0 || f.Engine >= s.Engines || f.AtMS < last || f.AtMS >= s.LengthMS {
			return fmt.Errorf("fault %+v is out of range or out of order", f)
		}
		last = f.AtMS
		switch f.Kind {
		case history.Crash, history.Freeze:
			if state[f.Engine] != "" {
				return fmt.Errorf("fault %+v: engine is already down", f)
			}
			state[f.Engine] = f.Kind
		case history.Restart, history.Resume:
			if state[f.Engine] != undo[f.Kind] {
				return fmt.Errorf("fault %+v needs an earlier %s", f, undo[f.Kind])
			}
			state[f.Engine] = ""
		default:
			return fmt.Errorf("fault %+v: unknown kind", f)
		}
	}
	return nil
}

// process is a child whose stdout has been fully read once done is closed.
type process struct {
	cmd  *exec.Cmd
	done chan struct{}
}

func start(cmd *exec.Cmd, onLine func([]byte)) (*process, error) {
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	p := &process{cmd, make(chan struct{})}
	go func() {
		defer close(p.done)
		sc := bufio.NewScanner(out)
		for sc.Scan() {
			onLine(sc.Bytes())
		}
		_ = cmd.Wait()
	}()
	return p, nil
}

func (p *process) kill() { // SIGKILL: no cleanup, like an OOM kill
	_ = p.cmd.Process.Kill()
	<-p.done
}

type logged struct {
	engine int
	event  engine.Event
}

type cluster struct {
	s     Scenario
	ports []int
	procs []*process
	mu    sync.Mutex
	log   []logged
}

func (c *cluster) startEngine(i int) error {
	self, err := os.Executable()
	if err != nil {
		return err
	}
	cmd := exec.Command(self, "engine",
		"-addr", fmt.Sprintf("127.0.0.1:%d", c.ports[i]), "-model", model,
		"-first-token", ms(c.s.FirstTokenMS).String(), "-between-token", ms(c.s.BetweenTokenMS).String())
	cmd.Stderr = os.Stderr
	p, err := start(cmd, func(line []byte) {
		var e engine.Event
		if json.Unmarshal(line, &e) == nil {
			c.mu.Lock()
			c.log = append(c.log, logged{i, e})
			c.mu.Unlock()
		}
	})
	if err != nil {
		return err
	}
	c.procs[i] = p
	return waitHealthy(fmt.Sprintf("http://127.0.0.1:%d/health", c.ports[i]), p, 5*time.Second)
}

// apply performs a fault and returns when it took effect.
func (c *cluster) apply(kind string, i int, t0 time.Time) (time.Duration, error) {
	at := time.Since(t0)
	switch kind {
	case history.Crash:
		c.procs[i].kill()
	case history.Freeze:
		return at, freeze(c.procs[i].cmd.Process)
	case history.Resume:
		return at, resume(c.procs[i].cmd.Process)
	case history.Restart:
		err := c.startEngine(i)
		return time.Since(t0), err // the replica is only back once it is healthy
	}
	return at, nil
}

func (c *cluster) engineSeen() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	seen := map[int]bool{}
	for _, l := range c.log {
		seen[l.engine] = true
	}
	return len(seen)
}

func waitHealthy(url string, p *process, limit time.Duration) error {
	client := http.Client{Timeout: time.Second}
	for end := time.Now().Add(limit); time.Now().Before(end); time.Sleep(20 * time.Millisecond) {
		select {
		case <-p.done:
			return fmt.Errorf("process exited before %s was healthy", url)
		default:
		}
		if resp, err := client.Get(url); err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return nil
			}
		}
	}
	return fmt.Errorf("%s not healthy after %v", url, limit)
}

// maxStall is the longest pause of the harness itself that a run tolerates.
// Longer ones would be blamed on the router.
const maxStall = 500 * time.Millisecond

// watchStalls sleeps in short steps and notes when one takes far too long.
// The returned function stops it and gives the longest stall over the limit,
// or zero. Wall time is used because the monotonic clock can stop in sleep.
func watchStalls(step, limit time.Duration) func() time.Duration {
	stop, result := make(chan struct{}), make(chan time.Duration)
	go func() {
		var worst time.Duration
		for last := time.Now().Round(0); ; {
			select {
			case <-stop:
				result <- worst
				return
			case <-time.After(step):
			}
			now := time.Now().Round(0)
			if d := now.Sub(last); d > limit {
				worst = max(worst, d)
			}
			last = now
		}
	}()
	return func() time.Duration { close(stop); return <-result }
}

// Run executes the scenario. In routerCmd, {port}, {metrics_port} and {model}
// are substituted and {workers} becomes one argument per engine URL.
func Run(s Scenario, routerCmd []string, seed uint64, routerLog io.Writer) (run history.Run, err error) {
	run = history.Run{Scenario: s.Name, Router: strings.Join(routerCmd, " "), Seed: seed, Length: ms(s.LengthMS)}
	c := &cluster{s: s, ports: make([]int, s.Engines), procs: make([]*process, s.Engines)}
	defer func() {
		for _, p := range c.procs {
			if p != nil {
				p.kill()
			}
		}
	}()
	var workers []string
	for i := range s.Engines {
		if c.ports[i], err = freePort(); err != nil {
			return run, err
		}
		if err := c.startEngine(i); err != nil {
			return run, err
		}
		workers = append(workers, fmt.Sprintf("http://127.0.0.1:%d", c.ports[i]))
	}

	routerPort, err := freePort()
	if err != nil {
		return run, err
	}
	metricsPort, err := freePort()
	if err != nil {
		return run, err
	}
	fill := strings.NewReplacer("{port}", fmt.Sprint(routerPort), "{metrics_port}", fmt.Sprint(metricsPort), "{model}", model)
	var args []string
	for _, a := range routerCmd {
		if a == "{workers}" {
			args = append(args, workers...)
		} else {
			args = append(args, fill.Replace(a))
		}
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.Stderr = routerLog
	router, err := start(cmd, func(line []byte) { fmt.Fprintf(routerLog, "%s\n", line) })
	if err != nil {
		return run, err
	}
	defer router.kill()
	base := fmt.Sprintf("http://127.0.0.1:%d", routerPort)
	if err := waitHealthy(base+"/health", router, 60*time.Second); err != nil {
		return run, fmt.Errorf("router: %w", err)
	}

	// Warm up until every engine has served something, so "no traffic" later
	// means the router stopped sending it.
	client := &workload.Client{URL: base, Model: model, Tokens: 1, Deadline: 5 * time.Second,
		HTTP: &http.Client{Transport: &http.Transport{MaxIdleConnsPerHost: 256}}}
	for i := 0; c.engineSeen() < s.Engines; i++ {
		if i == 200 {
			return run, errors.New("warm-up: router never used every engine")
		}
		if r := client.Do(time.Now(), fmt.Sprintf("warm%d", i)); r.Outcome != history.OK {
			time.Sleep(50 * time.Millisecond) // the router may still be registering engines
		}
	}

	client.Tokens, client.Deadline = s.Tokens, ms(s.DeadlineMS)
	stalled := watchStalls(10*time.Millisecond, maxStall)
	t0 := time.Now()
	faultErr := make(chan error, 1)
	go func() {
		for _, f := range s.Faults {
			time.Sleep(time.Until(t0.Add(ms(f.AtMS))))
			at, err := c.apply(f.Kind, f.Engine, t0)
			if err != nil {
				faultErr <- err
				return
			}
			run.Faults = append(run.Faults, history.Fault{At: at, Kind: f.Kind, Engine: f.Engine})
		}
		faultErr <- nil
	}()
	requests := client.Run(t0, workload.Arrivals(seed, s.RatePerSecond, run.Length))
	stall := stalled()
	if err := <-faultErr; err != nil {
		return run, err
	}
	if stall > 0 {
		return run, fmt.Errorf("this computer paused for %v during the run (asleep or overloaded), so timings are invalid; try again or lower -parallel", stall.Round(time.Millisecond))
	}
	select {
	case <-router.done:
		return run, errors.New("router exited during the run")
	default:
	}
	run.Requests = requests

	c.mu.Lock()
	defer c.mu.Unlock()
	for _, l := range c.log {
		if at := time.Unix(0, l.event.UnixNano).Sub(t0); at >= 0 {
			run.Engine = append(run.Engine, history.EngineEvent{At: at, Engine: l.engine, Kind: l.event.Kind, Req: l.event.Req})
		}
	}
	sort.SliceStable(run.Engine, func(i, j int) bool { return run.Engine[i].At < run.Engine[j].At })
	return run, nil
}
