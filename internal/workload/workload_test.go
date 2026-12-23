package workload

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/saadhana-r/routestorm/internal/engine"
	"github.com/saadhana-r/routestorm/internal/history"
)

func do(t *testing.T, h http.Handler) history.Request {
	t.Helper()
	srv := httptest.NewServer(h)
	defer srv.Close()
	c := Client{URL: srv.URL, Model: "m", Tokens: 3, Deadline: 300 * time.Millisecond, HTTP: srv.Client()}
	return c.Do(time.Now(), "a")
}

func TestAgainstEngine(t *testing.T) {
	r := do(t, engine.Handler(engine.Config{Model: "m"}, io.Discard))
	want := []string{"a#0", "a#1", "a#2"}
	if r.Outcome != history.OK || !slices.Equal(r.Tokens, want) {
		t.Fatalf("got %+v", r)
	}
}

// The central distinction: an aborted body is an honest failure, while a
// clean end without [DONE] looks like success to a client.
func TestOutcomes(t *testing.T) {
	token := func(w http.ResponseWriter) {
		fmt.Fprint(w, "data: {\"choices\":[{\"text\":\"a#0\"}]}\n\n")
		w.(http.Flusher).Flush()
	}
	for want, h := range map[history.Outcome]http.HandlerFunc{
		history.SilentTruncate: func(w http.ResponseWriter, _ *http.Request) { token(w) },
		history.TransportError: func(w http.ResponseWriter, _ *http.Request) { token(w); panic(http.ErrAbortHandler) },
		history.StreamError: func(w http.ResponseWriter, _ *http.Request) {
			token(w)
			fmt.Fprint(w, "data: {\"error\":{\"message\":\"upstream died\"}}\n\n")
		},
		history.HTTPError: func(w http.ResponseWriter, _ *http.Request) { http.Error(w, "no", 503) },
		history.Timeout:   func(w http.ResponseWriter, r *http.Request) { token(w); time.Sleep(500 * time.Millisecond) },
	} {
		t.Run(string(want), func(t *testing.T) {
			if r := do(t, h); r.Outcome != want {
				t.Fatalf("got %s (%s)", r.Outcome, r.Detail)
			}
		})
	}
}

func TestArrivalsAreSeeded(t *testing.T) {
	a, b, c := Arrivals(1, 50, time.Second), Arrivals(1, 50, time.Second), Arrivals(2, 50, time.Second)
	if len(a) == 0 || !slices.Equal(a, b) || slices.Equal(a, c) || !slices.IsSorted(a) {
		t.Fatal("arrivals are not a sorted function of the seed")
	}
}
