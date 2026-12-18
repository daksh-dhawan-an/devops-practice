package handlers

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"testing/fstest"

	"devops-portfolio-dashboard/internal/config"
	"devops-portfolio-dashboard/internal/telemetry"
)

func newTestApp(t *testing.T) *App {
	t.Helper()

	serverCfg := config.ServerConfig{
		Port:          "8080",
		Env:           "test",
		AppName:       "test-app",
		AppVersion:    "0.1.0",
		GitCommit:     "testsha",
		EnableLoadSim: true,
	}
	portfolio := config.PortfolioConfig{
		Profile: config.Profile{
			Name:           "Test DevOps",
			Title:          "SRE",
			AvatarInitials: "TD",
		},
	}

	embedded := fstest.MapFS{
		"templates/home.html": &fstest.MapFile{
			Data: []byte(`<!doctype html><html><body>{{.Portfolio.Profile.Name}} - {{.InitialSnapshot.AppVersion}}</body></html>`),
		},
		"static/app.js": &fstest.MapFile{
			Data: []byte(`console.log("ok");`),
		},
	}

	collector := telemetry.NewCollector("0.1.0", "testsha")
	hub := telemetry.NewHub(collector)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	app, err := NewApp(serverCfg, portfolio, collector, hub, logger, embedded, embedded)
	if err != nil {
		t.Fatalf("NewApp failed: %v", err)
	}
	return app
}

func TestHomeAndHealthEndpoints(t *testing.T) {
	app := newTestApp(t)
	mux := app.RegisterRoutes()

	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 on /, got %d", rec.Code)
	}
	if !strings.Contains(rec.Body.String(), "Test DevOps - 0.1.0") {
		t.Fatalf("unexpected home response: %s", rec.Body.String())
	}

	reqHealth := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	recHealth := httptest.NewRecorder()
	mux.ServeHTTP(recHealth, reqHealth)
	if recHealth.Code != http.StatusOK {
		t.Fatalf("expected 200 on /healthz, got %d", recHealth.Code)
	}
}

func TestReadyzDrainingState(t *testing.T) {
	app := newTestApp(t)
	mux := app.RegisterRoutes()

	app.Collector.SetReady(false)
	req := httptest.NewRequest(http.MethodGet, "/readyz", nil)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)

	if rec.Code != http.StatusServiceUnavailable {
		t.Fatalf("expected 503 when draining, got %d", rec.Code)
	}
}

func TestTelemetryAndProbeEndpoints(t *testing.T) {
	app := newTestApp(t)
	mux := app.RegisterRoutes()

	reqProbe := httptest.NewRequest(http.MethodPost, "/api/v1/probe-test", nil)
	recProbe := httptest.NewRecorder()
	mux.ServeHTTP(recProbe, reqProbe)
	if recProbe.Code != http.StatusOK {
		t.Fatalf("expected 200 on probe-test, got %d", recProbe.Code)
	}

	reqTel := httptest.NewRequest(http.MethodGet, "/api/v1/telemetry", nil)
	recTel := httptest.NewRecorder()
	mux.ServeHTTP(recTel, reqTel)
	if recTel.Code != http.StatusOK {
		t.Fatalf("expected 200 on telemetry API, got %d", recTel.Code)
	}

	var snap telemetry.Snapshot
	if err := json.Unmarshal(recTel.Body.Bytes(), &snap); err != nil {
		t.Fatalf("unmarshal telemetry response: %v", err)
	}
	if snap.TotalRequests < 8 {
		t.Fatalf("expected probe test to record >= 8 requests, got %d", snap.TotalRequests)
	}
}
