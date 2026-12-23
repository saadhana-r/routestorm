package suite

import (
	"errors"
	"testing"

	"github.com/saadhana-r/routestorm/internal/checker"
)

func TestAsExpected(t *testing.T) {
	broke := func(rules ...string) checker.Report {
		var r checker.Report
		for _, n := range rules {
			r.Violations = append(r.Violations, checker.Violation{Rule: n})
		}
		return r
	}
	for _, tc := range []struct {
		name   string
		expect string
		r      Result
		want   bool
	}{
		{"pass", "pass", Result{}, true},
		{"unexpected failure", "pass", Result{Report: broke("failover")}, false},
		{"expected failure, repeated rule", "fail:rejoin,failover", Result{Report: broke("failover", "rejoin", "failover")}, true},
		{"different failure", "fail:failover", Result{Report: broke("integrity")}, false},
		{"missing failure", "fail:failover", Result{}, false},
		{"any accepts failure", "any", Result{Report: broke("failover")}, true},
		{"any rejects errors", "any", Result{Err: errors.New("x")}, false},
		{"any rejects inconclusive", "any", Result{Report: checker.Report{Inconclusive: "x"}}, false},
	} {
		tc.r.Job.Expect = tc.expect
		if got := tc.r.AsExpected(); got != tc.want {
			t.Errorf("%s: got %v", tc.name, got)
		}
	}
}
