// Command auth-service is the user authentication service of the k8s-demo
// project. It handles register/login/me, stores users in MySQL, caches
// rate-limit counters and tokens in Redis, publishes user.login events to
// RabbitMQ, registers with Consul for service discovery, exports OpenTelemetry
// traces (OTLP -> Jaeger) and Prometheus metrics.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/prometheus/client_golang/prometheus/promhttp"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"

	"github.com/k8s-demo/auth-service/internal/auth"
	"github.com/k8s-demo/auth-service/internal/config"
	"github.com/k8s-demo/auth-service/internal/middleware"
	"github.com/k8s-demo/auth-service/internal/mq"
	"github.com/k8s-demo/auth-service/internal/registry"
	"github.com/k8s-demo/auth-service/internal/store"
)

type requestBody struct {
	Username string `json:"username"`
	Password string `json:"password"`
}

type handler struct {
	svc     *auth.Service
	metrics *middleware.Metrics
	log     *slog.Logger
}

func main() {
	cfg := config.Load()
	logger := setupLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Tracing (best-effort).
	tp, err := initTracer(ctx, cfg.OTLPEndpoint, "auth-service")
	if err != nil {
		logger.Warn("tracing init failed, continuing without tracing", "error", err)
	} else {
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = tp.Shutdown(shutdownCtx)
		}()
	}

	// Storage.
	mysqlStore, err := store.NewMySQL(ctx, cfg.MySQLDSN, logger)
	if err != nil {
		logger.Error("mysql init failed", "error", err)
		os.Exit(1)
	}
	defer mysqlStore.Close()

	redisStore, err := store.NewRedis(ctx, cfg.RedisAddr, logger)
	if err != nil {
		logger.Error("redis init failed", "error", err)
		os.Exit(1)
	}
	defer redisStore.Close()

	// RabbitMQ publisher (best-effort: keep serving if unavailable).
	publisher, err := mq.NewPublisher(ctx, cfg.RabbitMQURL, logger)
	if err != nil {
		logger.Warn("rabbitmq init failed, login events will be dropped", "error", err)
		publisher = nil
	}
	if publisher != nil {
		defer publisher.Close()
	}

	// Consul registration (best-effort).
	deregister, err := registry.Register(cfg.ConsulAddr, "auth-service", cfg.HostIP, port(cfg.AppPort), logger)
	if err != nil {
		logger.Warn("consul registration failed, continuing", "error", err)
	} else {
		defer deregister()
	}

	svc := auth.New(mysqlStore, redisStore, publisher, cfg.JWTSecret, cfg.LoginRateLimit, cfg.GlobalRateLimit, logger)
	metrics := middleware.New()
	h := &handler{svc: svc, metrics: metrics, log: logger}

	mux := http.NewServeMux()
	mux.HandleFunc("POST /api/v1/auth/register", h.register)
	mux.HandleFunc("POST /api/v1/auth/login", h.login)
	mux.HandleFunc("GET /api/v1/user/me", h.me)
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	mux.Handle("/metrics", promhttp.Handler())

	var httpHandler http.Handler = mux
	httpHandler = metrics.Instrument(httpHandler)
	httpHandler = otelhttp.NewHandler(httpHandler, "auth-service")

	srv := &http.Server{
		Addr:              ":" + cfg.AppPort,
		Handler:           httpHandler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logger.Info("auth-service listening", "port", cfg.AppPort)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down auth-service")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func (h *handler) register(w http.ResponseWriter, r *http.Request) {
	var req requestBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		h.metrics.Register("error")
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "BAD_REQUEST", "message": "invalid request body"})
		return
	}
	user, err := h.svc.Register(r.Context(), req.Username, req.Password)
	switch {
	case err == nil:
		h.metrics.Register("success")
		writeJSON(w, http.StatusCreated, map[string]any{"id": user.ID, "username": user.Username})
	case errors.Is(err, auth.ErrUserExists):
		h.metrics.Register("exists")
		writeJSON(w, http.StatusConflict, map[string]string{"code": "USER_EXISTS", "message": "username already exists"})
	default:
		h.metrics.Register("error")
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "BAD_REQUEST", "message": err.Error()})
	}
}

func (h *handler) login(w http.ResponseWriter, r *http.Request) {
	var req requestBody
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		h.metrics.Login("fail")
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "BAD_REQUEST", "message": "invalid request body"})
		return
	}
	if req.Username == "" || req.Password == "" {
		h.metrics.Login("fail")
		writeJSON(w, http.StatusBadRequest, map[string]string{"code": "BAD_REQUEST", "message": "username and password are required"})
		return
	}

	ip := clientIP(r)
	result, err := h.svc.Login(r.Context(), ip, req.Username, req.Password)
	switch {
	case err == nil:
		h.metrics.Login("success")
		writeJSON(w, http.StatusOK, map[string]string{
			"token":    result.Token,
			"username": result.Username,
			"traceId":  result.TraceID,
		})
	case errors.Is(err, auth.ErrRateLimited):
		h.metrics.Login("ratelimited")
		writeJSON(w, http.StatusTooManyRequests, map[string]string{"code": "RATE_LIMITED", "message": "too many login attempts, please retry later"})
	case errors.Is(err, auth.ErrBadCredentials):
		h.metrics.Login("fail")
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "BAD_CREDENTIALS", "message": "invalid username or password"})
	default:
		h.metrics.Login("fail")
		h.metrics.DbError()
		h.log.Error("login failed", "error", err)
		writeJSON(w, http.StatusInternalServerError, map[string]string{"code": "INTERNAL_ERROR", "message": "internal error"})
	}
}

func (h *handler) me(w http.ResponseWriter, r *http.Request) {
	token := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	if token == "" {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "INVALID_TOKEN", "message": "missing token"})
		return
	}
	user, err := h.svc.Me(r.Context(), token)
	if err != nil {
		writeJSON(w, http.StatusUnauthorized, map[string]string{"code": "INVALID_TOKEN", "message": "invalid or expired token"})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"id":       user.ID,
		"username": user.Username,
		"roles":    splitRoles(user.Roles),
	})
}

func (h *handler) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *handler) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	deps := map[string]string{}
	if err := h.svc.PingMySQL(ctx); err != nil {
		deps["mysql"] = "unavailable"
	} else {
		deps["mysql"] = "ok"
	}
	if err := h.svc.PingRedis(ctx); err != nil {
		deps["redis"] = "unavailable"
	} else {
		deps["redis"] = "ok"
	}

	if deps["mysql"] == "ok" && deps["redis"] == "ok" {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "dependencies": deps})
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "degraded", "dependencies": deps})
}

func clientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		return strings.TrimSpace(strings.Split(xff, ",")[0])
	}
	if xr := r.Header.Get("X-Real-IP"); xr != "" {
		return strings.TrimSpace(xr)
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func splitRoles(roles string) []string {
	parts := strings.Split(roles, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		out = []string{"user"}
	}
	return out
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func port(p string) int {
	n, err := strconv.Atoi(p)
	if err != nil {
		return 8081
	}
	return n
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
