// Package discovery resolves upstream service addresses through the
// Consul HTTP API with an in-memory cache and direct-address fallback.
package discovery

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// Service names known to the gateway.
const (
	AuthService  = "auth-service"
	AuditService = "audit-service"
)

// Client resolves a named service to a single target address (host:port),
// rotating round-robin across healthy instances. When Consul is unreachable
// or returns no healthy instances it falls back to a direct address.
type Client struct {
	consulAddr string
	direct     map[string]string
	cacheTTL   time.Duration
	http       *http.Client
	logger     *slog.Logger

	mu      sync.Mutex
	cache   map[string]cachedInstances
	rrIndex map[string]uint64

	// unhealthy records whether the last Consul lookup failed or came up
	// empty; it is exposed for the /readyz probe.
	unhealthy *atomic.Bool
}

type cachedInstances struct {
	targets   []string
	expiresAt time.Time
}

// consulHealthEntry is a subset of the Consul health endpoint response.
type consulHealthEntry struct {
	Service struct {
		Address string `json:"Address"`
		Port    int    `json:"Port"`
	} `json:"Service"`
}

// NewClient creates a discovery client. direct maps service names to
// fallback host:port addresses. consulUnreachable is set (via the returned
// atomic.Bool) whenever the most recent resolution fell back, so /readyz can
// report degraded status.
func NewClient(consulAddr string, direct map[string]string, cacheTTL time.Duration, logger *slog.Logger) (*Client, *atomic.Bool) {
	consulUnreachable := &atomic.Bool{}
	return &Client{
		consulAddr: consulAddr,
		direct:     direct,
		cacheTTL:   cacheTTL,
		http: &http.Client{
			Timeout: 3 * time.Second,
		},
		logger:    logger,
		cache:     make(map[string]cachedInstances),
		rrIndex:   make(map[string]uint64),
		unhealthy: consulUnreachable,
	}, consulUnreachable
}

// Target returns the next target address for the named service.
func (c *Client) Target(ctx context.Context, service string) (string, error) {
	targets, fromConsul, err := c.targets(ctx, service)
	if err != nil {
		return "", err
	}
	if len(targets) == 0 {
		return "", fmt.Errorf("discovery: no healthy instances for %s", service)
	}

	c.mu.Lock()
	idx := c.rrIndex[service]
	c.rrIndex[service] = idx + 1
	c.mu.Unlock()

	target := targets[idx%uint64(len(targets))]
	if !fromConsul {
		c.logger.Warn("service discovery fallback in use",
			"service", service, "target", target)
	}
	return target, nil
}

// HealthyTargets returns the current target list for a service, using the
// cache when fresh. It is used by /readyz to report dependency status.
func (c *Client) HealthyTargets(ctx context.Context, service string) ([]string, error) {
	targets, _, err := c.targets(ctx, service)
	return targets, err
}

// targets resolves the instance list, consulting the cache first. The bool
// return reports whether the result came from Consul (false = fallback).
func (c *Client) targets(ctx context.Context, service string) ([]string, bool, error) {
	c.mu.Lock()
	if c.cache[service].expiresAt.After(time.Now()) {
		targets := c.cache[service].targets
		c.mu.Unlock()
		return targets, true, nil
	}
	c.mu.Unlock()

	targets, err := c.fetchFromConsul(ctx, service)
	if err != nil {
		c.unhealthy.Store(true)
		c.logger.Warn("consul unreachable, using direct address",
			"service", service, "error", err)
		if direct, ok := c.direct[service]; ok && direct != "" {
			c.store(service, []string{direct})
			return []string{direct}, false, nil
		}
		return nil, false, err
	}

	if len(targets) == 0 {
		c.unhealthy.Store(true)
		c.logger.Warn("consul returned no healthy instances, using direct address",
			"service", service)
		if direct, ok := c.direct[service]; ok && direct != "" {
			c.store(service, []string{direct})
			return []string{direct}, false, nil
		}
		return nil, false, fmt.Errorf("discovery: no healthy instances for %s", service)
	}

	c.unhealthy.Store(false)
	c.store(service, targets)
	return targets, true, nil
}

func (c *Client) store(service string, targets []string) {
	c.mu.Lock()
	c.cache[service] = cachedInstances{
		targets:   targets,
		expiresAt: time.Now().Add(c.cacheTTL),
	}
	c.mu.Unlock()
}

func (c *Client) fetchFromConsul(ctx context.Context, service string) ([]string, error) {
	url := fmt.Sprintf("http://%s/v1/health/service/%s?passing=true", c.consulAddr, service)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := c.http.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, fmt.Errorf("consul health API returned status %d", resp.StatusCode)
	}

	var entries []consulHealthEntry
	if err := json.NewDecoder(resp.Body).Decode(&entries); err != nil {
		return nil, fmt.Errorf("decode consul response: %w", err)
	}

	targets := make([]string, 0, len(entries))
	for _, e := range entries {
		addr := e.Service.Address
		if addr == "" {
			addr = service
		}
		targets = append(targets, fmt.Sprintf("%s:%d", addr, e.Service.Port))
	}
	return targets, nil
}
