// Package mq consumes user events from RabbitMQ with automatic reconnection
// and W3C traceparent propagation into the processing context.
package mq

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"time"

	amqp "github.com/rabbitmq/amqp091-go"
	"go.opentelemetry.io/otel/trace"
)

const (
	exchangeName = "user.events"
	exchangeType = "topic"
	queueName    = "audit.user.login"
	routingKey   = "user.login"
)

// ErrParse indicates a message body that cannot be decoded (nack, no requeue).
var ErrParse = errors.New("message parse error")

// ErrPersist indicates a transient persistence failure (nack with requeue).
var ErrPersist = errors.New("persistence error")

// Handler processes a single message. ctx already carries the remote parent
// span context when a W3C traceparent header was present.
type Handler func(ctx context.Context, body []byte, headers amqp.Table) error

// Consumer owns the RabbitMQ connection and the consume loop.
type Consumer struct {
	url  string
	log  *slog.Logger
	conn *amqp.Connection
	ch   *amqp.Channel

	mu     sync.Mutex
	stopCh chan struct{}
	wg     sync.WaitGroup
}

// New connects to RabbitMQ with retry.
func New(ctx context.Context, url string, logger *slog.Logger) (*Consumer, error) {
	c := &Consumer{url: url, log: logger, stopCh: make(chan struct{})}
	if err := c.connect(ctx); err != nil {
		return nil, err
	}
	return c, nil
}

func (c *Consumer) connect(ctx context.Context) error {
	var lastErr error
	for attempt := 1; attempt <= 60; attempt++ {
		conn, err := amqp.DialConfig(c.url, amqp.Config{Heartbeat: 10 * time.Second})
		if err == nil {
			c.mu.Lock()
			c.conn = conn
			c.mu.Unlock()
			return nil
		}
		lastErr = err
		c.log.Warn("rabbitmq not ready, retrying", "attempt", attempt, "error", err)
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	return fmt.Errorf("rabbitmq unreachable: %w", lastErr)
}

// Run blocks consuming messages until ctx is cancelled or a fatal error
// occurs; channel failures trigger a full reconnect cycle.
func (c *Consumer) Run(ctx context.Context, handler Handler) {
	c.wg.Add(1)
	defer c.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case <-c.stopCh:
			return
		default:
		}
		if err := c.consumeOnce(ctx, handler); err != nil {
			c.log.Warn("consume loop interrupted, reconnecting", "error", err)
		}
		select {
		case <-ctx.Done():
			return
		case <-c.stopCh:
			return
		case <-time.After(2 * time.Second):
		}
	}
}

// consumeOnce connects, declares topology and consumes until the channel dies.
func (c *Consumer) consumeOnce(ctx context.Context, handler Handler) error {
	ch, err := c.openChannel()
	if err != nil {
		return err
	}
	if err := c.declare(ch); err != nil {
		_ = ch.Close()
		return err
	}
	if err := ch.Qos(1, 0, false); err != nil {
		_ = ch.Close()
		return fmt.Errorf("qos: %w", err)
	}

	deliveries, err := ch.Consume(queueName, "audit-consumer", false, false, false, false, nil)
	if err != nil {
		_ = ch.Close()
		return fmt.Errorf("consume: %w", err)
	}
	c.log.Info("consuming user.login events", "queue", queueName)

	closed := make(chan *amqp.Error, 1)
	notify := ch.NotifyClose(closed)

	for {
		select {
		case <-ctx.Done():
			_ = ch.Close()
			return ctx.Err()
		case err, ok := <-notify:
			if !ok {
				return errors.New("channel closed")
			}
			return fmt.Errorf("channel closed: %w", err)
		case d, ok := <-deliveries:
			if !ok {
				return errors.New("deliveries channel closed")
			}
			c.process(ctx, ch, d, handler)
		}
	}
}

func (c *Consumer) process(ctx context.Context, ch *amqp.Channel, d amqp.Delivery, handler Handler) {
	procCtx := remoteContext(ctx, d.Headers)
	err := handler(procCtx, d.Body, d.Headers)
	switch {
	case err == nil:
		_ = d.Ack(false)
	case errors.Is(err, ErrParse):
		// Poison message: drop it.
		_ = d.Nack(false, false)
		c.log.Warn("dropping poison message", "error", err)
	case errors.Is(err, ErrPersist):
		// Transient persistence error: requeue then force a reconnect to
		// avoid a hot loop on the same channel.
		_ = d.Nack(false, true)
		_ = ch.Close()
		c.log.Warn("requeued message after persistence error", "error", err)
	default:
		_ = d.Nack(false, false)
		c.log.Error("unhandled message error", "error", err)
	}
}

// Healthy reports whether the AMQP connection and channel are usable.
func (c *Consumer) Healthy() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.conn == nil || c.conn.IsClosed() {
		return false
	}
	if c.ch == nil || c.ch.IsClosed() {
		return false
	}
	return true
}

// Close stops the consume loop and closes the connection.
func (c *Consumer) Close() {
	select {
	case <-c.stopCh:
	default:
		close(c.stopCh)
	}
	c.wg.Wait()
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.ch != nil {
		_ = c.ch.Close()
	}
	if c.conn != nil {
		_ = c.conn.Close()
	}
}

func (c *Consumer) openChannel() (*amqp.Channel, error) {
	if err := c.connect(context.Background()); err != nil {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	ch, err := c.conn.Channel()
	if err != nil {
		return nil, fmt.Errorf("open channel: %w", err)
	}
	c.ch = ch
	return ch, nil
}

func (c *Consumer) declare(ch *amqp.Channel) error {
	if err := ch.ExchangeDeclare(exchangeName, exchangeType, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare exchange: %w", err)
	}
	if _, err := ch.QueueDeclare(queueName, true, false, false, false, nil); err != nil {
		return fmt.Errorf("declare queue: %w", err)
	}
	if err := ch.QueueBind(queueName, routingKey, exchangeName, false, nil); err != nil {
		return fmt.Errorf("bind queue: %w", err)
	}
	return nil
}

// remoteContext rebuilds a remote parent span context from the W3C
// traceparent header attached by the auth-service publisher.
func remoteContext(ctx context.Context, headers amqp.Table) context.Context {
	v, ok := headers["traceparent"]
	if !ok {
		return ctx
	}
	s, ok := v.(string)
	if !ok || s == "" {
		return ctx
	}
	parts := strings.Split(s, "-")
	if len(parts) != 4 || parts[0] != "00" {
		return ctx
	}
	traceIDBytes, err := hex.DecodeString(parts[1])
	if err != nil || len(traceIDBytes) != 16 {
		return ctx
	}
	spanIDBytes, err := hex.DecodeString(parts[2])
	if err != nil || len(spanIDBytes) != 8 {
		return ctx
	}
	flags, err := strconv.ParseUint(parts[3], 16, 8)
	if err != nil {
		return ctx
	}
	sc := trace.NewSpanContext(trace.SpanContextConfig{
		TraceID:    trace.TraceID(traceIDBytes),
		SpanID:     trace.SpanID(spanIDBytes),
		TraceFlags: trace.TraceFlags(flags),
		Remote:     true,
	})
	if !sc.IsValid() {
		return ctx
	}
	return trace.ContextWithRemoteSpanContext(ctx, sc)
}
