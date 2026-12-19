package main

import (
	"expvar"
	"log/slog"
	"net/http"
	_ "net/http/pprof" // registers /debug/pprof/* on http.DefaultServeMux

	"redirectx/analytics"
	"redirectx/cache"
)

// startDebug serves pprof and expvar counters on addr. It is for benchmarking
// and is off unless PPROF_ADDR is set. Bind it to localhost only.
func startDebug(addr string, rec *analytics.Recorder, m *cache.Metrics) {
	expvar.Publish("analytics_dropped", expvar.Func(func() any {
		if rec == nil {
			return 0
		}
		return rec.Dropped()
	}))
	expvar.Publish("cache", expvar.Func(func() any {
		if m == nil {
			return nil
		}
		hits, misses, rate := m.Stats()
		return map[string]any{"hits": hits, "misses": misses, "hit_rate": rate}
	}))
	go func() {
		slog.Info("debug server starting", "addr", addr)
		if err := http.ListenAndServe(addr, nil); err != nil {
			slog.Error("debug server failed", "error", err)
		}
	}()
}
