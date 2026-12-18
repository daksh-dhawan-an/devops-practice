package handlers

import (
	"encoding/json"
	"fmt"
	"html/template"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"

	"devops-portfolio-dashboard/internal/config"
	"devops-portfolio-dashboard/internal/middleware"
	"devops-portfolio-dashboard/internal/telemetry"
)

// App holds dependencies injected into HTTP handlers.
type App struct {
	ServerCfg    config.ServerConfig
	Portfolio    config.PortfolioConfig
	Collector    *telemetry.Collector
	Hub          *telemetry.Hub
	Logger       *slog.Logger
	Templates    *template.Template
	StaticFS     http.Handler
	ProbeLimiter *middleware.RateLimiter
}

type homeViewData struct {
	Server          config.ServerConfig
	Portfolio       config.PortfolioConfig
	InitialSnapshot telemetry.Snapshot
}

// NewApp parses templates (from disk override or embedded FS) and wires static asset serving.
func NewApp(
	serverCfg config.ServerConfig,
	portfolio config.PortfolioConfig,
	collector *telemetry.Collector,
	hub *telemetry.Hub,
	logger *slog.Logger,
	embeddedTemplates fs.FS,
	embeddedStatic fs.FS,
) (*App, error) {
	var tmpl *template.Template
	var err error

	if serverCfg.TemplatesDir != "" {
		tmpl, err = template.ParseGlob(filepath.Join(serverCfg.TemplatesDir, "*.html"))
	} else if _, statErr := os.Stat("templates/home.html"); statErr == nil && serverCfg.Env == "development" {
		tmpl, err = template.ParseGlob("templates/*.html")
	} else {
		tmpl, err = template.ParseFS(embeddedTemplates, "templates/*.html")
	}
	if err != nil {
		return nil, fmt.Errorf("parse html templates: %w", err)
	}

	var staticHandler http.Handler
	if serverCfg.StaticDir != "" {
		staticHandler = http.FileServer(http.Dir(serverCfg.StaticDir))
	} else if _, statErr := os.Stat("static"); statErr == nil && serverCfg.Env == "development" {
		staticHandler = http.FileServer(http.Dir("static"))
	} else {
		subStatic, subErr := fs.Sub(embeddedStatic, "static")
		if subErr != nil {
			return nil, fmt.Errorf("create static sub-fs: %w", subErr)
		}
		staticHandler = http.FileServer(http.FS(subStatic))
	}

	staticWithCache := withStaticCacheControl(http.StripPrefix("/static/", staticHandler), serverCfg.Env)

	return &App{
		ServerCfg:    serverCfg,
		Portfolio:    portfolio,
		Collector:    collector,
		Hub:          hub,
		Logger:       logger,
		Templates:    tmpl,
		StaticFS:     staticWithCache,
		ProbeLimiter: middleware.NewRateLimiter(serverCfg.ProbeRateLimitPerMin, time.Minute),
	}, nil
}

// RegisterRoutes configures public web UI, API, SSE, probe, and optional same-port metrics endpoints.
func (a *App) RegisterRoutes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", a.StaticFS)
	mux.HandleFunc("GET /{$}", a.handleHome)
	mux.HandleFunc("GET /healthz", a.handleHealthz)
	mux.HandleFunc("GET /readyz", a.handleReadyz)
	if a.ServerCfg.MetricsPort == "" || a.ServerCfg.MetricsPort == a.ServerCfg.Port {
		mux.HandleFunc("GET /metrics", a.handleMetrics)
	}
	mux.HandleFunc("GET /api/v1/portfolio", a.handlePortfolioAPI)
	mux.HandleFunc("GET /api/v1/telemetry", a.handleTelemetryAPI)
	mux.HandleFunc("GET /api/v1/stream", a.handleStreamSSE)
	mux.HandleFunc("POST /api/v1/probe-test", a.ProbeLimiter.Wrap(a.handleProbeTest))
	return mux
}

