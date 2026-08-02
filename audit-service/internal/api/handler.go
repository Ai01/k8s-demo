// Package api exposes the audit-service HTTP endpoints.
package api

import (
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"strconv"
	"time"

	"github.com/k8s-demo/audit-service/internal/middleware"
	"github.com/k8s-demo/audit-service/internal/mq"
	"github.com/k8s-demo/audit-service/internal/store"
)

// Handler serves the audit query API and health endpoints.
type Handler struct {
	store   *store.MySQL
	consume *mq.Consumer
	metrics *middleware.Metrics
	log     *slog.Logger
}

// New creates the API handler.
func New(st *store.MySQL, c *mq.Consumer, m *middleware.Metrics, l *slog.Logger) *Handler {
	return &Handler{store: st, consume: c, metrics: m, log: l}
}

// Routes returns the service mux.
func (h *Handler) Routes() *http.ServeMux {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/v1/audit/logs", h.logs)
	mux.HandleFunc("GET /healthz", h.healthz)
	mux.HandleFunc("GET /readyz", h.readyz)
	return mux
}

func (h *Handler) logs(w http.ResponseWriter, r *http.Request) {
	limit := 50
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			limit = n
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	logs, err := h.store.RecentLogs(ctx, limit)
	if err != nil {
		h.log.Error("query audit logs failed", "error", err)
		h.metrics.ApiError()
		writeJSON(w, http.StatusInternalServerError, map[string]string{
			"code":    "INTERNAL_ERROR",
			"message": "failed to load audit logs",
		})
		return
	}
	if logs == nil {
		logs = []store.AuditLog{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": logs})
}

func (h *Handler) healthz(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

func (h *Handler) readyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()

	deps := map[string]string{}
	if err := h.store.Ping(ctx); err != nil {
		deps["mysql"] = "unavailable"
	} else {
		deps["mysql"] = "ok"
	}
	if !h.consume.Healthy() {
		deps["rabbitmq"] = "unavailable"
	} else {
		deps["rabbitmq"] = "ok"
	}

	if deps["mysql"] == "ok" && deps["rabbitmq"] == "ok" {
		writeJSON(w, http.StatusOK, map[string]any{"status": "ok", "dependencies": deps})
		return
	}
	writeJSON(w, http.StatusServiceUnavailable, map[string]any{"status": "degraded", "dependencies": deps})
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
