package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"redirectx/analytics"
	"redirectx/cache"
	"redirectx/ratelimit"
)

var httpDurationBuckets = []float64{
	0.0005, 0.001, 0.0025, 0.005, 0.01, 0.025, 0.05, 0.1, 0.25, 0.5, 1.0, 2.5,
}

// Options wires optional subsystem metrics sources into a Registry.
// Nil fields are omitted cleanly without panicking.
type Options struct {
	CacheMetrics    *cache.Metrics
	Analytics       *analytics.Recorder
	RedirectRLStats *ratelimit.Metrics
	WriteRLStats    *ratelimit.Metrics
	DBPool          *pgxpool.Pool
}

// Registry owns an isolated Prometheus registry and HTTP instrumentation.
type Registry struct {
	reg          *prometheus.Registry
	httpRequests *prometheus.CounterVec
	httpDuration *prometheus.HistogramVec
	handler      http.Handler
}

// New creates a Prometheus registry with Go runtime, process, HTTP, and
// RedirectX subsystem collectors.
func New(opts Options) *Registry {
	reg := prometheus.NewRegistry()
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	httpRequests := prometheus.NewCounterVec(prometheus.CounterOpts{
		Namespace: "redirectx",
		Name:      "http_requests_total",
		Help:      "Total number of HTTP requests handled, partitioned by method, route template, and status code.",
	}, []string{"method", "route", "status"})

	httpDuration := prometheus.NewHistogramVec(prometheus.HistogramOpts{
		Namespace: "redirectx",
		Name:      "http_request_duration_seconds",
		Help:      "HTTP request latency distribution in seconds, partitioned by method and route template.",
		Buckets:   httpDurationBuckets,
	}, []string{"method", "route"})

	reg.MustRegister(httpRequests, httpDuration)
	reg.MustRegister(&subsystemCollector{opts: opts})

	return &Registry{
		reg:          reg,
		httpRequests: httpRequests,
		httpDuration: httpDuration,
		handler:      promhttp.HandlerFor(reg, promhttp.HandlerOpts{}),
	}
}

// Handler serves the Prometheus text exposition format for GET /metrics.
func (r *Registry) Handler() gin.HandlerFunc {
	return gin.WrapH(r.handler)
}

// Middleware records HTTP request counts and latency histograms using bounded
// route templates (c.FullPath) to avoid label cardinality explosion.
func (r *Registry) Middleware() gin.HandlerFunc {
	return func(c *gin.Context) {
		if c.Request.URL.Path == "/metrics" {
			c.Next()
			return
		}
		start := time.Now()
		c.Next()

		route := c.FullPath()
		if route == "" {
			route = "unmatched"
		}
		method := c.Request.Method
		status := statusString(c.Writer.Status())

		r.httpRequests.WithLabelValues(method, route, status).Inc()
		r.httpDuration.WithLabelValues(method, route).Observe(time.Since(start).Seconds())
	}
}

func statusString(code int) string {
	switch code {
	case http.StatusOK:
		return "200"
	case http.StatusCreated:
		return "201"
	case http.StatusNoContent:
		return "204"
	case http.StatusFound:
		return "302"
	case http.StatusBadRequest:
		return "400"
	case http.StatusUnauthorized:
		return "401"
	case http.StatusNotFound:
		return "404"
	case http.StatusConflict:
		return "409"
	case http.StatusGone:
		return "410"
	case http.StatusRequestEntityTooLarge:
		return "413"
	case http.StatusTooManyRequests:
		return "429"
	case http.StatusInternalServerError:
		return "500"
	case http.StatusServiceUnavailable:
		return "503"
	default:
		return strconv.Itoa(code)
	}
}

var (
	cacheOpsDesc = prometheus.NewDesc(
		"redirectx_cache_operations_total",
		"Total cache lookup operations by outcome.",
		[]string{"result"}, nil,
	)
	analyticsClicksDesc = prometheus.NewDesc(
		"redirectx_analytics_clicks_total",
		"Total click analytics events by outcome.",
		[]string{"outcome"}, nil,
	)
	analyticsQueueDesc = prometheus.NewDesc(
		"redirectx_analytics_queue_depth",
		"Current number of click events buffered in memory awaiting batch flush.",
		nil, nil,
	)
	ratelimitDecisionsDesc = prometheus.NewDesc(
		"redirectx_ratelimit_decisions_total",
		"Total rate limiter decisions by route tier and outcome.",
		[]string{"tier", "outcome"}, nil,
	)
	dbPoolConnsDesc = prometheus.NewDesc(
		"redirectx_db_pool_connections",
		"PostgreSQL connection pool counts by state.",
		[]string{"state"}, nil,
	)
)

