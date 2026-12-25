// Package engine simulates the HTTP surface of an LLM engine. It models
// timing only: there is no model, and its numbers say nothing about GPUs.
package engine

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"
)

// IDMarker prefixes the request ID inside the prompt. The ID travels in the
// prompt because a router may rewrite headers but must not alter the prompt.
const IDMarker = "rs-id="

// Token is the text of the i-th token for a request. Naming both makes lost,
// duplicated, reordered and cross-wired tokens detectable by the client.
func Token(req string, i int) string { return fmt.Sprintf("%s#%d", req, i) }

type Config struct {
	Model        string
	FirstToken   time.Duration
	BetweenToken time.Duration
}

// Event is one line of the engine's stdout log.
type Event struct {
	UnixNano int64  `json:"t"`
	Kind     string `json:"kind"`
	Req      string `json:"req"`
}

type server struct {
	cfg Config
	mu  sync.Mutex
	log *json.Encoder
}

// Handler serves the engine API and writes events to log.
func Handler(cfg Config, log io.Writer) http.Handler {
	s := &server{cfg: cfg, log: json.NewEncoder(log)}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /v1/models", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"object":"list","data":[{"id":%q,"object":"model","owned_by":"routestorm"}]}`, cfg.Model)
	})
	// sgl-router reads the served model from these before using a worker.
	info := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		fmt.Fprintf(w, `{"model_path":%q,"served_model_name":%q}`, cfg.Model, cfg.Model)
	}
	mux.HandleFunc("GET /server_info", info)
	mux.HandleFunc("GET /model_info", info)
	mux.HandleFunc("POST /tokenize", tokenize)
	mux.HandleFunc("POST /v1/completions", s.completions)
	return mux
}

// tokenize treats every byte as one token. Cache-aware routers need token IDs
// to match prefixes; without them they fall back to balancing by load.
func tokenize(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt string `json:"prompt"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	tokens := make([]int, len(body.Prompt))
	for i := range tokens {
		tokens[i] = int(body.Prompt[i])
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"tokens": tokens, "count": len(tokens)})
}

func (s *server) event(kind, req string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	_ = s.log.Encode(Event{time.Now().UnixNano(), kind, req})
}

func requestID(prompt string) string {
	_, rest, ok := strings.Cut(prompt, IDMarker)
	if !ok {
		return ""
	}
	id, _, _ := strings.Cut(rest, " ")
	return id
}

func (s *server) completions(w http.ResponseWriter, r *http.Request) {
	var body struct {
		Prompt    string `json:"prompt"`
		MaxTokens int    `json:"max_tokens"`
		Stream    bool   `json:"stream"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	id := requestID(body.Prompt)
	if id == "" || !body.Stream || body.MaxTokens < 1 {
		http.Error(w, "need "+IDMarker+"<id> in prompt, stream=true and max_tokens>0", http.StatusBadRequest)
		return
	}
	s.event("recv", id)

	// Headers are held back until the first token, so a crash during prefill
	// leaves the router free to retry elsewhere.
	wait := s.cfg.FirstToken
	for i := range body.MaxTokens {
		select {
		case <-r.Context().Done():
			return
		case <-time.After(wait):
		}
		wait = s.cfg.BetweenToken
		if i == 0 {
			w.Header().Set("Content-Type", "text/event-stream")
		}
		finish := "null"
		if i == body.MaxTokens-1 {
			finish = `"length"`
		}
		_, err := fmt.Fprintf(w, "data: {\"id\":%q,\"object\":\"text_completion\",\"model\":%q,\"choices\":[{\"index\":0,\"text\":%q,\"finish_reason\":%s}]}\n\n",
			id, s.cfg.Model, Token(id, i), finish)
		if err != nil {
			return
		}
		w.(http.Flusher).Flush()
	}
	fmt.Fprint(w, "data: [DONE]\n\n")
	s.event("done", id)
}
