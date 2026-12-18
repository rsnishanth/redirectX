package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/gin-gonic/gin"

	"redirectx/cache"
	"redirectx/config"
	"redirectx/db"
	"redirectx/handler"
	"redirectx/ratelimit"
	"redirectx/service"
	"redirectx/store"
)

const (
	shutdownTimeout = 10 * time.Second
	statsInterval   = 60 * time.Second
)

func logCacheStats(m *cache.Metrics) {
	hits, misses, rate := m.Stats()
	slog.Info("cache stats", "hits", hits, "misses", misses, "hit_rate", rate)
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	slog.SetDefault(logger)

	cfg := config.Load()

	var linkStore store.LinkStore = store.NewMemory()
	if cfg.DatabaseURL != "" {
		initCtx, cancelInit := context.WithTimeout(context.Background(), 10*time.Second)
		pool, err := db.NewPool(initCtx, cfg.DatabaseURL)
		cancelInit()
		if err != nil {
			slog.Error("database setup failed", "error", err)
			os.Exit(1)
		}
		defer pool.Close()
		linkStore = store.NewPostgres(pool)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var (
		metrics   *cache.Metrics
		statsDone chan struct{}
	)
	if cfg.RedisURL != "" {
		rc, err := cache.NewRedis(cfg.RedisURL)
		if err != nil {
			slog.Error("redis setup failed", "error", err)
			os.Exit(1)
		}
		defer rc.Close()
		metrics = &cache.Metrics{}
		linkStore = cache.NewCachedLinkStore(linkStore, rc, metrics)

		statsDone = make(chan struct{})
		go func() {
			defer close(statsDone)
			t := time.NewTicker(statsInterval)
			defer t.Stop()
			for {
				select {
				case <-t.C:
					logCacheStats(metrics)
				case <-ctx.Done():
					return
				}
			}
		}()
	}

	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	// With nil, ClientIP is the direct peer, so X-Forwarded-For can't spoof it.
	var proxies []string
	if len(cfg.TrustedProxies) > 0 {
		proxies = cfg.TrustedProxies
	}
	if err := router.SetTrustedProxies(proxies); err != nil {
		slog.Error("invalid TRUSTED_PROXIES", "error", err)
		os.Exit(1)
	}
	router.Use(gin.Recovery())

	limiter := ratelimit.NewPerMinute(cfg.RateLimitPerMin)
	go ratelimit.RunCleanup(ctx, limiter)
	limit := ratelimit.Middleware(limiter)
	router.Use(func(c *gin.Context) {
		if c.Request.Method == http.MethodGet && c.Request.URL.Path == "/health" {
			c.Next()
			return
		}
		limit(c)
	})
	linkSvc := service.NewLinkService(linkStore)
	handler.RegisterRoutes(router, handler.NewLinkHandler(linkSvc, cfg.BaseURL), handler.NewRedirectHandler(linkSvc))

	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: router,
	}

	errCh := make(chan error, 1)
	go func() {
		slog.Info("server starting", "addr", srv.Addr)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
	}()

	select {
	case err := <-errCh:
		slog.Error("server failed", "error", err)
		os.Exit(1)
	case <-ctx.Done():
		slog.Info("shutdown signal received")
	}

	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	err := srv.Shutdown(shutdownCtx)
	if metrics != nil {
		<-statsDone // stats goroutine stops on ctx cancellation
		logCacheStats(metrics)
	}
	if err != nil {
		slog.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
	slog.Info("server stopped")
}
