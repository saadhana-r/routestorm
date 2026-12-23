// Command routestorm fault-tests LLM inference routers.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/saadhana-r/routestorm/internal/engine"
	"github.com/saadhana-r/routestorm/internal/naive"
	"github.com/saadhana-r/routestorm/internal/report"
	"github.com/saadhana-r/routestorm/internal/suite"
	"github.com/saadhana-r/routestorm/presets"
)

var version = "dev" // set at build time

const usage = `RouteStorm fault-tests LLM inference routers.

Usage:
  routestorm suite [flags] [NAME|FILE.json]   run a set of experiments (default: full)
  routestorm run [flags] [-- COMMAND...]      run one experiment
  routestorm list                             show bundled suites, routers and scenarios
  routestorm version

Test your own router by giving its command after "--". RouteStorm fills in
{port}, {metrics_port}, {model} and {workers}:
  routestorm run -scenario crash-restart -- my-router --port '{port}' --backends '{workers}'

Run "routestorm suite -h" or "routestorm run -h" for flags.
Exit status: 0 as expected, 1 rules broken or unexpected result,
             2 usage or harness error, 3 inconclusive (run only).
`

func main() {
	if len(os.Args) < 2 {
		fmt.Fprint(os.Stderr, usage)
		os.Exit(2)
	}
	code, err := dispatch(os.Args[1], os.Args[2:])
	if err != nil {
		fmt.Fprintln(os.Stderr, "routestorm:", err)
		code = 2
	}
	os.Exit(code)
}

func dispatch(cmd string, args []string) (int, error) {
	switch cmd {
	case "suite":
		return runSuite(args)
	case "run":
		return runOne(args)
	case "list":
		return 0, list()
	case "version":
		fmt.Println("routestorm", version)
		return 0, nil
	case "help", "-h", "--help":
		fmt.Print(usage)
		return 0, nil
	case "engine": // started by the runner
		return 0, serveEngine(args)
	case "naive": // started through the bundled "naive" router profile
		return 0, serveNaive(args)
	}
	return 2, fmt.Errorf("unknown command %q; try \"routestorm help\"", cmd)
}

func runSuite(args []string) (int, error) {
	fs := flag.NewFlagSet("suite", flag.ExitOnError)
	out := fs.String("out", "results", "output directory")
	parallel := fs.Int("parallel", max(1, min(8, runtime.NumCPU()*2/3)), "experiments to run at once")
	_ = fs.Parse(args)
	name := "full"
	switch fs.NArg() {
	case 0:
	case 1:
		name = fs.Arg(0)
	default:
		return 2, errors.New("suite takes one name; put flags before it")
	}
	if *parallel < 1 {
		return 2, errors.New("-parallel must be at least 1")
	}
	s, err := presets.LoadSuite(name)
	if err != nil {
		return 2, err
	}
	var jobs []suite.Job
	for _, r := range s.Runs {
		router, err := presets.LoadRouter(r.Router)
		if err != nil {
			return 2, err
		}
		sc, err := presets.LoadScenario(r.Scenario)
		if err != nil {
			return 2, err
		}
		for _, seed := range r.Seeds {
			jobs = append(jobs, job(router.Name, router.Command, sc.Name, seed, r.Expect))
			jobs[len(jobs)-1].Scenario = sc
		}
	}
	fmt.Printf("%s: %d experiments, %d at a time\n", s.Name, len(jobs), *parallel)
	start := time.Now()
	results := suite.Run(jobs, *parallel, *out, printLine)
	if err := write(*out, "RouteStorm suite: "+s.Name, results); err != nil {
		return 2, err
	}
	unexpected, broken := 0, false
	for _, r := range results {
		if !r.AsExpected() {
			unexpected++
		}
		broken = broken || r.Err != nil
	}
	fmt.Printf("\n%d of %d as expected in %v. Open %s\n", len(results)-unexpected, len(results),
		time.Since(start).Round(time.Second), filepath.Join(*out, "report.html"))
	switch {
	case broken:
		return 2, nil
	case unexpected > 0:
		return 1, nil
	}
	return 0, nil
}

func job(router string, command []string, scenario string, seed uint64, expect string) suite.Job {
	return suite.Job{Name: fmt.Sprintf("%s_%s_s%d", router, scenario, seed), Router: router, Command: command, Seed: seed, Expect: expect}
}

