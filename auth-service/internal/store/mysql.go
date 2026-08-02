// Package store provides MySQL and Redis storage for the auth-service.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/go-sql-driver/mysql"
	"golang.org/x/crypto/bcrypt"
)

// ErrUserExists is returned when creating a user with a taken username.
var ErrUserExists = errors.New("username already exists")

// User is the persisted user record.
type User struct {
	ID           int64
	Username     string
	PasswordHash string
	Roles        string
}

// MySQL is the user storage backed by MySQL.
type MySQL struct {
	db  *sql.DB
	log *slog.Logger
}

// NewMySQL connects to MySQL with retry and applies the schema + demo seed.
func NewMySQL(ctx context.Context, dsn string, logger *slog.Logger) (*MySQL, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open mysql: %w", err)
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(time.Hour)

	// Retry the initial ping so we survive a slow MySQL startup.
	var pingErr error
	for attempt := 1; attempt <= 60; attempt++ {
		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		pingErr = db.PingContext(pingCtx)
		cancel()
		if pingErr == nil {
			break
		}
		logger.Warn("mysql not ready, retrying", "attempt", attempt, "error", pingErr)
		select {
		case <-ctx.Done():
			_ = db.Close()
			return nil, ctx.Err()
		case <-time.After(2 * time.Second):
		}
	}
	if pingErr != nil {
		_ = db.Close()
		return nil, fmt.Errorf("mysql unreachable: %w", pingErr)
	}

	m := &MySQL{db: db, log: logger}
	if err := m.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err := m.seedDemoUser(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return m, nil
}

func (m *MySQL) migrate(ctx context.Context) error {
	const ddl = `
CREATE TABLE IF NOT EXISTS users (
	id            BIGINT AUTO_INCREMENT PRIMARY KEY,
	username      VARCHAR(64)  NOT NULL UNIQUE,
	password_hash VARCHAR(255) NOT NULL,
	roles         VARCHAR(255) NOT NULL DEFAULT 'user',
	created_at    TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
	updated_at    TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP ON UPDATE CURRENT_TIMESTAMP
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;`
	if _, err := m.db.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("migrate users table: %w", err)
	}
	return nil
}

// seedDemoUser creates the demo account admin/admin123 when no users exist.
func (m *MySQL) seedDemoUser(ctx context.Context) error {
	var count int
	if err := m.db.QueryRowContext(ctx, "SELECT COUNT(*) FROM users").Scan(&count); err != nil {
		return fmt.Errorf("count users: %w", err)
	}
	if count > 0 {
		return nil
	}
	hash, err := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.DefaultCost)
	if err != nil {
		return fmt.Errorf("hash demo password: %w", err)
	}
	if _, err := m.db.ExecContext(ctx,
		"INSERT INTO users (username, password_hash, roles) VALUES (?, ?, 'user')",
		"admin", string(hash)); err != nil {
		return fmt.Errorf("seed demo user: %w", err)
	}
	m.log.Info("seeded demo user", "username", "admin")
	return nil
}

// CreateUser inserts a new user. Returns ErrUserExists on duplicate username.
func (m *MySQL) CreateUser(ctx context.Context, username, passwordHash string) (int64, error) {
	res, err := m.db.ExecContext(ctx,
		"INSERT INTO users (username, password_hash, roles) VALUES (?, ?, 'user')",
		username, passwordHash)
	if err != nil {
		if isDuplicate(err) {
			return 0, ErrUserExists
		}
		return 0, fmt.Errorf("insert user: %w", err)
	}
	return res.LastInsertId()
}

// GetUserByUsername loads a user by username.
func (m *MySQL) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	u := &User{}
	err := m.db.QueryRowContext(ctx,
		"SELECT id, username, password_hash, roles FROM users WHERE username = ?",
		username).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Roles)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query user: %w", err)
	}
	return u, nil
}

// GetUserByID loads a user by primary key.
func (m *MySQL) GetUserByID(ctx context.Context, id int64) (*User, error) {
	u := &User{}
	err := m.db.QueryRowContext(ctx,
		"SELECT id, username, password_hash, roles FROM users WHERE id = ?",
		id).Scan(&u.ID, &u.Username, &u.PasswordHash, &u.Roles)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("query user by id: %w", err)
	}
	return u, nil
}

// Close closes the underlying connection pool.
func (m *MySQL) Close() error { return m.db.Close() }

// Ping verifies the database is reachable.
func (m *MySQL) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return m.db.PingContext(ctx)
}

func isDuplicate(err error) bool {
	// MySQL error 1062 = duplicate entry.
	var mysqlErr *mysql.MySQLError
	if errors.As(err, &mysqlErr) {
		return mysqlErr.Number == 1062
	}
	return false
}
