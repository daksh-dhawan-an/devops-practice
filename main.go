package main

import (
	"context"
	"embed"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"

	"devops-portfolio-dashboard/internal/config"
	"devops-portfolio-dashboard/internal/handlers"
	"devops-portfolio-dashboard/internal/middleware"
	"devops-portfolio-dashboard/internal/telemetry"
)

//go:embed templates static config
var embeddedAssets embed.FS

func main() {
	serverCfg := config.LoadServerConfig()
	logger := buildLogger(serverCfg.Env)

	portfolioCfg, err := config.LoadPortfolio(serverCfg.ConfigPath, embeddedAssets, "config/portfolio.json")
	if err != nil {
		logger.Error("failed to load portfolio configuration", "error", err)
		os.Exit(1)
	}

	collector := telemetry.NewCollector(serverCfg.AppVersion, serverCfg.GitCommit)
	hub := telemetry.NewHub(collector)

	app, err := handlers.NewApp(
		serverCfg,
		portfolioCfg,
		collector,
		hub,
		logger,
		embeddedAssets,
		embeddedAssets,
	)
	if err != nil {
		logger.Error("failed to initialize application handlers", "error", err)
		os.Exit(1)
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go hub.Start(ctx, serverCfg.SampleInterval)

	mux := app.RegisterRoutes()
	handler := middleware.Chain(mux, collector, logger)

	srv := &http.Server{
		Addr:              ":" + serverCfg.Port,
		Handler:           handler,
		ReadHeaderTimeout: serverCfg.ReadHeaderTimeout,
	}

	serverErr := make(chan error, 1)
	go func() {
		logger.Info("starting server",
			"addr", srv.Addr,
			"env", serverCfg.Env,
			"version", serverCfg.AppVersion,
			"commit", serverCfg.GitCommit,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
		}
	}()

	select {
	case err := <-serverErr:
		logger.Error("http server terminated unexpectedly", "error", err)
		os.Exit(1)
	case <-ctx.Done():
		logger.Info("shutdown signal received; draining connections")
		collector.SetReady(false)
		shutdownCtx, cancel := context.WithTimeout(context.Background(), serverCfg.ShutdownTimeout)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown failed", "error", err)
			os.Exit(1)
		}
		logger.Info("server stopped cleanly")
	}
}

func buildLogger(env string) *slog.Logger {
	if env == "development" {
		return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
}
