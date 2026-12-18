package middleware

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"runtime/debug"
	"strconv"
	"strings"
	"sync"
	"time"

	"devops-portfolio-dashboard/internal/telemetry"
)

type statusRecorder struct {
	http.ResponseWriter
	status      int
	wroteHeader bool
}

func (sr *statusRecorder) WriteHeader(code int) {
	if sr.wroteHeader {
		return
	}
	sr.status = code
	sr.wroteHeader = true
	sr.ResponseWriter.WriteHeader(code)
}

func (sr *statusRecorder) Write(b []byte) (int, error) {
	if !sr.wroteHeader {
		sr.wroteHeader = true
	}
	return sr.ResponseWriter.Write(b)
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

// Chain applies request correlation IDs, security headers, panic recovery, request logging, and telemetry recording.
func Chain(next http.Handler, collector *telemetry.Collector, logger *slog.Logger) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		reqID := resolveRequestID(r.Header.Get("X-Request-ID"))
		w.Header().Set("X-Request-ID", reqID)
		setSecurityHeaders(w, r)

		rec := &statusRecorder{
			ResponseWriter: w,
			status:         http.StatusOK,
		}

		defer func() {
			if err := recover(); err != nil {
				logger.Error("http handler panic recovered",
					"request_id", reqID,
					"error", err,
					"path", r.URL.Path,
					"stack", string(debug.Stack()),
				)
				if !rec.wroteHeader {
					http.Error(rec, "internal server error", http.StatusInternalServerError)
				}
			}
		}()

		next.ServeHTTP(rec, r)

		duration := time.Since(start)
		collector.RecordRequest(r.Method, r.URL.Path, rec.status, duration)

		// Avoid spamming info logs for Kubernetes probes unless they fail.
		if r.URL.Path == "/healthz" || r.URL.Path == "/readyz" {
			if rec.status >= 400 {
				logger.Warn("health probe failed",
					"request_id", reqID,
					"method", r.Method,
					"path", r.URL.Path,
					"status", rec.status,
					"duration_ms", float64(duration.Microseconds())/1000.0,
				)
			}
			return
		}

		logger.Info("http request",
			"request_id", reqID,
			"method", r.Method,
			"path", r.URL.Path,
			"status", rec.status,
			"duration_ms", float64(duration.Microseconds())/1000.0,
			"remote_addr", r.RemoteAddr,
		)
	})
}

func setSecurityHeaders(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("X-Frame-Options", "DENY")
	h.Set("Referrer-Policy", "strict-origin-when-cross-origin")
	h.Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
	h.Set("Cross-Origin-Opener-Policy", "same-origin")
	if r.TLS != nil || strings.EqualFold(r.Header.Get("X-Forwarded-Proto"), "https") {
		h.Set("Strict-Transport-Security", "max-age=31536000; includeSubDomains")
	}
	if r.URL.Path != "/metrics" {
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; style-src 'self'; img-src 'self' data:; connect-src 'self'; frame-ancestors 'none'; base-uri 'self'; form-action 'self'")
	}
}

func resolveRequestID(incoming string) string {
	trimmed := strings.TrimSpace(incoming)
	if trimmed != "" && len(trimmed) <= 64 && isSafeRequestID(trimmed) {
		return trimmed
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return strconv.FormatInt(time.Now().UnixNano(), 36)
	}
	return hex.EncodeToString(raw[:])
}

func isSafeRequestID(s string) bool {
	for i := 0; i < len(s); i++ {
		c := s[i]
		isAlphaNum := (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')
		if !isAlphaNum && c != '-' && c != '_' && c != '.' {
			return false
		}
	}
	return true
}

type rateBucket struct {
	count   int
	resetAt time.Time
}

// RateLimiter enforces fixed-window per-client and global caps to protect expensive endpoints.
type RateLimiter struct {
	perClientLimit int
	globalLimit    int
	window         time.Duration

	mu          sync.Mutex
	clients     map[string]*rateBucket
	globalCount int
	globalReset time.Time
}

// NewRateLimiter creates a RateLimiter allowing perClientLimit requests per window per client IP
// and a global ceiling of max(perClientLimit*4, perClientLimit) requests per window.
func NewRateLimiter(perClientLimit int, window time.Duration) *RateLimiter {
	if perClientLimit < 1 {
		perClientLimit = 1
	}
	if window <= 0 {
		window = time.Minute
	}
	return &RateLimiter{
		perClientLimit: perClientLimit,
		globalLimit:    perClientLimit * 4,
		window:         window,
		clients:        make(map[string]*rateBucket),
		globalReset:    time.Now().Add(window),
	}
}

// Allow checks whether a request from clientKey is permitted right now.
func (rl *RateLimiter) Allow(clientKey string) (allowed bool, retryAfterSec int) {
	now := time.Now()

	rl.mu.Lock()
	defer rl.mu.Unlock()

	if now.After(rl.globalReset) {
		rl.globalCount = 0
		rl.globalReset = now.Add(rl.window)
		// Periodically prune expired client entries to keep memory bounded.
		for k, b := range rl.clients {
			if now.After(b.resetAt) {
				delete(rl.clients, k)
			}
		}
	}

	if rl.globalCount >= rl.globalLimit {
		return false, secondsUntil(rl.globalReset, now)
	}

	b, exists := rl.clients[clientKey]
	if !exists || now.After(b.resetAt) {
		rl.clients[clientKey] = &rateBucket{
			count:   1,
			resetAt: now.Add(rl.window),
		}
		rl.globalCount++
		return true, 0
	}

	if b.count >= rl.perClientLimit {
		return false, secondsUntil(b.resetAt, now)
	}

	b.count++
	rl.globalCount++
	return true, 0
}

// Wrap returns an http.Handler middleware enforcing the rate limit.
func (rl *RateLimiter) Wrap(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		clientIP := extractClientIP(r)
		if ok, retryAfter := rl.Allow(clientIP); !ok {
			w.Header().Set("Content-Type", "application/json; charset=utf-8")
			w.Header().Set("Retry-After", strconv.Itoa(retryAfter))
			w.WriteHeader(http.StatusTooManyRequests)
			_ = json.NewEncoder(w).Encode(map[string]any{
				"error":               "rate limit exceeded",
				"retry_after_seconds": retryAfter,
			})
			return
		}
		next(w, r)
	}
}

func extractClientIP(r *http.Request) string {
	if xff := strings.TrimSpace(r.Header.Get("X-Forwarded-For")); xff != "" {
		first, _, _ := strings.Cut(xff, ",")
		if ip := net.ParseIP(strings.TrimSpace(first)); ip != nil {
			return ip.String()
		}
	}
	if xri := strings.TrimSpace(r.Header.Get("X-Real-IP")); xri != "" {
		if ip := net.ParseIP(xri); ip != nil {
			return ip.String()
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err == nil && host != "" {
		return host
	}
	return r.RemoteAddr
}

func secondsUntil(target, now time.Time) int {
	secs := int(target.Sub(now).Seconds()) + 1
	if secs < 1 {
		return 1
	}
	return secs
}
