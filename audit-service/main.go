// Command audit-service consumes user.login events from RabbitMQ, persists
// them to MySQL as audit records, and exposes a query API. It demonstrates the
// message-queue flow: auth-service publishes, audit-service consumes async.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/k8s-demo/audit-service/internal/api"
	"github.com/k8s-demo/audit-service/internal/config"
	"github.com/k8s-demo/audit-service/internal/middleware"
	"github.com/k8s-demo/audit-service/internal/mq"
	"github.com/k8s-demo/audit-service/internal/registry"
	"github.com/k8s-demo/audit-service/internal/store"
	"github.com/prometheus/client_golang/prometheus/promhttp"
	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	semconv "go.opentelemetry.io/otel/semconv/v1.26.0"
)

// loginEvent mirrors the payload published by auth-service.
type loginEvent struct {
	Username  string `json:"username"`
	Event     string `json:"event"`
	TraceID   string `json:"trace_id"`
	SourceIP  string `json:"source_ip"`
	Timestamp string `json:"timestamp"`
}

func main() {
	cfg := config.Load()
	logger := setupLogger(cfg.LogLevel)
	slog.SetDefault(logger)

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	// Tracing (best-effort).
	tp, err := initTracer(ctx, cfg.OTLPEndpoint, "audit-service")
	if err != nil {
		logger.Warn("tracing init failed, continuing without tracing", "error", err)
	} else {
		defer func() {
			shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = tp.Shutdown(shutdownCtx)
		}()
	}
	tracer := otel.Tracer("audit-service")

	// Storage.
	mysqlStore, err := store.NewMySQL(ctx, cfg.MySQLDSN, logger)
	if err != nil {
		logger.Error("mysql init failed", "error", err)
		os.Exit(1)
	}
	defer mysqlStore.Close()

	// RabbitMQ consumer (best-effort).
	consumer, err := mq.New(ctx, cfg.RabbitMQURL, logger)
	if err != nil {
		logger.Error("rabbitmq init failed", "error", err)
		os.Exit(1)
	}
	defer consumer.Close()

	// Consul registration (best-effort).
	deregister, err := registry.Register(cfg.ConsulAddr, "audit-service", cfg.HostIP, port(cfg.AppPort), logger)
	if err != nil {
		logger.Warn("consul registration failed, continuing", "error", err)
	} else {
		defer deregister()
	}

	metrics := middleware.New()
	h := api.New(mysqlStore, consumer, metrics, logger)

	// Message handler: parse -> child span under remote parent -> persist.
	handler := func(ctx context.Context, body []byte, headers amqp.Table) error {
		var ev loginEvent
		if err := json.Unmarshal(body, &ev); err != nil {
			metrics.ConsumeError("parse")
			return mq.ErrParse
		}

		start := time.Now()
		defer func() { metrics.ObserveConsume(time.Since(start).Seconds()) }()

		ctx, span := tracer.Start(ctx, "user.login.consume")
		defer span.End()
		span.SetAttributes(
			attribute.String("messaging.system", "rabbitmq"),
			attribute.String("messaging.routing_key", "user.login"),
			attribute.String("user.username", ev.Username),
			attribute.String("user.source_ip", ev.SourceIP),
		)

		if err := mysqlStore.InsertLog(ctx, ev.Username, ev.Event, ev.TraceID, ev.SourceIP); err != nil {
			span.RecordError(err)
			metrics.ConsumeError("db")
			metrics.Insert("error")
			return mq.ErrPersist
		}
		metrics.Consumed()
		metrics.Insert("ok")
		logger.Info("audit event persisted",
			"username", ev.Username, "event", ev.Event, "trace_id", ev.TraceID, "source_ip", ev.SourceIP)
		return nil
	}

	go consumer.Run(ctx, handler)

	// HTTP API.
	mux := h.Routes()
	mux.Handle("/metrics", promhttp.Handler())

	var httpHandler http.Handler = mux
	httpHandler = metrics.Instrument(httpHandler)

	srv := &http.Server{
		Addr:              ":" + cfg.AppPort,
		Handler:           httpHandler,
		ReadHeaderTimeout: 10 * time.Second,
	}

	go func() {
		logger.Info("audit-service listening", "port", cfg.AppPort)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("http server error", "error", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("shutting down audit-service")
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = srv.Shutdown(shutdownCtx)
}

func port(p string) int {
	n, err := strconv.Atoi(p)
	if err != nil {
		return 8082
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
