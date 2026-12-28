package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgxpool"

	"redirectx/analytics"
	"redirectx/cache"
	"redirectx/config"
	"redirectx/db"
	"redirectx/handler"
	"redirectx/metrics"
	"redirectx/ratelimit"
	"redirectx/service"
	"redirectx/store"
)

const (
	shutdownTimeout   = 10 * time.Second
	statsInterval     = 60 * time.Second
	initDBTimeout     = 10 * time.Second
	readHeaderTimeout = 5 * time.Second
	readTimeout       = 10 * time.Second
	writeTimeout      = 15 * time.Second
	idleTimeout       = 60 * time.Second
	maxHeaderBytes    = 1 << 16 // 64 KiB
)

type app struct {
	router      *gin.Engine
	httpServer  *http.Server
	debugServer *http.Server
	health      *handler.HealthHandler

	pool         *pgxpool.Pool
	redisCache   *cache.RedisCache
	cacheMetrics *cache.Metrics
	recorder     *analytics.Recorder

	bgCancel      context.CancelFunc
	bgWG          sync.WaitGroup
	stopAnalytics func()
	closeOnce     sync.Once
}

func logCacheStats(m *cache.Metrics) {
	if m == nil {
		return
	}
	snap := m.Snapshot()
	slog.Info("cache stats",
		"hits", snap.Hits,
		"misses", snap.Misses,
		"negative_hits", snap.NegativeHits,
		"errors", snap.Errors,
		"coalesced", snap.Coalesced,
		"hit_rate", snap.HitRate,
	)
}

func newApp(cfg config.Config) (*app, error) {
	var (
		linkStore   store.LinkStore = store.NewMemory()
		clickWriter analytics.ClickWriter
		clickReader store.ClickReader
		pool        *pgxpool.Pool
		dbPing      handler.Pinger
	)

	if cfg.DatabaseURL != "" {
		poolCfg := db.DefaultPoolConfig()
		poolCfg.MaxConns = cfg.DBMaxConns
		poolCfg.MinConns = cfg.DBMinConns

		initCtx, cancelInit := context.WithTimeout(context.Background(), initDBTimeout)
		var err error
		pool, err = db.NewPoolWithConfig(initCtx, cfg.DatabaseURL, poolCfg)
		cancelInit()
		if err != nil {
			return nil, fmt.Errorf("database setup failed: %w", err)
		}
		linkStore = store.NewPostgres(pool)
		pgClicks := store.NewPostgresClickWriter(pool)
		clickWriter = pgClicks
		clickReader = pgClicks
		dbPing = pool.Ping
	}

	var (
		rc           *cache.RedisCache
		cacheMetrics *cache.Metrics
		redisPing    handler.Pinger
	)
	if cfg.RedisURL != "" {
		var err error
		rc, err = cache.NewRedis(cfg.RedisURL)
		if err != nil {
			if pool != nil {
				pool.Close()
			}
			return nil, fmt.Errorf("redis setup failed: %w", err)
		}
		cacheMetrics = &cache.Metrics{}
		linkStore = cache.NewCachedLinkStore(linkStore, rc, cacheMetrics)
		redisPing = rc.Ping
	}

	return buildApp(cfg, appDeps{
		linkStore:    linkStore,
		clickWriter:  clickWriter,
		clickReader:  clickReader,
		pool:         pool,
		redisCache:   rc,
		cacheMetrics: cacheMetrics,
		dbPing:       dbPing,
		redisPing:    redisPing,
	})
}

type appDeps struct {
	linkStore    store.LinkStore
	clickWriter  analytics.ClickWriter
	clickReader  store.ClickReader
	pool         *pgxpool.Pool
	redisCache   *cache.RedisCache
	cacheMetrics *cache.Metrics
	dbPing       handler.Pinger
	redisPing    handler.Pinger
}

