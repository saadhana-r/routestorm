// Package workload sends streaming requests on a seeded open-loop schedule:
// arrivals do not slow down when the router does, so stalls stay visible.
package workload

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/rand/v2"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/saadhana-r/routestorm/internal/engine"
	"github.com/saadhana-r/routestorm/internal/history"
)

// Arrivals returns Poisson arrival offsets. The same seed gives the same list.
func Arrivals(seed uint64, perSecond float64, length time.Duration) []time.Duration {
	rng := rand.New(rand.NewPCG(seed, 0))
	var out []time.Duration
	for t := 0.0; ; {
		t += rng.ExpFloat64() / perSecond
		at := time.Duration(t * float64(time.Second))
		if at >= length {
			return out
		}
		out = append(out, at)
	}
}

type Client struct {
	URL      string
	Model    string
	Tokens   int
	Deadline time.Duration
	HTTP     *http.Client
}

// Run sends one request per arrival and returns when all have ended.
func (c *Client) Run(t0 time.Time, arrivals []time.Duration) []history.Request {
	out := make([]history.Request, len(arrivals))
	var wg sync.WaitGroup
	for i, at := range arrivals {
		time.Sleep(time.Until(t0.Add(at)))
		wg.Go(func() { out[i] = c.Do(t0, fmt.Sprintf("r%04d", i)) })
	}
	wg.Wait()
	return out
}

// Do sends one request and classifies how it ended.
func (c *Client) Do(t0 time.Time, id string) history.Request {
	h := history.Request{ID: id, Start: time.Since(t0), WantTokens: c.Tokens}
	ctx, cancel := context.WithTimeout(context.Background(), c.Deadline)
	defer cancel()
	err := c.stream(ctx, t0, &h)
	h.End = time.Since(t0)
	if err != nil {
		h.Detail = err.Error()
		if ctx.Err() != nil {
			h.Outcome = history.Timeout
		}
	}
	return h
}

// prompt starts with the reversed ID so that prompts differ from their first
// characters; otherwise a cache-aware router would send them all to one engine.
func prompt(id string) string {
	r := []byte(id)
	slices.Reverse(r)
	return string(r) + " " + engine.IDMarker + id + " hello"
}

func (c *Client) stream(ctx context.Context, t0 time.Time, h *history.Request) error {
	body, err := json.Marshal(map[string]any{
		"model": c.Model, "prompt": prompt(h.ID), "max_tokens": c.Tokens, "stream": true,
	})
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, "POST", c.URL+"/v1/completions", bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	h.Outcome = history.TransportError
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	h.Status = resp.StatusCode
	if resp.StatusCode != http.StatusOK {
		h.Outcome = history.HTTPError
		b, _ := io.ReadAll(io.LimitReader(resp.Body, 500))
		return fmt.Errorf("status %d: %s", resp.StatusCode, b)
	}

	r := bufio.NewReader(resp.Body)
	for {
		line, err := r.ReadString('\n')
		if errors.Is(err, io.EOF) { // clean end; an aborted body gives ErrUnexpectedEOF
			h.Outcome = history.SilentTruncate
			return errors.New("body ended cleanly without [DONE]")
		}
		if err != nil {
			return err
		}
		data, ok := strings.CutPrefix(strings.TrimSpace(line), "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			h.Outcome = history.OK
			return nil
		}
		var chunk struct {
			Error   json.RawMessage `json:"error"`
			Choices []struct {
				Text string `json:"text"`
			} `json:"choices"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			h.Outcome = history.StreamError
			return fmt.Errorf("bad event %q: %w", data, err)
		}
		if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
			h.Outcome = history.StreamError
			return fmt.Errorf("error event: %s", chunk.Error)
		}
		for _, ch := range chunk.Choices {
			if len(h.Tokens) == 0 {
				h.FirstToken = time.Since(t0)
			}
			h.Tokens = append(h.Tokens, ch.Text)
		}
	}
}
