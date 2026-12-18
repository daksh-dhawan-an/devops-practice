package middleware

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"devops-portfolio-dashboard/internal/telemetry"
)

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (sr *statusRecorder) WriteHeader(code int) {
	sr.status = code
	sr.ResponseWriter.WriteHeader(code)
}

// Flush forwards flushes to the underlying ResponseWriter for SSE streaming.
func (sr *statusRecorder) Flush() {
	if flusher, ok := sr.ResponseWriter.(http.Flusher); ok {
		flusher.Flush()
	}
}

// Unwrap supports http.ResponseController (Go 1.20+).
func (sr *statusRecorder) Unwrap() http.ResponseWriter {
	return sr.ResponseWriter
}

// Chain applies security headers, panic recovery, request logging, and telemetry recording.
func Chain(next http.Handler, collector *telemetry.Collector, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		setSecurityHeaders(w, r.URL.Path)

		rec := &statusRecorder{
			ResponseWriter: w,
			status:         http.StatusOK,
		}

		defer func() {
			if err := recover(); err != nil {
				logger.Error("http handler panic recovered",
					"error", err,
					"path", r.URL.Path,
					"stack", string(debug.Stack()),
				)
				if rec.status == http.StatusOK {
					http.Error(rec, "internal server error", http.StatusInternalServerError)
					rec.status = http.StatusInternalServerError
				}
			}
		}()

		next.ServeHTTP(rec, r)

		duration := time.Since(start)
		collector.RecordRequest(r.Method, r.URL.Path, rec.status, duration)

		// Avoid spamming info logs for Kubernetes liveness probes unless they fail.
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			if rec.status >= 400 {
				logger.Warn("health probe failed",
					"method", r.Method,
					"path", r.URL.Path,
					"status", rec.status,
					"duration_ms", float64(duration.Microseconds())/1000.0,
				)
			}
			return
		}

		logger.Info("http request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", float64(duration.Microseconds())/1000.0,
			"remote_addr", r.RemoteAddr,
		)
	})
}

func setSecurityHeaders(w http.ResponseWriter, path string) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	if path != "/metrics" {
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
	}
}
