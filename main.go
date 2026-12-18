package main

import (
	"context"
	"embed"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"devops-portfolio-dashboard/internal/config"
	"devops-portfolio-dashboard/internal/handlers"
	"devops-portfolio-dashboard/internal/middleware"
	"devops-portfolio-dashboard/internal/telemetry"
)

//go:embed templates static config
var embeddedAssets embed.FS

// Build-time metadata populated via -ldflags when building release binaries.
var (
	buildVersion = ""
	buildCommit  = ""
)

func main() {
	healthcheck := flag.Bool("healthcheck", false, "check local /healthz endpoint and exit")
	preStopDelay := flag.Duration("prestop", 0, "sleep for the given duration before exiting (for distroless Kubernetes preStop hooks)")
	flag.Parse()

	if *preStopDelay > 0 {
		time.Sleep(*preStopDelay)
		return
	}

	serverCfg := config.LoadServerConfig()
	if buildVersion != "" && serverCfg.AppVersion == "1.0.0" {
		serverCfg.AppVersion = buildVersion
	}
	if buildCommit != "" && serverCfg.GitCommit == "dev" {
		serverCfg.GitCommit = buildCommit
	}

	if *healthcheck {
		os.Exit(runHealthcheck(serverCfg.Port))
	}

	logger := buildLogger(serverCfg.Env)

	portfolioCfg, err := config.LoadPortfolio(serverCfg.ConfigPath, embeddedAssets, "config/portfolio.json")
	if err != nil {
		logger.Error("failed to load portfolio configuration", "error", err)
		os.Exit(1)
	}

	collector := telemetry.NewCollector(serverCfg.AppVersion, serverCfg.GitCommit)
	hub := telemetry.NewHubWithLimit(collector, serverCfg.MaxSSEClients)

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

	publicMux := app.RegisterRoutes()
	publicHandler := middleware.Chain(publicMux, collector, logger)

	publicSrv := &http.Server{
		Addr:              ":" + serverCfg.Port,
		Handler:           publicHandler,
		ReadTimeout:       serverCfg.ReadTimeout,
		ReadHeaderTimeout: serverCfg.ReadHeaderTimeout,
		IdleTimeout:       serverCfg.IdleTimeout,
		MaxHeaderBytes:    serverCfg.MaxHeaderBytes,
	}

	var metricsSrv *http.Server
	if serverCfg.MetricsPort != "" && serverCfg.MetricsPort != serverCfg.Port {
		metricsSrv = &http.Server{
			Addr:              ":" + serverCfg.MetricsPort,
			Handler:           app.RegisterMetricsRoutes(),
			ReadTimeout:       5 * time.Second,
			ReadHeaderTimeout: 3 * time.Second,
			WriteTimeout:      10 * time.Second,
			IdleTimeout:       60 * time.Second,
		}
	}

	serverErr := make(chan error, 2)
	go func() {
		logger.Info("starting public server",
			"addr", publicSrv.Addr,
			"env", serverCfg.Env,
			"version", serverCfg.AppVersion,
			"commit", serverCfg.GitCommit,
			"metrics_port", serverCfg.MetricsPort,
			"probe_sim_enabled", serverCfg.EnableLoadSim,
		)
		if err := publicSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			serverErr <- fmt.Errorf("public server: %w", err)
		}
	}()

	if metricsSrv != nil {
		go func() {
			logger.Info("starting internal metrics server", "addr", metricsSrv.Addr)
			if err := metricsSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
				serverErr <- fmt.Errorf("metrics server: %w", err)
			}
		}()
	}

	select {
	case err := <-serverErr:
		logger.Error("http server terminated unexpectedly", "error", err)
		os.Exit(1)
	case <-ctx.Done():
		logger.Info("shutdown signal received; draining connections")
		collector.SetReady(false)
		hub.CloseAll()

		shutdownCtx, cancel := context.WithTimeout(context.Background(), serverCfg.ShutdownTimeout)
		defer cancel()

		if err := publicSrv.Shutdown(shutdownCtx); err != nil {
			logger.Error("graceful shutdown of public server failed", "error", err)
			os.Exit(1)
		}
		if metricsSrv != nil {
			if err := metricsSrv.Shutdown(shutdownCtx); err != nil {
				logger.Error("graceful shutdown of metrics server failed", "error", err)
				os.Exit(1)
			}
		}
		logger.Info("servers stopped cleanly")
	}
}

func runHealthcheck(port string) int {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get("http://127.0.0.1:" + port + "/healthz")
	if err != nil {
		return 1
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return 1
	}
	return 0
}

func buildLogger(env string) *slog.Logger {
	if env == "development" {
		return slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo}))
}
