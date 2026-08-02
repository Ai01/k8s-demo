// Package config loads auth-service configuration from environment variables
// with sensible defaults for local development and k8s demo deployments.
package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds all runtime configuration for the auth-service.
type Config struct {
	AppPort         string
	MySQLDSN        string
	RedisAddr       string
	RabbitMQURL     string
	ConsulAddr      string
	HostIP          string
	JWTSecret       string
	LoginRateLimit  int
	OTLPEndpoint    string
	LogLevel        string
	StartupTimeout  time.Duration
	GlobalRateLimit float64
	TokenTTL        time.Duration
}

// Load reads configuration from the environment, applying defaults.
func Load() *Config {
	return &Config{
		AppPort:         getEnv("APP_PORT", "8081"),
		MySQLDSN:        getEnv("MYSQL_DSN", "root:root@tcp(localhost:3306)/k8s_demo?parseTime=true&charset=utf8mb4"),
		RedisAddr:       getEnv("REDIS_ADDR", "localhost:6379"),
		RabbitMQURL:     getEnv("RABBITMQ_URL", "amqp://guest:guest@localhost:5672/"),
		ConsulAddr:      getEnv("CONSUL_ADDR", "localhost:8500"),
		HostIP:          os.Getenv("HOST_IP"),
		JWTSecret:       getEnv("JWT_SECRET", "change-me"),
		LoginRateLimit:  getEnvInt("LOGIN_RATE_LIMIT", 10),
		OTLPEndpoint:    getEnv("OTEL_EXPORTER_OTLP_ENDPOINT", "localhost:4317"),
		LogLevel:        getEnv("LOG_LEVEL", "info"),
		StartupTimeout:  2 * time.Minute,
		GlobalRateLimit: 50,
		TokenTTL:        time.Hour,
	}
}

func getEnv(key, def string) string {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		return v
	}
	return def
}

func getEnvInt(key string, def int) int {
	if v, ok := os.LookupEnv(key); ok && v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return n
		}
	}
	return def
}
