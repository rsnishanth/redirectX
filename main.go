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

	"redirectx/config"
	"redirectx/db"
	"redirectx/handler"
	"redirectx/service"
	"redirectx/store"
)

const shutdownTimeout = 10 * time.Second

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

	gin.SetMode(gin.ReleaseMode)
	router := gin.New()
	router.Use(gin.Recovery())
	linkSvc := service.NewLinkService(linkStore)
	handler.RegisterRoutes(router, handler.NewLinkHandler(linkSvc, cfg.BaseURL), handler.NewRedirectHandler(linkSvc))

	srv := &http.Server{
		Addr:    ":" + cfg.Port,
		Handler: router,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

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
	if err := srv.Shutdown(shutdownCtx); err != nil {
		slog.Error("graceful shutdown failed", "error", err)
		os.Exit(1)
	}
	slog.Info("server stopped")
}