// subsystemCollector reads existing atomic counters and pgxpool stats on scrape,
// keeping the request hot path free of Prometheus lock/map overhead.
type subsystemCollector struct {
	opts Options
}

func (c *subsystemCollector) Describe(ch chan<- *prometheus.Desc) {
	if c.opts.CacheMetrics != nil {
		ch <- cacheOpsDesc
	}
	if c.opts.Analytics != nil {
		ch <- analyticsClicksDesc
		ch <- analyticsQueueDesc
	}
	if c.opts.RedirectRLStats != nil || c.opts.WriteRLStats != nil {
		ch <- ratelimitDecisionsDesc
	}
	if c.opts.DBPool != nil {
		ch <- dbPoolConnsDesc
	}
}

func (c *subsystemCollector) Collect(ch chan<- prometheus.Metric) {
	if c.opts.CacheMetrics != nil {
		snap := c.opts.CacheMetrics.Snapshot()
		ch <- prometheus.MustNewConstMetric(cacheOpsDesc, prometheus.CounterValue, float64(snap.Hits), "hit")
		ch <- prometheus.MustNewConstMetric(cacheOpsDesc, prometheus.CounterValue, float64(snap.Misses), "miss")
		ch <- prometheus.MustNewConstMetric(cacheOpsDesc, prometheus.CounterValue, float64(snap.NegativeHits), "negative_hit")
		ch <- prometheus.MustNewConstMetric(cacheOpsDesc, prometheus.CounterValue, float64(snap.Errors), "error")
		ch <- prometheus.MustNewConstMetric(cacheOpsDesc, prometheus.CounterValue, float64(snap.Coalesced), "coalesced")
	}

	if c.opts.Analytics != nil {
		rec := c.opts.Analytics
		ch <- prometheus.MustNewConstMetric(analyticsClicksDesc, prometheus.CounterValue, float64(rec.Recorded()), "recorded")
		ch <- prometheus.MustNewConstMetric(analyticsClicksDesc, prometheus.CounterValue, float64(rec.Dropped()), "dropped")
		ch <- prometheus.MustNewConstMetric(analyticsClicksDesc, prometheus.CounterValue, float64(rec.Written()), "written")
		ch <- prometheus.MustNewConstMetric(analyticsClicksDesc, prometheus.CounterValue, float64(rec.Failed()), "failed")
		ch <- prometheus.MustNewConstMetric(analyticsQueueDesc, prometheus.GaugeValue, float64(rec.QueueLen()))
	}

	if c.opts.RedirectRLStats != nil {
		emitRateLimitMetrics(ch, "redirect", c.opts.RedirectRLStats)
	}
	if c.opts.WriteRLStats != nil {
		emitRateLimitMetrics(ch, "api", c.opts.WriteRLStats)
	}

	if c.opts.DBPool != nil {
		st := c.opts.DBPool.Stat()
		ch <- prometheus.MustNewConstMetric(dbPoolConnsDesc, prometheus.GaugeValue, float64(st.AcquiredConns()), "acquired")
		ch <- prometheus.MustNewConstMetric(dbPoolConnsDesc, prometheus.GaugeValue, float64(st.IdleConns()), "idle")
		ch <- prometheus.MustNewConstMetric(dbPoolConnsDesc, prometheus.GaugeValue, float64(st.TotalConns()), "total")
		ch <- prometheus.MustNewConstMetric(dbPoolConnsDesc, prometheus.GaugeValue, float64(st.MaxConns()), "max")
	}
}

func emitRateLimitMetrics(ch chan<- prometheus.Metric, tier string, m *ratelimit.Metrics) {
	allowed, denied, fallbacks := m.Snapshot()
	ch <- prometheus.MustNewConstMetric(ratelimitDecisionsDesc, prometheus.CounterValue, float64(allowed), tier, "allowed")
	ch <- prometheus.MustNewConstMetric(ratelimitDecisionsDesc, prometheus.CounterValue, float64(denied), tier, "denied")
	ch <- prometheus.MustNewConstMetric(ratelimitDecisionsDesc, prometheus.CounterValue, float64(fallbacks), tier, "fallback")
}
