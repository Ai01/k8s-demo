// Package ratelimit implements a per-client-IP token bucket limiter with
// periodic cleanup of idle entries.
package ratelimit

import (
	"net"
	"net/http"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Result describes the outcome of a rate-limit check.
type Result struct {
	Allowed    bool
	Limit      int
	Remaining  int
	RetryAfter time.Duration
}

// IPLimiter maintains one token bucket per client IP address.
type IPLimiter struct {
	mu      sync.Mutex
	limit   rate.Limit
	burst   int
	buckets map[string]*bucketEntry
	stop    chan struct{}
	stopped bool
	cleanup time.Duration
}

type bucketEntry struct {
	limiter  *rate.Limiter
	lastSeen time.Time
}

// New creates an IPLimiter with the given per-IP QPS and burst. It starts a
// background goroutine that purges idle entries every cleanupInterval.
func New(qps float64, burst int, cleanupInterval time.Duration) *IPLimiter {
	l := &IPLimiter{
		limit:   rate.Limit(qps),
		burst:   burst,
		buckets: make(map[string]*bucketEntry),
		stop:    make(chan struct{}),
		cleanup: cleanupInterval,
	}
	go l.cleanupLoop()
	return l
}

// Allow reports whether a request from the given IP may proceed, consuming a
// token from that IP's bucket.
func (l *IPLimiter) Allow(ip string, now time.Time) Result {
	l.mu.Lock()
	entry, ok := l.buckets[ip]
	if !ok {
		entry = &bucketEntry{
			limiter: rate.NewLimiter(l.limit, l.burst),
		}
		l.buckets[ip] = entry
	}
	entry.lastSeen = now
	limiter := entry.limiter
	l.mu.Unlock()

	remaining := int(limiter.Tokens())
	allowed := limiter.Allow()
	if !allowed {
		remaining = 0
	}
	// Retry-After: a conservative estimate of when the next token arrives.
	retryAfter := time.Duration(float64(time.Second) / float64(l.limit))
	return Result{
		Allowed:    allowed,
		Limit:      l.burst,
		Remaining:  remaining,
		RetryAfter: retryAfter,
	}
}

// Stop terminates the background cleanup goroutine.
func (l *IPLimiter) Stop() {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.stopped {
		return
	}
	l.stopped = true
	close(l.stop)
}

func (l *IPLimiter) cleanupLoop() {
	ticker := time.NewTicker(l.cleanup)
	defer ticker.Stop()
	for {
		select {
		case <-ticker.C:
			l.cleanupIdle()
		case <-l.stop:
			return
		}
	}
}

// cleanupIdle removes buckets that have not seen a request for at least one
// cleanup interval.
func (l *IPLimiter) cleanupIdle() {
	l.mu.Lock()
	defer l.mu.Unlock()
	for ip, entry := range l.buckets {
		if time.Since(entry.lastSeen) >= l.cleanup {
			delete(l.buckets, ip)
		}
	}
}

// ClientIP extracts the client IP from the request, honoring
// X-Forwarded-For / X-Real-IP when present (typical behind an ingress).
func ClientIP(r *http.Request) string {
	if xff := r.Header.Get("X-Forwarded-For"); xff != "" {
		first := strings.TrimSpace(strings.Split(xff, ",")[0])
		if host := hostOnly(first); host != "" {
			return host
		}
	}
	if xr := r.Header.Get("X-Real-IP"); xr != "" {
		if host := hostOnly(xr); host != "" {
			return host
		}
	}
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	if err != nil {
		return r.RemoteAddr
	}
	return host
}

func hostOnly(addr string) string {
	if h, _, err := net.SplitHostPort(addr); err == nil {
		return h
	}
	return addr
}
