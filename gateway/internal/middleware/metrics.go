// Package middleware provides HTTP middleware for metrics collection.
package middleware

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/promauto"
)

// Metrics holds the prometheus collectors used across the gateway.
type Metrics struct {
	requestTotal    *prometheus.CounterVec
	requestDuration *prometheus.HistogramVec
	rateRejected    prometheus.Counter
	breakerState    *prometheus.GaugeVec
	upstreamFailure *prometheus.CounterVec
}

// New registers the gateway metrics on the default registry and returns a
// handle to them.
func New() *Metrics {
	m := &Metrics{
		requestTotal: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "http_request_total",
			Help: "Total number of HTTP requests processed by the gateway.",
		}, []string{"method", "path", "status"}),
		requestDuration: promauto.NewHistogramVec(prometheus.HistogramOpts{
			Name:    "http_request_duration_seconds",
			Help:    "HTTP request latency in seconds.",
			Buckets: prometheus.DefBuckets,
		}, []string{"method", "path"}),
		rateRejected: promauto.NewCounter(prometheus.CounterOpts{
			Name: "rate_limit_rejected_total",
			Help: "Total number of requests rejected by the rate limiter.",
		}),
		breakerState: promauto.NewGaugeVec(prometheus.GaugeOpts{
			Name: "circuit_breaker_state",
			Help: "Circuit breaker state per upstream: 0=closed, 1=half-open, 2=open.",
		}, []string{"upstream"}),
		upstreamFailure: promauto.NewCounterVec(prometheus.CounterOpts{
			Name: "upstream_failure_total",
			Help: "Total number of upstream failures (5xx or network errors) per upstream.",
		}, []string{"upstream"}),
	}
	return m
}

// BreakerState returns the gauge vec for circuit breaker states.
func (m *Metrics) BreakerState() *prometheus.GaugeVec { return m.breakerState }

// RateRejected increments the rate-limit rejection counter.
func (m *Metrics) RateRejected() { m.rateRejected.Inc() }

// SetBreakerState records the current circuit breaker state for an upstream.
func (m *Metrics) SetBreakerState(upstream string, state int) {
	m.breakerState.WithLabelValues(upstream).Set(float64(state))
}

// UpstreamFailure increments the upstream failure counter.
func (m *Metrics) UpstreamFailure(upstream string) { m.upstreamFailure.WithLabelValues(upstream).Inc() }

// statusRecorder captures the response status code.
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
