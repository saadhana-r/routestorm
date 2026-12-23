// Package history defines the observations a run produces. The checker sees
// only this data, so a saved run can be re-checked without re-running it.
package history

import "time"

// Outcome is how a request ended from the client's point of view.
type Outcome string

const (
	OK             Outcome = "ok"              // every token and the [DONE] marker arrived
	HTTPError      Outcome = "http_error"      // non-200 status
	TransportError Outcome = "transport_error" // connection refused, reset or aborted
	StreamError    Outcome = "stream_error"    // the stream carried an explicit error event
	SilentTruncate Outcome = "silent_truncate" // HTTP body ended cleanly, without [DONE]
	Timeout        Outcome = "timeout"         // client deadline expired
)

// Request is one client request. Times are offsets from the start of the run.
type Request struct {
	ID         string        `json:"id"`
	Start      time.Duration `json:"start_ns"`
	End        time.Duration `json:"end_ns"`
	Outcome    Outcome       `json:"outcome"`
	Status     int           `json:"status"` // 0 means no response headers arrived
	FirstToken time.Duration `json:"first_token_ns"`
	WantTokens int           `json:"want_tokens"`
	Tokens     []string      `json:"tokens"`
	Detail     string        `json:"detail,omitempty"`
}

// EngineEvent is something a simulated engine did.
type EngineEvent struct {
	At     time.Duration `json:"at_ns"`
	Engine int           `json:"engine"`
	Kind   string        `json:"kind"` // "recv" or "done"
	Req    string        `json:"req"`
}

// Fault records when a fault was actually applied, not when it was planned.
type Fault struct {
	At     time.Duration `json:"at_ns"`
	Kind   string        `json:"kind"` // one of the kinds below
	Engine int           `json:"engine"`
}

const (
	Crash   = "crash"   // process killed; connections close
	Restart = "restart" // new process on the same address
	Freeze  = "freeze"  // process stopped; connections stay open but silent
	Resume  = "resume"  // the frozen process continues
)

// TakesDown reports whether the fault makes its engine unusable, as opposed
// to bringing it back.
func (f Fault) TakesDown() bool { return f.Kind == Crash || f.Kind == Freeze }

// Run is the complete record of one experiment.
type Run struct {
	Scenario string        `json:"scenario"`
	Router   string        `json:"router"`
	Seed     uint64        `json:"seed"`
	Length   time.Duration `json:"length_ns"`
	Requests []Request     `json:"requests"`
	Engine   []EngineEvent `json:"engine_events"`
	Faults   []Fault       `json:"faults"`
}
