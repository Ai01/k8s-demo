// Package auth implements the auth-service business logic: register, login
// and current-user lookups, plus JWT issuance and validation.
package auth

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	"golang.org/x/time/rate"

	"github.com/k8s-demo/auth-service/internal/mq"
	"github.com/k8s-demo/auth-service/internal/store"
	"go.opentelemetry.io/otel/trace"
)

// Sentinel errors returned by the service layer.
var (
	ErrBadCredentials = errors.New("bad credentials")
	ErrRateLimited    = errors.New("rate limited")
	ErrUserExists     = store.ErrUserExists
	ErrInvalidToken   = errors.New("invalid token")
)

// Service orchestrates register/login/me business flows.
type Service struct {
	mysql          *store.MySQL
	redis          *store.Redis
	publisher      *mq.Publisher
	jwtSecret      string
	loginRateLimit int
	globalLimiter  *rate.Limiter
	log            *slog.Logger
}

// New creates the auth service.
func New(mysql *store.MySQL, redis *store.Redis, publisher *mq.Publisher,
	jwtSecret string, loginRateLimit int, globalQPS float64, logger *slog.Logger) *Service {
	return &Service{
		mysql:          mysql,
		redis:          redis,
		publisher:      publisher,
		jwtSecret:      jwtSecret,
		loginRateLimit: loginRateLimit,
		globalLimiter:  rate.NewLimiter(rate.Limit(globalQPS), int(globalQPS)),
		log:            logger,
	}
}

// Register validates credentials and creates a new user.
func (s *Service) Register(ctx context.Context, username, password string) (*store.User, error) {
	username = strings.TrimSpace(username)
	if err := validateCredentials(username, password); err != nil {
		return nil, err
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	if err != nil {
		return nil, fmt.Errorf("hash password: %w", err)
	}
	id, err := s.mysql.CreateUser(ctx, username, string(hash))
	if err != nil {
		return nil, err // wraps ErrUserExists or DB error
	}
	return &store.User{ID: id, Username: username, Roles: "user"}, nil
}

// LoginResult carries the data returned by a successful login.
type LoginResult struct {
	Token    string
	JTI      string
	Username string
	TraceID  string
}

// Login authenticates a user and issues a JWT. It also publishes a
// user.login event to RabbitMQ (non-blocking, best-effort).
func (s *Service) Login(ctx context.Context, ip, username, password string) (*LoginResult, error) {
	// Layer 1: global in-memory token bucket.
	if !s.globalLimiter.Allow() {
		return nil, ErrRateLimited
	}
	// Layer 2: Redis sliding window per ip+username.
	allowed, err := s.redis.AllowLogin(ctx, ip, username, s.loginRateLimit)
	if err != nil {
		s.log.Warn("redis rate limit check failed", "error", err)
		// Fail open on Redis errors to avoid locking out all users.
		allowed = true
	}
	if !allowed {
		return nil, ErrRateLimited
	}

	user, err := s.mysql.GetUserByUsername(ctx, username)
	if err != nil {
		return nil, err
	}
	if user == nil || bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) != nil {
		return nil, ErrBadCredentials
	}

	token, jti, err := IssueToken(s.jwtSecret, user)
	if err != nil {
		return nil, fmt.Errorf("issue token: %w", err)
	}
	// Persist the token so /user/me can verify it is still valid.
	if err := s.redis.StoreToken(ctx, jti, user.ID, time.Hour); err != nil {
		s.log.Warn("store token in redis failed", "error", err)
	}

	// Publish the login event asynchronously; a failure must not break login.
	go s.publishLoginEvent(ctx, username, ip)

	return &LoginResult{
		Token:    token,
		JTI:      jti,
		Username: user.Username,
		TraceID:  traceIDFromContext(ctx),
	}, nil
}

func (s *Service) publishLoginEvent(ctx context.Context, username, ip string) {
	traceID := traceIDFromContext(ctx)
	if err := s.publisher.PublishUserLogin(ctx, username, traceID, ip); err != nil {
		s.log.Warn("publish login event failed", "username", username, "error", err)
	}
}

// Me resolves the current user from a Bearer token (JWT + Redis check).
func (s *Service) Me(ctx context.Context, tokenStr string) (*store.User, error) {
	claims, err := ParseToken(s.jwtSecret, tokenStr)
	if err != nil {
		return nil, ErrInvalidToken
	}
	valid, err := s.redis.TokenExists(ctx, claims.RegisteredClaims.ID)
	if err != nil || !valid {
		if err != nil {
			s.log.Warn("redis token check failed", "error", err)
		}
		return nil, ErrInvalidToken
	}
	user, err := s.mysql.GetUserByID(ctx, claims.UserID)
	if err != nil {
		return nil, err
	}
	if user == nil {
		return nil, ErrInvalidToken
	}
	return user, nil
}

// PingMySQL verifies MySQL connectivity (used by /readyz).
func (s *Service) PingMySQL(ctx context.Context) error {
	if err := s.mysql.Ping(ctx); err != nil {
		s.log.Warn("mysql ping failed", "error", err)
		return err
	}
	return nil
}

// PingRedis verifies Redis connectivity (used by /readyz).
func (s *Service) PingRedis(ctx context.Context) error {
	if err := s.redis.Ping(ctx); err != nil {
		s.log.Warn("redis ping failed", "error", err)
		return err
	}
	return nil
}

func validateCredentials(username, password string) error {
	if len(username) < 3 || len(username) > 32 {
		return fmt.Errorf("username must be 3-32 characters")
	}
	for _, c := range username {
		if !(c == '_' || (c >= 'a' && c <= 'z') || (c >= 'A' && c <= 'Z') || (c >= '0' && c <= '9')) {
			return fmt.Errorf("username may only contain letters, digits and underscore")
		}
	}
	if len(password) < 6 {
		return fmt.Errorf("password must be at least 6 characters")
	}
	return nil
}

func traceIDFromContext(ctx context.Context) string {
	if sc := trace.SpanContextFromContext(ctx); sc.IsValid() {
		return sc.TraceID().String()
	}
	return ""
}

// newJTI returns a random 16-byte hex string used as the JWT id.
func newJTI() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
