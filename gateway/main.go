// Command gateway is the API gateway of the k8s-demo project. It provides
// routing to downstream Go services, per-IP rate limiting, per-upstream
// circuit breaking, Consul service discovery (with direct-address fallback),
// distributed tracing (OTLP -> Jaeger) and Prometheus metrics.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"

	"github.com/k8s-demo/gateway/internal/breaker"
	"github.com/k8s-demo/gateway/internal/config"
	"github.com/k8s-demo/gateway/internal/discovery"
	"github.com/k8s-demo/gateway/internal/middleware"
	"github.com/k8s-demo/gateway/internal/proxy"
	"github.com/k8s-demo/gateway/internal/ratelimit"
)

func main() {
	cfg := config.Load()
	logger := setupLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Distributed tracing (best-effort: keep serving if the collector is down).
	tp, err := initTracer(ctx, cfg.OTLPEndpoint, "gateway")
	if err != nil {
		logger.Warn("tracing initialization failed, continuing without tracing", "error", err)
	} else {
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = tp.Shutdown(shutdownCtx)
		}()
	}

	// Service discovery: Consul first, direct addresses as fallback.
	direct := map[string]string{
		discovery.AuthService:  cfg.AuthServiceDirectAddr,
		discovery.AuditService: cfg.AuditServiceDirectAddr,
	}
	disc, _ := discovery.NewClient(cfg.ConsulAddr, direct, cfg.DiscoveryCacheTTL, logger)

	// Circuit breakers, one per upstream.
	breakers := map[string]*breaker.Breaker{
		discovery.AuthService:  breaker.New(breaker.DefaultConfig()),
		discovery.AuditService: breaker.New(breaker.DefaultConfig()),
	}

	// Per-client-IP rate limiting.
	limiter := ratelimit.New(cfg.RateLimitQPS, int(cfg.RateLimitQPS), cfg.RateLimitCleanupInterval)
	defer limiter.Stop()

	metrics := middleware.New()

	h := proxy.New(proxy.Dependencies{
		Discovery: disc,
		Breakers:  breakers,
		Metrics:   metrics,
		JWTSecret: cfg.JWTSecret,
		Logger:    logger,
		Transport: otelhttp.NewTransport(http.DefaultTransport),
	})

	// Middleware order (outermost first): tracing -> metrics -> rate limit -> routes.
	var handler http.Handler = h.Routes()
	handler = rateLimitMiddleware(limiter, metrics)(handler)
	handler = metrics.Instrument(handler)
	handler = otelhttp.NewHandler(handler, "gateway")

	srv := &http.Server{
		Addr:              ":" + cfg.AppPort,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logger.Info("gateway listening", "port", cfg.AppPort)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down gateway")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

// rateLimitMiddleware enforces the per-IP token bucket on /api routes only.
func rateLimitMiddleware(l *ratelimit.IPLimiter, m *middleware.Metrics) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !strings.HasPrefix(r.URL.Path, "/api/") {
				next.ServeHTTP(w, r)
				return
			}

			res := l.Allow(ratelimit.ClientIP(r), time.Now())
			w.Header().Set("X-RateLimit-Limit", itoa(res.Limit))
			w.Header().Set("X-RateLimit-Remaining", itoa(res.Remaining))
			if !res.Allowed {
				m.RateRejected()
				w.Header().Set("Retry-After", itoa(int(res.RetryAfter.Seconds())+1))
				proxy.WriteJSON(w, http.StatusTooManyRequests, map[string]string{
					"code":    "RATE_LIMITED",
					"message": "too many requests",
				})
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

func itoa(v int) string {
	return strconv.Itoa(v)
}

func setupLogger(level string) *slog.Logger {
	var lvl slog.Level
	switch strings.ToLower(level) {
	case "debug":
		lvl = slog.LevelDebug
	case "warn":
		lvl = slog.LevelWarn
	case "error":
		lvl = slog.LevelError
	default:
		lvl = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: lvl}))
}

func initTracer(ctx context.Context, endpoint, serviceName string) (*sdktrace.TracerProvider, error) {
	exp, err := otlptracegrpc.New(ctx,
		otlptracegrpc.WithEndpoint(endpoint),
		otlptracegrpc.WithInsecure(),
	)
	if err != nil {
		return nil, err
	}
	tp := sdktrace.NewTracerProvider(
		sdktrace.WithBatcher(exp),
		sdktrace.WithResource(resource.NewWithAttributes(
			semconv.SchemaURL,
			semconv.ServiceName(serviceName),
		)),
	)
	otel.SetTracerProvider(tp)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{},
		propagation.Baggage{},
	))
	return tp, nil
}
