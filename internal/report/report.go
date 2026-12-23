// Package report renders results as one self-contained HTML file and as a
// Markdown table.
package report

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"html/template"
	"io"
	"strings"
	"time"

	"github.com/saadhana-r/routestorm/internal/history"
	"github.com/saadhana-r/routestorm/internal/suite"
)

//go:embed report.html
var page string

var tmpl = template.Must(template.New("report").Parse(page))

type bar struct {
	ID     string `json:"id"`
	Start  int64  `json:"s"` // ms
	End    int64  `json:"e"`
	State  string `json:"k"` // "ok", "failed" (allowed by the rules) or "broken"
	Detail string `json:"d"`
}

type window struct {
	Start int64  `json:"s"`
	End   int64  `json:"e"`
	Label string `json:"l"`
}

type chart struct {
	Length  int64    `json:"length"`
	Bars    []bar    `json:"bars"`
	Windows []window `json:"windows"`
}

type row struct {
	suite.Result
	Total, Completed int
	Chart            chart
}

func (r row) Command() string { return strings.Join(r.Job.Command, " ") }

// Failed counts requests that did not complete.
func (r row) Failed() int { return r.Total - r.Completed }

func toRow(r suite.Result) row {
	out := row{Result: r, Total: len(r.Run.Requests)}
	broken := map[string][]string{}
	for _, v := range r.Report.Violations {
		broken[v.Req] = append(broken[v.Req], v.Rule+": "+v.Detail)
	}
	out.Chart.Length = r.Run.Length.Milliseconds()
	for _, q := range r.Run.Requests {
		b := bar{q.ID, q.Start.Milliseconds(), q.End.Milliseconds(), "ok", fmt.Sprintf("%d of %d tokens", len(q.Tokens), q.WantTokens)}
		if q.Outcome == history.OK {
			out.Completed++
		} else {
			b.State = "failed"
			b.Detail += ", " + string(q.Outcome)
		}
		if why := broken[q.ID]; why != nil {
			b.State = "broken"
			b.Detail += "; " + strings.Join(why, "; ")
		}
		out.Chart.Length = max(out.Chart.Length, b.End)
		out.Chart.Bars = append(out.Chart.Bars, b)
	}
	for i, f := range r.Run.Faults {
		if !f.TakesDown() {
			continue
		}
		w := window{f.At.Milliseconds(), out.Chart.Length, fmt.Sprintf("engine %d: %s", f.Engine, f.Kind)}
		for _, g := range r.Run.Faults[i+1:] {
			if g.Engine == f.Engine && !g.TakesDown() {
				w.End = g.At.Milliseconds()
				w.Label += " → " + g.Kind
				break
			}
		}
		out.Chart.Windows = append(out.Chart.Windows, w)
	}
	return out
}

// HTML writes the report page.
func HTML(w io.Writer, title, version string, results []suite.Result) error {
	var rows []row
	charts := []chart{}
	for _, r := range results {
		x := toRow(r)
		rows = append(rows, x)
		charts = append(charts, x.Chart)
	}
	data, err := json.Marshal(charts) // escapes <, > and &, so it is safe inside <script>
	if err != nil {
		return err
	}
	return tmpl.Execute(w, map[string]any{
		"Title": title, "Version": version, "When": time.Now().UTC().Format("2006-01-02 15:04 UTC"),
		"Rows": rows, "Charts": template.JS(data),
	})
}

// Markdown writes a summary table.
func Markdown(w io.Writer, title string, results []suite.Result) error {
	fmt.Fprintf(w, "## %s\n\n| Router | Scenario | Seed | Result | Broken rules | Requests failed | As expected |\n|---|---|---|---|---|---|---|\n", title)
	for _, r := range results {
		x := toRow(r)
		ok := "yes"
		if !r.AsExpected() {
			ok = "**no**"
		}
		if _, err := fmt.Fprintf(w, "| %s | %s | %d | %s | %s | %d of %d | %s |\n",
			r.Job.Router, r.Job.Scenario.Name, r.Job.Seed, r.Verdict(), strings.Join(r.Rules(), ", "), x.Failed(), x.Total, ok); err != nil {
			return err
		}
	}
	return nil
}
