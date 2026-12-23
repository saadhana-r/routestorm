// Package checker decides whether a recorded run obeyed the rules.
package checker

import (
	"fmt"
	"time"

	"github.com/saadhana-r/routestorm/internal/engine"
	"github.com/saadhana-r/routestorm/internal/history"
)

// Budgets are how long the router may take to react to each change.
type Budgets struct {
	Detect time.Duration // engine lost -> failures must stop
	Rejoin time.Duration // engine back -> it must receive traffic
}

type Violation struct {
	Rule   string `json:"rule"`
	Req    string `json:"req,omitempty"`
	Detail string `json:"detail"`
}

type Report struct {
	Violations []Violation `json:"violations"`
	// Inconclusive is set when the run could not have exposed a bug, for
	// example when a fault hit an idle engine. That is not a pass.
	Inconclusive string `json:"inconclusive,omitempty"`
}

// Check applies every rule:
//
//	terminates  every request ends before the client deadline
//	integrity   tokens are in order, never duplicated or mixed up, and a
//	            stream that looks finished is actually complete
//	failover    a request that got no response at all is retried on a
//	            healthy replica instead of failing
//	recovery    requests outside a fault's detection window succeed
//	rejoin      a returned replica receives traffic again
func Check(run history.Run, engines int, b Budgets) Report {
	var rep Report
	add := func(rule, req, format string, a ...any) {
		rep.Violations = append(rep.Violations, Violation{rule, req, fmt.Sprintf(format, a...)})
	}

	for _, r := range run.Requests {
		if r.Outcome == history.Timeout {
			add("terminates", r.ID, "still open after %v", (r.End - r.Start).Round(time.Millisecond))
		}
		if msg := integrity(r); msg != "" {
			add("integrity", r.ID, "%s", msg)
		}
		if r.Outcome == history.OK {
			continue
		}
		if r.Status != 200 && healthyThroughout(run.Faults, engines, r) {
			add("failover", r.ID, "%s (status %d) although a replica was healthy", r.Outcome, r.Status)
		}
		if !excused(run.Faults, r, b.Detect) {
			add("recovery", r.ID, "%s at %v, outside any detection window", r.Outcome, r.Start.Round(time.Millisecond))
		}
	}

	for i, f := range run.Faults {
		if f.TakesDown() {
			if inFlight(run.Engine, f) == 0 {
				rep.Inconclusive = fmt.Sprintf("engine %d had no requests in flight at its %s", f.Engine, f.Kind)
			}
			continue
		}
		limit := f.At + b.Rejoin
		if limit > run.Length || lostAgain(run.Faults[i+1:], f.Engine, limit) {
			rep.Inconclusive = fmt.Sprintf("run too short to judge whether engine %d rejoined", f.Engine)
		} else if !rejoined(run, f, limit) {
			add("rejoin", "", "engine %d got no new traffic within %v of its %s", f.Engine, b.Rejoin, f.Kind)
		}
	}
	if len(run.Requests) == 0 {
		rep.Inconclusive = "no requests were sent"
	}
	return rep
}

func integrity(r history.Request) string {
	for i, got := range r.Tokens {
		if want := engine.Token(r.ID, i); got != want {
			return fmt.Sprintf("token %d is %q, want %q", i, got, want)
		}
	}
	if r.Outcome == history.SilentTruncate || r.Outcome == history.OK && len(r.Tokens) != r.WantTokens {
		return fmt.Sprintf("stream looked finished after %d of %d tokens", len(r.Tokens), r.WantTokens)
	}
	return ""
}

// excused reports whether the request overlapped a fault's detection window.
func excused(faults []history.Fault, r history.Request, detect time.Duration) bool {
	for _, f := range faults {
		if f.TakesDown() && r.Start <= f.At+detect && r.End >= f.At {
			return true
		}
	}
	return false
}

// healthyThroughout reports whether some engine was up for the whole request.
func healthyThroughout(faults []history.Fault, engines int, r history.Request) bool {
	for e := range engines {
		up := true
		for _, f := range faults {
			if f.Engine != e || f.At > r.End {
				continue
			}
			if f.TakesDown() {
				up = false
			} else if f.At <= r.Start {
				up = true
			}
		}
		if up {
			return true
		}
	}
	return false
}

func inFlight(events []history.EngineEvent, fault history.Fault) int {
	open := map[string]bool{}
	for _, e := range events {
		if e.Engine != fault.Engine || e.At > fault.At {
			continue
		}
		if e.Kind == "recv" {
			open[e.Req] = true
		} else {
			delete(open, e.Req)
		}
	}
	return len(open)
}

func lostAgain(later []history.Fault, engine int, limit time.Duration) bool {
	for _, f := range later {
		if f.Engine == engine && f.TakesDown() && f.At < limit {
			return true
		}
	}
	return false
}

// rejoined reports whether the engine got a request that a client sent after
// the engine came back. Older requests do not count: a resumed engine also
// reads whatever queued up on its socket while it was frozen.
func rejoined(run history.Run, back history.Fault, limit time.Duration) bool {
	sent := map[string]time.Duration{}
	for _, r := range run.Requests {
		sent[r.ID] = r.Start
	}
	for _, e := range run.Engine {
		if at, ok := sent[e.Req]; ok && at >= back.At && e.Engine == back.Engine && e.Kind == "recv" && e.At <= limit {
			return true
		}
	}
	return false
}
