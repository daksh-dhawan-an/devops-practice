package middleware

import (
	"crypto/tls"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"

	"devops-portfolio-dashboard/internal/telemetry"
)

func TestChainSecurityHeadersAndPanicRecovery(t *testing.T) {
	collector := telemetry.NewCollector("1.0.0", "test")
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))

	mux := http.NewServeMux()
	mux.HandleFunc("GET /ok", func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte("ok"))
	})
	mux.HandleFunc("GET /panic", func(http.ResponseWriter, *http.Request) {
		panic("boom")
	})

	handler := Chain(mux, collector, logger)

	req := httptest.NewRequest(http.MethodGet, "/ok", nil)
	req.TLS = &tls.ConnectionState{}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d", rec.Code)
	}
	if rec.Header().Get("X-Request-ID") == "" {
		t.Fatal("expected generated X-Request-ID header")
	}
	if rec.Header().Get("Strict-Transport-Security") == "" {
		t.Fatal("expected HSTS header on TLS request")
	}
	if rec.Header().Get("X-Frame-Options") != "DENY" {
		t.Fatalf("expected X-Frame-Options DENY, got %q", rec.Header().Get("X-Frame-Options"))
	}

	reqPanic := httptest.NewRequest(http.MethodGet, "/panic", nil)
	reqPanic.Header.Set("X-Request-ID", "trace-123")
	recPanic := httptest.NewRecorder()
	handler.ServeHTTP(recPanic, reqPanic)

	if recPanic.Code != http.StatusInternalServerError {
		t.Fatalf("expected 500 on panic, got %d", recPanic.Code)
	}
	if recPanic.Header().Get("X-Request-ID") != "trace-123" {
		t.Fatalf("expected preserved X-Request-ID trace-123, got %q", recPanic.Header().Get("X-Request-ID"))
	}
}
