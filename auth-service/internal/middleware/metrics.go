// Package middleware provides Prometheus metrics middleware for the service.
package middleware

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics holds the prometheus collectors for this service.
type Metrics struct {
	requestTotal    *prometheus.CounterVec
	requestDuration *prometheus.HistogramVec
	loginTotal      *prometheus.CounterVec
	registerTotal   *prometheus.CounterVec
	dbErrorTotal    prometheus.Counter
	mqPublishTotal  *prometheus.CounterVec
}

// New registers the metrics on the default registry.
func New() *Metrics {
	m := &Metrics{
		requestTotal: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "http_request_total",
			Help: "Total number of HTTP requests.",
		}, []string{"method", "path", "status"}),
		requestDuration: promauto.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request latency in seconds.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "path"}),
		loginTotal: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "login_total",
			Help: "Login attempts by result (success|fail|ratelimited).",
		}, []string{"result"}),
		registerTotal: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "register_total",
			Help: "Registration attempts by result (success|exists|error).",
		}, []string{"result"}),
		dbErrorTotal: promauto.NewCounter(prometheus.CounterOpts{
			Name: "db_error_total",
			Help: "Total number of database errors.",
		}),
		mqPublishTotal: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "mq_publish_total",
			Help: "Message queue publish attempts by result.",
		}, []string{"result"}),
	}
	return m
}

// Login records a login outcome.
func (m *Metrics) Login(result string) { m.loginTotal.WithLabelValues(result).Inc() }

// Register records a registration outcome.
func (m *Metrics) Register(result string) { m.registerTotal.WithLabelValues(result).Inc() }

// DbError increments the DB error counter.
func (m *Metrics) DbError() { m.dbErrorTotal.Inc() }

// MqPublish records a publish outcome.
func (m *Metrics) MqPublish(ok bool) {
	if ok {
		m.mqPublishTotal.WithLabelValues("ok").Inc()
	} else {
		m.mqPublishTotal.WithLabelValues("error").Inc()
	}
}

type statusRecorder struct {
	http.ResponseWriter
	status int
}

func (r *statusRecorder) WriteHeader(code int) {
	r.status = code
	r.ResponseWriter.WriteHeader(code)
}

// Instrument wraps a handler, recording duration, method, path and status.
func (m *Metrics) Instrument(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rec := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rec, r)

		status := rec.status
		if status == 0 {
			status = http.StatusOK
		}
		m.requestTotal.WithLabelValues(r.Method, r.URL.Path, strconv.Itoa(status)).Inc()
		m.requestDuration.WithLabelValues(r.Method, r.URL.Path).Observe(time.Since(start).Seconds())
	})
}
