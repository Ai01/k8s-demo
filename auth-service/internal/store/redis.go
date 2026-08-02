package store

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/redis/go-redis/v9"
)

// Redis wraps the Redis client used for login rate limiting and token store.
type Redis struct {
	client *redis.Client
	log    *slog.Logger
}

// NewRedis connects to Redis with retry.
func NewRedis(ctx context.Context, addr string, logger *slog.Logger) (*Redis, error) {
	client := redis.NewClient(&redis.Options{Addr: addr})
	rd := &Redis{client: client, log: logger}

	var pingErr error
	for attempt := 1; attempt <= 60; attempt++ {
		pingCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
		pingErr = client.Ping(pingCtx).Err()
		cancel()
		if pingErr == nil {
			return rd, nil
		}
		logger.Warn("redis not ready, retrying", "attempt", attempt, "error", pingErr)
		select {
		case <-ctx.Done():
			_ = client.Close()
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	_ = client.Close()
	return nil, fmt.Errorf("redis unreachable: %w", pingErr)
}

// AllowLogin implements a Redis sliding-window rate limit per ip+username.
// It returns false when the counter exceeds limit within the 60s window.
func (r *Redis) AllowLogin(ctx context.Context, ip, username string, limit int) (bool, error) {
	key := fmt.Sprintf("rl:login:%s:%s", ip, username)
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()

	pipe := r.client.TxPipeline()
	incr := pipe.Incr(ctx, key)
	pipe.Expire(ctx, key, 60*time.Second)
	if _, err := pipe.Exec(ctx); err != nil {
		return false, fmt.Errorf("redis rate limit: %w", err)
	}
	count := incr.Val()
	return count <= int64(limit), nil
}

// StoreToken keeps a token jti alive until its TTL (enables revocation checks).
func (r *Redis) StoreToken(ctx context.Context, jti string, userID int64, ttl time.Duration) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return r.client.Set(ctx, "auth:token:"+jti, userID, ttl).Err()
}

// TokenExists reports whether a token jti is still valid in Redis.
func (r *Redis) TokenExists(ctx context.Context, jti string) (bool, error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	n, err := r.client.Exists(ctx, "auth:token:"+jti).Result()
	if err != nil {
		return false, fmt.Errorf("redis token check: %w", err)
	}
	return n > 0, nil
}

// Ping verifies the Redis connection.
func (r *Redis) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return r.client.Ping(ctx).Err()
}

// Close closes the Redis connection.
func (r *Redis) Close() error { return r.client.Close() }