// RegisterMetricsRoutes configures the internal-only Prometheus metrics and probe mux.
func (a *App) RegisterMetricsRoutes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /metrics", a.handleMetrics)
	mux.HandleFunc("GET /healthz", a.handleHealthz)
	mux.HandleFunc("GET /readyz", a.handleReadyz)
	return mux
}

func withStaticCacheControl(next http.Handler, env string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if env == "development" {
			w.Header().Set("Cache-Control", "no-cache")
		} else {
			w.Header().Set("Cache-Control", "public, max-age=3600")
		}
		next.ServeHTTP(w, r)
	})
}

func (a *App) handleHome(w http.ResponseWriter, r *http.Request) {
	data := homeViewData{
		Server:          a.ServerCfg,
		Portfolio:       a.Portfolio,
		InitialSnapshot: a.Collector.Snapshot(),
	}

	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	if err := a.Templates.ExecuteTemplate(w, "home.html", data); err != nil {
		a.Logger.Error("render home template", "error", err)
		http.Error(w, "template error", http.StatusInternalServerError)
	}
}

func (a *App) handleHealthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"status":  "ok",
		"version": a.ServerCfg.AppVersion,
		"commit":  a.ServerCfg.GitCommit,
	})
}

func (a *App) handleReadyz(w http.ResponseWriter, _ *http.Request) {
	if !a.Collector.IsReady() {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{
			"status": "draining",
		})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"status": "ready",
	})
}

func (a *App) handleMetrics(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write([]byte(a.Collector.PrometheusText()))
}

func (a *App) handlePortfolioAPI(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.Portfolio)
}

func (a *App) handleTelemetryAPI(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, a.Collector.Snapshot())
}

func (a *App) handleStreamSSE(w http.ResponseWriter, r *http.Request) {
	flusher, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}

	ch, cleanup, subscribed := a.Hub.TrySubscribe()
	if !subscribed {
		w.Header().Set("Retry-After", "5")
		writeJSON(w, http.StatusServiceUnavailable, map[string]string{
			"error": "maximum concurrent telemetry stream capacity reached",
		})
		return
	}
	defer cleanup()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")

	rc := http.NewResponseController(w)
	keepAlive := time.NewTicker(15 * time.Second)
	defer keepAlive.Stop()

	for {
		select {
		case <-r.Context().Done():
			return
		case payload, open := <-ch:
			if !open {
				return
			}
			_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if _, err := fmt.Fprintf(w, "event: telemetry\ndata: %s\n\n", payload); err != nil {
				return
			}
			flusher.Flush()
		case <-keepAlive.C:
			_ = rc.SetWriteDeadline(time.Now().Add(30 * time.Second))
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil {
				return
			}
			flusher.Flush()
		}
	}
}

func (a *App) handleProbeTest(w http.ResponseWriter, r *http.Request) {
	r.Body = http.MaxBytesReader(w, r.Body, 4096)

	if !a.ServerCfg.EnableLoadSim {
		writeJSON(w, http.StatusForbidden, map[string]string{
			"error": "probe simulation disabled in this environment",
		})
		return
	}

	// Run a bounded burst of internal worker goroutines so visitors
	// can observe real goroutine, latency, and access-log changes on the live dashboard.
	const workers = 8
	var wg sync.WaitGroup
	wg.Add(workers)
	for i := 0; i < workers; i++ {
		go func(idx int) {
			defer wg.Done()
			start := time.Now()
			time.Sleep(time.Duration(3+idx%5) * time.Millisecond)
			a.Collector.RecordRequest("PROBE", "/internal/synthetic-check", http.StatusOK, time.Since(start))
		}(i)
	}
	wg.Wait()

	writeJSON(w, http.StatusOK, map[string]any{
		"status":   "completed",
		"probes":   workers,
		"snapshot": a.Collector.Snapshot(),
	})
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}