func runOne(args []string) (int, error) {
	fs := flag.NewFlagSet("run", flag.ExitOnError)
	scenario := fs.String("scenario", "crash-restart", "bundled scenario or .json file")
	routerName := fs.String("router", "", "bundled router profile or .json file; or give a command after --")
	seed := fs.Uint64("seed", 1, "workload seed")
	out := fs.String("out", "results", "output directory")
	_ = fs.Parse(args)
	if (*routerName == "") == (fs.NArg() == 0) {
		return 2, errors.New("give either -router NAME or a command after --")
	}
	router := presets.Router{Name: "custom", Command: fs.Args()}
	var err error
	if *routerName != "" {
		if router, err = presets.LoadRouter(*routerName); err != nil {
			return 2, err
		}
	}
	sc, err := presets.LoadScenario(*scenario)
	if err != nil {
		return 2, err
	}
	j := job(router.Name, router.Command, sc.Name, *seed, "pass")
	j.Scenario = sc
	results := suite.Run([]suite.Job{j}, 1, *out, printLine)
	if err := write(*out, "RouteStorm run: "+router.Name, results); err != nil {
		return 2, err
	}
	for _, rule := range results[0].Rules() {
		n, example := 0, ""
		for _, v := range results[0].Report.Violations {
			if v.Rule == rule {
				if n == 0 {
					example = strings.TrimSpace(v.Req + " " + v.Detail)
				}
				n++
			}
		}
		fmt.Printf("  %s broken %d times, e.g. %s\n", rule, n, example)
	}
	fmt.Println("Open", filepath.Join(*out, "report.html"))
	return map[string]int{"PASS": 0, "FAIL": 1, "ERROR": 2, "INCONCLUSIVE": 3}[results[0].Verdict()], nil
}

func printLine(r suite.Result) {
	note := strings.Join(r.Rules(), ", ")
	if r.Err != nil {
		note = r.Err.Error()
	} else if note == "" {
		note = r.Report.Inconclusive
	}
	flag := ""
	if r.Job.Expect != "pass" && !r.AsExpected() {
		flag = fmt.Sprintf("  (expected %s)", r.Job.Expect)
	}
	fmt.Printf("%-13s %-22s %-14s seed %-4d %s%s\n", r.Verdict(), r.Job.Router, r.Job.Scenario.Name, r.Job.Seed, note, flag)
}

func write(out, title string, results []suite.Result) error {
	for name, render := range map[string]func(io.Writer) error{
		"report.html": func(w io.Writer) error { return report.HTML(w, title, version, results) },
		"summary.md":  func(w io.Writer) error { return report.Markdown(w, title, results) },
	} {
		f, err := os.Create(filepath.Join(out, name))
		if err != nil {
			return err
		}
		if err := errors.Join(render(f), f.Close()); err != nil {
			return err
		}
	}
	return nil
}

func list() error {
	for _, kind := range []string{"suites", "routers", "scenarios"} {
		names, err := presets.Names(kind)
		if err != nil {
			return err
		}
		fmt.Println(kind + ":")
		for _, n := range names {
			var about string
			switch kind {
			case "suites":
				s, err2 := presets.LoadSuite(n)
				about, err = s.Description, err2
			case "routers":
				r, err2 := presets.LoadRouter(n)
				about, err = r.Description, err2
			case "scenarios":
				s, err2 := presets.LoadScenario(n)
				about, err = s.Description, err2
			}
			if err != nil {
				return err
			}
			fmt.Printf("  %-22s %s\n", n, about)
		}
	}
	return nil
}

func serveEngine(args []string) error {
	fs := flag.NewFlagSet("engine", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:9000", "listen address")
	var cfg engine.Config
	fs.StringVar(&cfg.Model, "model", "sim-model", "model name")
	fs.DurationVar(&cfg.FirstToken, "first-token", 50*time.Millisecond, "delay before the first token")
	fs.DurationVar(&cfg.BetweenToken, "between-token", 20*time.Millisecond, "delay between tokens")
	_ = fs.Parse(args)
	return http.ListenAndServe(*addr, engine.Handler(cfg, os.Stdout))
}

func serveNaive(args []string) error {
	fs := flag.NewFlagSet("naive", flag.ExitOnError)
	addr := fs.String("addr", "127.0.0.1:30000", "listen address")
	_ = fs.Parse(args)
	if fs.NArg() == 0 {
		return errors.New("naive: need at least one worker URL")
	}
	return http.ListenAndServe(*addr, naive.Handler(fs.Args()))
}
