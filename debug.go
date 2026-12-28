package main

import (
	"encoding/json"
	"net/http"
	"net/http/pprof"
	"time"

	"redirectx/analytics"
	"redirectx/cache"
)

// newDebugServer builds an isolated HTTP server exposing /debug/pprof/* and
// /debug/vars without registering handlers on http.DefaultServeMux.
// Bind it to localhost only (e.g. 127.0.0.1:6060).
func newDebugServer(addr string, rec *analytics.Recorder, m *cache.Metrics) *http.Server {
	mux := http.NewServeMux()
	mux.HandleFunc("/debug/pprof/", pprof.Index)
	mux.HandleFunc("/debug/pprof/cmdline", pprof.Cmdline)
	mux.HandleFunc("/debug/pprof/profile", pprof.Profile)
	mux.HandleFunc("/debug/pprof/symbol", pprof.Symbol)
	mux.HandleFunc("/debug/pprof/trace", pprof.Trace)
	mux.HandleFunc("/debug/vars", func(w http.ResponseWriter, _ *http.Request) {
		payload := map[string]any{
			"analytics_dropped": int64(0),
			"cache":             nil,
		}
		if rec != nil {
			payload["analytics_dropped"] = rec.Dropped()
			payload["analytics"] = map[string]any{
				"recorded":  rec.Recorded(),
				"written":   rec.Written(),
				"dropped":   rec.Dropped(),
				"failed":    rec.Failed(),
				"queue_len": rec.QueueLen(),
			}
		}
		if m != nil {
			payload["cache"] = m.Snapshot()
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(payload)
	})

	return &http.Server{
		Addr:              addr,
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      60 * time.Second, // accommodates 30s CPU pprof profiles
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    1 << 16,
	}
}
