// Package mq publishes user events to RabbitMQ (topic exchange user.events).
package mq

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel/trace"
)

const (
	exchangeName = "user.events"
	exchangeType = "topic"
)

// Publisher owns the AMQP connection and channel.
type Publisher struct {
	conn *amqp.Connection
	ch   *amqp.Channel
	url  string
	log  *slog.Logger
	mu   sync.Mutex
}

// NewPublisher connects to RabbitMQ with retry and declares the exchange.
func NewPublisher(ctx context.Context, url string, logger *slog.Logger) (*Publisher, error) {
	p := &Publisher{url: url, log: logger}

	var connErr error
	for attempt := 1; attempt <= 60; attempt++ {
		conn, err := amqp.DialConfig(url, amqp.Config{Heartbeat: 10 * time.Second})
		if err == nil {
			p.conn = conn
			connErr = nil
			break
		}
		connErr = err
		logger.Warn("rabbitmq not ready, retrying", "attempt", attempt, "error", err)
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if connErr != nil {
		return nil, fmt.Errorf("rabbitmq unreachable: %w", connErr)
	}

	ch, err := p.conn.Channel()
	if err != nil {
		_ = p.conn.Close()
		return nil, fmt.Errorf("open channel: %w", err)
	}
	p.ch = ch

	if err := p.declareExchange(); err != nil {
		_ = ch.Close()
		_ = p.conn.Close()
		return nil, fmt.Errorf("declare exchange: %w", err)
	}
	return p, nil
}

func (p *Publisher) declareExchange() error {
	return p.ch.ExchangeDeclare(exchangeName, exchangeType, true, false, false, false, nil)
}

// UserLoginEvent is the payload published on the user.login routing key.
type UserLoginEvent struct {
	Username  string `json:"username"`
	Event     string `json:"event"`
	TraceID   string `json:"trace_id"`
	SourceIP  string `json:"source_ip"`
	Timestamp string `json:"timestamp"`
}

// PublishUserLogin publishes a login event with W3C traceparent propagation.
func (p *Publisher) PublishUserLogin(ctx context.Context, username, traceID, sourceIP string) error {
	body, err := json.Marshal(UserLoginEvent{
		Username:  username,
		Event:     "user.login",
		TraceID:   traceID,
		SourceIP:  sourceIP,
		Timestamp: time.Now().UTC().Format(time.RFC3339),
	})
	if err != nil {
		return fmt.Errorf("marshal event: %w", err)
	}

	headers := map[string]interface{}{}
	if tp := traceparent(ctx); tp != "" {
		headers["traceparent"] = tp
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	return p.ch.PublishWithContext(ctx, exchangeName, "user.login", false, false,
		amqp.Publishing{
			ContentType:  "application/json",
			Headers:      headers,
			Body:         body,
			DeliveryMode: amqp.Persistent,
			Timestamp:    time.Now(),
		})
}

// Close tears down the channel and connection.
func (p *Publisher) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.ch != nil {
		_ = p.ch.Close()
	}
	if p.conn != nil {
		_ = p.conn.Close()
	}
}

func traceparent(ctx context.Context) string {
	sc := trace.SpanContextFromContext(ctx)
	if !sc.IsValid() {
		return ""
	}
	return fmt.Sprintf("00-%s-%s-%02x", sc.TraceID(), sc.SpanID(), sc.TraceFlags())
}
