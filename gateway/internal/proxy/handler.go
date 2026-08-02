// Package proxy wires the gateway HTTP routes: JWT validation, upstream
// reverse proxying with circuit breaking, and health/metrics endpoints.
package proxy

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"time"

	"github.com/golang-jwt/jwt/v5"
	"github.com/k8s-demo/gateway/internal/breaker"
	"github.com/k8s-demo/gateway/internal/discovery"
	"github.com/k8s-demo/gateway/internal/middleware"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/otel/trace"
)

// Dependencies bundles everything the handler needs. It is kept as a plain
// struct so main() can wire the components explicitly (high cohesion, low
// coupling between the gateway's internal packages).
type Dependencies struct {
	Discovery *discovery.Client
	Breakers  map[string]*breaker.Breaker
	Metrics   *middleware.Metrics
	JWTSecret string
	Logger    *slog.Logger
	Transport http.RoundTripper
}

// Handler implements the gateway HTTP surface.
type Handler struct {
	deps Dependencies
}

// New creates a gateway handler from its dependencies.
func New(deps Dependencies) *Handler {
	return &Handler{deps: deps}
}

// Routes builds the full gateway mux.
func (h *Handler) Routes() http.Handler {
	mux := http.NewServeMux()

	// User / auth traffic is routed to auth-service.
	mux.HandleFunc("POST /api/v1/auth/register", h.proxy(discovery.AuthService))
	mux.HandleFunc("POST /api/v1/auth/login", h.proxy(discovery.AuthService))
	mux.HandleFunc("GET /api/v1/user/me", h.jwt(h.proxy(discovery.AuthService)))

	// Audit traffic is routed to audit-service.
	mux.HandleFunc("GET /api/v1/audit/logs", h.proxy(discovery.AuditService))

	// Gateway observability endpoints.
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.Handle("/metrics", promhttp.Handler())

	return mux
}

// proxy returns a handler that forwards a request to the named upstream
// service, applying the circuit breaker and distributed tracing.
func (h *Handler) proxy(upstream string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ctx := r.Context()

		// Expose the trace id on the response for easy debugging.
		setTraceID(w, ctx)

		// Service discovery (Consul, with direct-address fallback).
		target, err := h.deps.Discovery.Target(ctx, upstream)
		if err != nil {
			h.deps.Logger.Error("no upstream target", "upstream", upstream, "error", err)
			WriteJSON(w, http.StatusServiceUnavailable, map[string]string{
				"code":    "NO_UPSTREAM",
				"message": "no healthy upstream available",
			})
			return
		}

		// Circuit breaker.
		br := h.deps.Breakers[upstream]
		if br == nil {
			br = breaker.New(breaker.DefaultConfig())
			h.deps.Breakers[upstream] = br
		}
		if !br.Allow(time.Now()) {
			h.deps.Metrics.SetBreakerState(upstream, int(br.State()))
			h.deps.Logger.Warn("request rejected by circuit breaker", "upstream", upstream)
			WriteJSON(w, http.StatusServiceUnavailable, map[string]string{
				"code":    "CIRCUIT_OPEN",
				"message": "circuit breaker open for " + upstream,
			})
			return
		}

		// Reverse proxy to the discovered instance.
		targetURL, err := url.Parse("http://" + target)
		if err != nil {
			WriteJSON(w, http.StatusBadGateway, map[string]string{
				"code":    "UPSTREAM_ERROR",
				"message": "invalid upstream target",
			})
			return
		}

		rp := httputil.NewSingleHostReverseProxy(targetURL)
		rp.Transport = h.deps.Transport

		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		upstreamFailed := false
		rp.ErrorHandler = func(rw http.ResponseWriter, _ *http.Request, err error) {
			upstreamFailed = true
			h.deps.Logger.Warn("upstream request failed", "upstream", upstream, "error", err)
			br.Record(false, time.Now())
			h.deps.Metrics.UpstreamFailure(upstream)
			h.deps.Metrics.SetBreakerState(upstream, int(br.State()))
			WriteJSON(rw, http.StatusBadGateway, map[string]string{
				"code":    "UPSTREAM_ERROR",
				"message": "upstream unreachable",
			})
		}

		rp.ServeHTTP(rec, r)

		// Record the outcome into the breaker window.
		if !upstreamFailed {
			if rec.status >= http.StatusInternalServerError {
				br.Record(false, time.Now())
				h.deps.Metrics.UpstreamFailure(upstream)
			} else {
				br.Record(true, time.Now())
			}
			h.deps.Metrics.SetBreakerState(upstream, int(br.State()))
		}
	}
}

// jwt validates the Bearer token signature and expiry at the gateway layer.
// The authoritative user check still happens at auth-service.
func (h *Handler) jwt(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		tokenStr, found := strings.CutPrefix(auth, "Bearer ")
		if !found || tokenStr == "" {
			WriteJSON(w, http.StatusUnauthorized, map[string]string{
				"code":    "UNAUTHORIZED",
				"message": "missing bearer token",
			})
			return
		}

		token, err := jwt.Parse(tokenStr, func(t *jwt.Token) (interface{}, error) {
			if _, ok := t.Method.(*jwt.SigningMethodHMAC); !ok {
				return nil, fmt.Errorf("unexpected signing method: %v", t.Header["alg"])
			}
			return []byte(h.deps.JWTSecret), nil
		})
		if err != nil || !token.Valid {
			WriteJSON(w, http.StatusUnauthorized, map[string]string{
				"code":    "UNAUTHORIZED",
				"message": "invalid or expired token",
			})
			return
		}
		next(w, r)
	}
}

func (h *Handler) healthz(w http.ResponseWriter, _ *http.Request) {
	WriteJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// readyz reports degraded status when upstream services cannot be resolved.
func (h *Handler) readyz(w http.ResponseWriter, r *http.Request) {
	deps := map[string]string{}
	for _, svc := range []string{discovery.AuthService, discovery.AuditService} {
		targets, err := h.deps.Discovery.HealthyTargets(r.Context(), svc)
		if err != nil || len(targets) == 0 {
			deps[svc] = "unavailable"
		} else {
			deps[svc] = "ok"
		}
	}

	allOK := true
	for _, v := range deps {
		if v != "ok" {
			allOK = false
		}
	}
	if allOK {
		WriteJSON(w, http.StatusOK, map[string]any{"status": "ok", "dependencies": deps})
		return
	}
	WriteJSON(w, http.StatusServiceUnavailable, map[string]any{
		"status":       "degraded",
		"dependencies": deps,
	})
}

func setTraceID(w http.ResponseWriter, ctx context.Context) {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		w.Header().Set("X-Trace-Id", sc.TraceID().String())
	}
}

// WriteJSON writes a JSON response with the given status code.
func WriteJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// statusRecorder captures the response status code written by a handler.
type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}
