// Package middleware provides Prometheus metrics for the audit-service.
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
	consumed      prometheus.Counter
	consumeErrors *prometheus.CounterVec
	consumeDur    prometheus.Histogram
	insertTotal   *prometheus.CounterVec
	apiErrorTotal prometheus.Counter
	requestTotal  *prometheus.CounterVec
	requestDur    *prometheus.HistogramVec
}

// New registers the metrics on the default registry.
func New() *Metrics {
	m := &Metrics{
		consumed: promauto.NewCounter(prometheus.CounterOpts{
			Name: "mq_consumed_total",
			Help: "Total number of successfully processed messages.",
		}),
		consumeErrors: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "mq_consume_error_total",
			Help: "Message consumption errors by type.",
		}, []string{"type"}),
		consumeDur: promauto.NewHistogram(prometheus.HistogramOpts{
			Name:    "consume_duration_seconds",
			Help:    "Message processing duration in seconds.",
			Buckets: prometheus.DefBuckets,
		}),
		insertTotal: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "audit_insert_total",
			Help: "Audit log insert attempts by result.",
		}, []string{"result"}),
		apiErrorTotal: promauto.NewCounter(prometheus.CounterOpts{
			Name: "api_error_total",
			Help: "Total number of API errors.",
		}),
		requestTotal: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "http_request_total",
			Help: "Total number of HTTP requests.",
		}, []string{"method", "path", "status"}),
		requestDur: promauto.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request latency in seconds.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "path"}),
	}
	return m
}

// Consumed records a successfully processed message.
func (m *Metrics) Consumed() { m.consumed.Inc() }

// ConsumeError records a consumption error of the given type.
func (m *Metrics) ConsumeError(typ string) { m.consumeErrors.WithLabelValues(typ).Inc() }

// ObserveConsume records processing duration.
func (m *Metrics) ObserveConsume(seconds float64) { m.consumeDur.Observe(seconds) }

// Insert records an audit insert outcome.
func (m *Metrics) Insert(result string) { m.insertTotal.WithLabelValues(result).Inc() }

// ApiError records an API error.
func (m *Metrics) ApiError() { m.apiErrorTotal.Inc() }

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
		m.requestTotal.WithLabelValues(r.Method, r.URL.Path, strconv.Itoa(rec.status)).Inc()
		m.requestDur.WithLabelValues(r.Method, r.URL.Path).Observe(time.Since(start).Seconds())
	})
}
