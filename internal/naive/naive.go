// Package naive is a deliberately broken router used as a control: if the
// checker passes it, the checker is wrong. It has no health checks or
// retries, and it ends a broken upstream stream as if it had finished.
package naive

import (
	"net/http"
	"sync/atomic"
)

func Handler(workers []string) http.Handler {
	var next atomic.Uint64
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/health" {
			return
		}
		url := workers[next.Add(1)%uint64(len(workers))] + r.URL.Path
		req, err := http.NewRequestWithContext(r.Context(), r.Method, url, r.Body)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		req.Header = r.Header.Clone()
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", resp.Header.Get("Content-Type"))
		w.WriteHeader(resp.StatusCode)
		buf := make([]byte, 4096)
		for {
			n, err := resp.Body.Read(buf)
			_, _ = w.Write(buf[:n])
			w.(http.Flusher).Flush()
			if err != nil {
				return // the planted bug: upstream errors look like a clean end
			}
		}
	})
}
