// Package breaker implements a sliding-window circuit breaker per upstream
// service with half-open probe behaviour.
package breaker

import (
	"sync"
	"time"
)

// State of a circuit.
type State int

// Circuit states (also used as the metric gauge values).
const (
	StateClosed   State = iota // 0
	StateHalfOpen              // 1
	StateOpen                  // 2
)

// String returns a human-readable state name.
func (s State) String() string {
	switch s {
	case StateClosed:
		return "closed"
	case StateHalfOpen:
		return "half_open"
	case StateOpen:
		return "open"
	default:
		return "unknown"
	}
}

// Config tunes circuit breaker behaviour.
type Config struct {
	// WindowSize is the number of most recent requests used to compute the
	// error rate.
	WindowSize int
	// ErrorThreshold is the error rate (0..1) that trips the breaker.
	ErrorThreshold float64
	// MinSamples is the minimum number of window samples before the breaker
	// will consider tripping.
	MinSamples int
	// OpenTimeout is how long the circuit stays OPEN before HALF-OPEN.
	OpenTimeout time.Duration
}

// DefaultConfig returns the spec defaults: 100-request window, 50% error
// threshold, >=10 samples, 10s open cooldown.
func DefaultConfig() Config {
	return Config{
		WindowSize:     100,
		ErrorThreshold: 0.5,
		MinSamples:     10,
		OpenTimeout:    10 * time.Second,
	}
}

// Breaker tracks a single upstream service's circuit.
type Breaker struct {
	cfg Config

	mu     sync.Mutex
	state  State
	window []bool // true = failure
	// openedAt is when the circuit transitioned to OPEN.
	openedAt time.Time
	// probeInFlight is set while a HALF-OPEN probe request is being allowed.
	probeInFlight bool
}

// New creates a closed breaker.
func New(cfg Config) *Breaker {
	if cfg.WindowSize <= 0 {
		cfg.WindowSize = 100
	}
	if cfg.ErrorThreshold <= 0 || cfg.ErrorThreshold > 1 {
		cfg.ErrorThreshold = 0.5
	}
	if cfg.MinSamples <= 0 {
		cfg.MinSamples = 10
	}
	if cfg.OpenTimeout <= 0 {
		cfg.OpenTimeout = 10 * time.Second
	}
	return &Breaker{
		cfg:    cfg,
		state:  StateClosed,
		window: make([]bool, 0, cfg.WindowSize),
	}
}

// State returns the current circuit state.
func (b *Breaker) State() State {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.maybeTransition()
	return b.state
}

// Allow decides whether a request may proceed, updating internal state as
// needed (e.g. opening after cooldown, allowing a half-open probe).
func (b *Breaker) Allow(now time.Time) bool {
	b.mu.Lock()
	defer b.mu.Unlock()

	b.maybeTransition()

	switch b.state {
	case StateClosed:
		return true
	case StateOpen:
		return false
	case StateHalfOpen:
		if !b.probeInFlight {
			b.probeInFlight = true
			return true
		}
		return false
	default:
		return false
	}
}

// Record reports the outcome of a request allowed through Allow().
func (b *Breaker) Record(success bool, now time.Time) {
	b.mu.Lock()
	defer b.mu.Unlock()

	switch b.state {
	case StateHalfOpen:
		// The single probe has completed.
		b.probeInFlight = false
		if success {
			b.resetLocked()
		} else {
			b.openLocked(now)
		}
		return
	case StateClosed:
		b.push(success)
		if b.shouldOpen(now) {
			b.openLocked(now)
		}
	case StateOpen:
		// Requests rejected while OPEN are not recorded in the window.
		return
	}
}

// maybeTransition moves OPEN -> HALF-OPEN after the cooldown has elapsed.
func (b *Breaker) maybeTransition() {
	if b.state == StateOpen && time.Since(b.openedAt) >= b.cfg.OpenTimeout {
		b.state = StateHalfOpen
		b.probeInFlight = false
	}
}

func (b *Breaker) push(success bool) {
	b.window = append(b.window, !success)
	if len(b.window) > b.cfg.WindowSize {
		b.window = b.window[len(b.window)-b.cfg.WindowSize:]
	}
}

func (b *Breaker) shouldOpen(now time.Time) bool {
	n := len(b.window)
	if n < b.cfg.MinSamples {
		return false
	}
	failures := 0
	for _, f := range b.window {
		if f {
			failures++
		}
	}
	return float64(failures)/float64(n) > b.cfg.ErrorThreshold
}

func (b *Breaker) openLocked(now time.Time) {
	b.state = StateOpen
	b.openedAt = now
	b.probeInFlight = false
}

func (b *Breaker) resetLocked() {
	b.state = StateClosed
	b.openedAt = time.Time{}
	b.probeInFlight = false
	b.window = b.window[:0]
}
