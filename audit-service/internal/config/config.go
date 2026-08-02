// Package config loads audit-service configuration from environment variables
// with sensible defaults.
package config

import (
	"os"
	"strconv"
	"time"
)

// Config holds all runtime configuration for the audit-service.
type Config struct {
	AppPort        string
	MySQLDSN       string
	RabbitMQURL    string
	ConsulAddr     string
	HostIP         string
	OTLPEndpoint   string
	LogLevel       string
	StartupTimeout time.Duration
}

// Load reads configuration from the environment, applying defaults.
func Load() *Config {
	return &Config{
		AppPort:        getEnv("APP_PORT", "8082"),
		MySQLDSN:       getEnv("MYSQL_DSN", "root:root@tcp(localhost:3306)/k8s_demo?parseTime=true&charset=utf8mb4"),
		RabbitMQURL:    getEnv("RABBITMQ_URL", "amqp://guest:guest@localhost:5672/"),
		ConsulAddr:     getEnv("CONSUL_ADDR", "localhost:8500"),
		HostIP:         os.Getenv("HOST_IP"),
		OTLPEndpoint:   getEnv("OTEL_EXPORTER_OTLP_ENDPOINT", "localhost:4317"),
		LogLevel:       getEnv("LOG_LEVEL", "info"),
		StartupTimeout: 2 * time.Minute,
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
