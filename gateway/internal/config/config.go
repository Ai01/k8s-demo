// Package config loads gateway configuration from environment variables
// with sensible defaults for local development and k8s demo deployments.
package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds all runtime configuration for the gateway.
type Config struct {
	// AppPort is the HTTP listen port for the gateway.
	AppPort string
	// ConsulAddr is the address of the Consul HTTP API (host:port).
	ConsulAddr string
	// AuthServiceDirectAddr is the fallback address for auth-service.
	AuthServiceDirectAddr string
	// AuditServiceDirectAddr is the fallback address for audit-service.
	AuditServiceDirectAddr string
	// RateLimitQPS is the per-IP token bucket rate.
	RateLimitQPS float64
	// JWTSecret is the HS256 secret used to verify gateway-side JWTs.
	JWTSecret string
	// OTLPEndpoint is the OTLP gRPC collector endpoint (host:port).
	OTLPEndpoint string
	// LogLevel is one of debug, info, warn, error.
	LogLevel string
	// DiscoveryCacheTTL is how long discovered instance lists are cached.
	DiscoveryCacheTTL time.Duration
	// RateLimitCleanupInterval is how often idle limiter entries are purged.
	RateLimitCleanupInterval time.Duration
}

// Load reads configuration from the environment, applying defaults.
func Load() *Config {
	return &Config{
		AppPort:                 getEnv("APP_PORT", "8080"),
		ConsulAddr:              getEnv("CONSUL_ADDR", "localhost:8500"),
		AuthServiceDirectAddr:   getEnv("AUTH_SERVICE_DIRECT_ADDR", "auth-service:8081"),
		AuditServiceDirectAddr:  getEnv("AUDIT_SERVICE_DIRECT_ADDR", "audit-service:8082"),
		RateLimitQPS:            getEnvFloat("RATE_LIMIT_QPS", 100),
		JWTSecret:               getEnv("JWT_SECRET", "change-me"),
		OTLPEndpoint:            getEnv("OTEL_EXPORTER_OTLP_ENDPOINT", "localhost:4317"),
		LogLevel:                getEnv("LOG_LEVEL", "info"),
		DiscoveryCacheTTL:       10 * time.Second,
		RateLimitCleanupInterval: 5 * time.Minute,
	}
}

func getEnv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getEnvFloat(key string, def float64) float64 {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			return f
		}
	}
	return def
}