func buildApp(cfg config.Config, deps appDeps) (*app, error) {
	cleanupOnErr := func() {
		if deps.redisCache != nil {
			_ = deps.redisCache.Close()
		}
		if deps.pool != nil {
			deps.pool.Close()
		}
	}

	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	// With nil, ClientIP is the direct peer, so X-Forwarded-For can't spoof it.
	var proxies []string
	if len(cfg.TrustedProxies) > 0 {
		proxies = cfg.TrustedProxies
	}
	if err := router.SetTrustedProxies(proxies); err != nil {
		cleanupOnErr()
		return nil, fmt.Errorf("invalid TRUSTED_PROXIES: %w", err)
	}

	bgCtx, bgCancel := context.WithCancel(context.Background())
	a := &app{
		router:        router,
		pool:          deps.pool,
		redisCache:    deps.redisCache,
		cacheMetrics:  deps.cacheMetrics,
		bgCancel:      bgCancel,
		stopAnalytics: func() {},
	}

	// Dual-tier rate limiting: dedicated write tier for /api/* and redirect tier for /:code.
	// When Redis is configured, enforce limits across replicas via atomic Lua script with
	// automatic failover to the sharded, memory-bounded in-memory limiter.
	redirectLocal := ratelimit.NewPerMinute(cfg.RateLimitPerMin).SetMaxClients(cfg.RateLimitMaxClients)
	writeLocal := ratelimit.NewPerMinute(cfg.WriteRateLimitPerMin).SetMaxClients(cfg.RateLimitMaxClients)
	redirectRLMetrics := &ratelimit.Metrics{}
	writeRLMetrics := &ratelimit.Metrics{}

	a.bgWG.Add(2)
	go func() {
		defer a.bgWG.Done()
		ratelimit.RunCleanup(bgCtx, redirectLocal)
	}()
	go func() {
		defer a.bgWG.Done()
		ratelimit.RunCleanup(bgCtx, writeLocal)
	}()

	var (
		redirectLimitStore ratelimit.Store = redirectLocal
		writeLimitStore    ratelimit.Store = writeLocal
	)
	if deps.redisCache != nil {
		client := deps.redisCache.Client()
		redirectLimitStore = ratelimit.NewFailover(
			ratelimit.NewRedisPerMinute(client, "rl:redirect", cfg.RateLimitPerMin),
			redirectLocal,
			redirectRLMetrics,
		)
		writeLimitStore = ratelimit.NewFailover(
			ratelimit.NewRedisPerMinute(client, "rl:api", cfg.WriteRateLimitPerMin),
			writeLocal,
			writeRLMetrics,
		)
	}

	if deps.cacheMetrics != nil {
		a.bgWG.Add(1)
		go func() {
			defer a.bgWG.Done()
			t := time.NewTicker(statsInterval)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					logCacheStats(deps.cacheMetrics)
				case <-bgCtx.Done():
					return
				}
			}
		}()
	}

	linkSvc := service.NewLinkService(deps.linkStore)
	if deps.clickReader != nil {
		linkSvc.WithClickReader(deps.clickReader)
	}
	links := handler.NewLinkHandler(linkSvc, cfg.BaseURL)
	redirects := handler.NewRedirectHandler(linkSvc)
	a.health = handler.NewHealthHandler(deps.dbPing, deps.redisPing)

	// Analytics gets its own context, cancelled only after HTTP has stopped,
	// so clicks from in-flight requests are still queued before the final flush.
	if cfg.IPHashSalt != "" && deps.clickWriter != nil {
		rec := analytics.NewRecorder(deps.clickWriter, cfg.AnalyticsBuffer)
		a.recorder = rec
		redirects.WithAnalytics(rec, cfg.IPHashSalt)
		actx, cancelAnalytics := context.WithCancel(context.Background())
		analyticsDone := make(chan struct{})
		go func() {
			defer close(analyticsDone)
			rec.Run(actx)
		}()
		a.stopAnalytics = func() {
			cancelAnalytics()
			<-analyticsDone
		}
	} else if cfg.IPHashSalt != "" {
		slog.Warn("IP_HASH_SALT is set but DATABASE_URL is empty; analytics is off")
	}

	var prom *metrics.Registry
	if cfg.MetricsEnabled {
		prom = metrics.New(metrics.Options{
			CacheMetrics:    deps.cacheMetrics,
			Analytics:       a.recorder,
			RedirectRLStats: redirectRLMetrics,
			WriteRLStats:    writeRLMetrics,
			DBPool:          deps.pool,
		})
	}

	router.Use(gin.Recovery())
	router.Use(handler.RequestID())
	if prom != nil {
		router.Use(prom.Middleware())
	}
	router.Use(handler.AccessLogger())

	// Operational endpoints are exempt from rate limiting and API key authentication.
	router.GET("/health", a.health.Health)
	router.GET("/ready", a.health.Ready)
	if prom != nil {
		router.GET("/metrics", prom.Handler())
	}

	// API routes: rate limit before auth to protect against API-key brute force.
	api := router.Group("/api",
		ratelimit.MiddlewareWithStore(writeLimitStore, writeRLMetrics),
		handler.APIKeyAuth(cfg.APIKey),
	)
	handler.RegisterAPIRoutes(api, links)

	// Public redirect hot path with its own rate-limit tier.
	router.GET("/:code",
		ratelimit.MiddlewareWithStore(redirectLimitStore, redirectRLMetrics),
		redirects.Redirect,
	)

	a.httpServer = &http.Server{
		Addr:              ":" + cfg.Port,
		Handler:           router,
		ReadHeaderTimeout: readHeaderTimeout,
		ReadTimeout:       readTimeout,
		WriteTimeout:      writeTimeout,
		IdleTimeout:       idleTimeout,
		MaxHeaderBytes:    maxHeaderBytes,
	}

	if cfg.PprofAddr != "" {
		a.debugServer = newDebugServer(cfg.PprofAddr, a.recorder, deps.cacheMetrics)
	}

	return a, nil
}

// Shutdown drains traffic, stops HTTP servers, flushes queued analytics before
// closing the database pool, stops background goroutines, and closes clients.
func (a *app) Shutdown(ctx context.Context) error {
	var shutdownErr error
	a.closeOnce.Do(func() {
		a.health.SetDraining(true)

		if err := a.httpServer.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
			shutdownErr = err
		}
		if a.debugServer != nil {
			if err := a.debugServer.Shutdown(ctx); err != nil && !errors.Is(err, http.ErrServerClosed) {
				slog.Error("debug server shutdown failed", "error", err)
			}
		}

		// Flush queued clicks before closing the database pool.
		a.stopAnalytics()

		a.bgCancel()
		a.bgWG.Wait()

		if a.cacheMetrics != nil {
			logCacheStats(a.cacheMetrics)
		}
		if a.redisCache != nil {
			_ = a.redisCache.Close()
		}
		if a.pool != nil {
			a.pool.Close()
		}
	})
	return shutdownErr
}
