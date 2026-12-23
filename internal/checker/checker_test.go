package checker

import (
	"slices"
	"testing"
	"time"

	"github.com/saadhana-r/routestorm/internal/engine"
	"github.com/saadhana-r/routestorm/internal/history"
)

const sec = time.Second

var budgets = Budgets{Detect: 2 * sec, Rejoin: 3 * sec}

func req(start, end time.Duration, o history.Outcome, status, tokens int) history.Request {
	r := history.Request{ID: "a", Start: start, End: end, Outcome: o, Status: status, WantTokens: 3}
	for i := range tokens {
		r.Tokens = append(r.Tokens, engine.Token("a", i))
	}
	return r
}

// crashRun has engine 0 crash at 5s with one request in flight.
func crashRun(reqs ...history.Request) history.Run {
	return history.Run{Length: 20 * sec, Requests: reqs,
		Faults: []history.Fault{{At: 5 * sec, Kind: "crash", Engine: 0}},
		Engine: []history.EngineEvent{{At: 4 * sec, Engine: 0, Kind: "recv", Req: "a"}}}
}

func TestRequestRules(t *testing.T) {
	swapped := req(1*sec, 2*sec, history.OK, 200, 3)
	swapped.Tokens[1], swapped.Tokens[2] = swapped.Tokens[2], swapped.Tokens[1]
	dup := req(1*sec, 2*sec, history.OK, 200, 3)
	dup.Tokens[1] = dup.Tokens[0]
	foreign := req(1*sec, 2*sec, history.OK, 200, 3)
	foreign.Tokens[2] = engine.Token("b", 2)

	for _, tc := range []struct {
		name string
		r    history.Request
		want []string
	}{
		{"success", req(1*sec, 2*sec, history.OK, 200, 3), nil},
		{"explicit mid-stream failure at crash", req(4*sec, 5*sec, history.TransportError, 200, 1), nil},
		{"silent truncation at crash", req(4*sec, 5*sec, history.SilentTruncate, 200, 1), []string{"integrity"}},
		{"done marker but tokens missing", req(1*sec, 2*sec, history.OK, 200, 2), []string{"integrity"}},
		{"swapped tokens", swapped, []string{"integrity"}},
		{"duplicate token", dup, []string{"integrity"}},
		{"token from another request", foreign, []string{"integrity"}},
		{"not retried", req(6*sec, 6*sec, history.HTTPError, 502, 0), []string{"failover"}},
		{"failure after detection window", req(8*sec, 8*sec, history.HTTPError, 502, 0), []string{"failover", "recovery"}},
		{"failure before the crash", req(1*sec, 2*sec, history.TransportError, 200, 1), []string{"recovery"}},
		{"hang", req(5*sec, 13*sec, history.Timeout, 200, 1), []string{"terminates"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rep := Check(crashRun(tc.r), 2, budgets)
			var got []string
			for _, v := range rep.Violations {
				got = append(got, v.Rule)
			}
			if !slices.Equal(got, tc.want) || rep.Inconclusive != "" {
				t.Fatalf("got %v (inconclusive %q), want %v", got, rep.Inconclusive, tc.want)
			}
		})
	}
}

func TestNoHealthyReplicaExcusesFailover(t *testing.T) {
	rep := Check(crashRun(req(6*sec, 6*sec, history.HTTPError, 503, 0)), 1, budgets)
	if len(rep.Violations) != 0 {
		t.Fatalf("unexpected %v", rep.Violations)
	}
}

func TestCrashOnIdleEngineIsInconclusive(t *testing.T) {
	run := crashRun(req(1*sec, 2*sec, history.OK, 200, 3))
	run.Engine = append(run.Engine, history.EngineEvent{At: 4500 * time.Millisecond, Engine: 0, Kind: "done", Req: "a"})
	if Check(run, 2, budgets).Inconclusive == "" {
		t.Fatal("idle crash was treated as conclusive")
	}
}

func TestRejoin(t *testing.T) {
	for _, kinds := range [][2]string{{history.Crash, history.Restart}, {history.Freeze, history.Resume}} {
		t.Run(kinds[1], func(t *testing.T) {
			late := req(10500*time.Millisecond, 12*sec, history.OK, 200, 3)
			run := crashRun(req(1*sec, 2*sec, history.OK, 200, 3), late)
			run.Requests[1].ID = "z"
			for i := range run.Requests[1].Tokens {
				run.Requests[1].Tokens[i] = engine.Token("z", i)
			}
			run.Faults[0].Kind = kinds[0]
			run.Faults = append(run.Faults, history.Fault{At: 10 * sec, Kind: kinds[1], Engine: 0})

			// "a" was sent before the engine came back, so it is only backlog.
			run.Engine = append(run.Engine, history.EngineEvent{At: 11 * sec, Engine: 0, Kind: "recv", Req: "a"})
			if v := Check(run, 2, budgets).Violations; len(v) != 1 || v[0].Rule != "rejoin" {
				t.Fatalf("missing rejoin not caught: %v", v)
			}
			run.Engine = append(run.Engine, history.EngineEvent{At: 11 * sec, Engine: 0, Kind: "recv", Req: "z"})
			if v := Check(run, 2, budgets).Violations; len(v) != 0 {
				t.Fatalf("unexpected %v", v)
			}
			run.Length = 12 * sec
			if Check(run, 2, budgets).Inconclusive == "" {
				t.Fatal("short run was treated as conclusive")
			}
		})
	}
}
