// Package store provides MySQL storage for audit records.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"log/slog"
	"time"

	_ "github.com/go-sql-driver/mysql"
)

// AuditLog is one consumed login event persisted to MySQL.
type AuditLog struct {
	ID        int64     `json:"id"`
	Username  string    `json:"username"`
	Event     string    `json:"event"`
	TraceID   string    `json:"traceId"`
	SourceIP  string    `json:"sourceIp"`
	CreatedAt time.Time `json:"createdAt"`
}

// MySQL is the audit-log storage backed by MySQL.
type MySQL struct {
	db  *sql.DB
	log *slog.Logger
}

// NewMySQL connects to MySQL with retry and applies the schema.
func NewMySQL(ctx context.Context, dsn string, logger *slog.Logger) (*MySQL, error) {
	db, err := sql.Open("mysql", dsn)
	if err != nil {
		return nil, fmt.Errorf("open mysql: %w", err)
	}
	db.SetMaxOpenConns(20)
	db.SetMaxIdleConns(5)
	db.SetConnMaxLifetime(time.Hour)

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
	return m, nil
}

func (m *MySQL) migrate(ctx context.Context) error {
	const ddl = `
CREATE TABLE IF NOT EXISTS audit_logs (
	id         BIGINT AUTO_INCREMENT PRIMARY KEY,
	username   VARCHAR(64)  NOT NULL,
	event      VARCHAR(64)  NOT NULL,
	trace_id   VARCHAR(64)  NOT NULL DEFAULT '',
	source_ip  VARCHAR(64)  NOT NULL DEFAULT '',
	user_agent VARCHAR(255) NOT NULL DEFAULT '',
	created_at TIMESTAMP    NOT NULL DEFAULT CURRENT_TIMESTAMP,
	KEY idx_created_at (created_at)
) ENGINE=InnoDB DEFAULT CHARSET=utf8mb4;`
	if _, err := m.db.ExecContext(ctx, ddl); err != nil {
		return fmt.Errorf("migrate audit_logs table: %w", err)
	}
	return nil
}

// InsertLog persists one audit record.
func (m *MySQL) InsertLog(ctx context.Context, username, event, traceID, sourceIP string) error {
	_, err := m.db.ExecContext(ctx,
		"INSERT INTO audit_logs (username, event, trace_id, source_ip) VALUES (?, ?, ?, ?)",
		username, event, traceID, sourceIP)
	if err != nil {
		return fmt.Errorf("insert audit log: %w", err)
	}
	return nil
}

// RecentLogs returns the latest audit records, newest first.
func (m *MySQL) RecentLogs(ctx context.Context, limit int) ([]AuditLog, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	rows, err := m.db.QueryContext(ctx,
		"SELECT id, username, event, trace_id, source_ip, created_at FROM audit_logs ORDER BY id DESC LIMIT ?",
		limit)
	if err != nil {
		return nil, fmt.Errorf("query audit logs: %w", err)
	}
	defer rows.Close()

	logs := make([]AuditLog, 0, limit)
	for rows.Next() {
		var l AuditLog
		if err := rows.Scan(&l.ID, &l.Username, &l.Event, &l.TraceID, &l.SourceIP, &l.CreatedAt); err != nil {
			return nil, fmt.Errorf("scan audit log: %w", err)
		}
		logs = append(logs, l)
	}
	return logs, rows.Err()
}

// Ping verifies the database is reachable.
func (m *MySQL) Ping(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Second)
	defer cancel()
	return m.db.PingContext(ctx)
}

// Close closes the connection pool.
func (m *MySQL) Close() error { return m.db.Close() }
