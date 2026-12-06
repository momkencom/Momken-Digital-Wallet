package httpserver

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"
)

type dependency interface{ Ping(context.Context) error }
type redisDependency struct{ client *redis.Client }

func (r redisDependency) Ping(ctx context.Context) error { return r.client.Ping(ctx).Err() }

type HealthHandler struct {
	database dependency
	redis    dependency
}

func NewHealthHandler(db *pgxpool.Pool, cache *redis.Client) http.Handler {
	return newHealthHandler(db, redisDependency{client: cache})
}
func newHealthHandler(db dependency, cache dependency) http.Handler {
	h := &HealthHandler{database: db, redis: cache}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health/live", h.live)
	mux.HandleFunc("GET /health/ready", h.ready)
	return mux
}
func (h *HealthHandler) live(w http.ResponseWriter, _ *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}
func (h *HealthHandler) ready(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	checks := map[string]string{}
	status := http.StatusOK
	for name, dep := range map[string]dependency{"database": h.database, "redis": h.redis} {
		if err := dep.Ping(ctx); err != nil {
			checks[name] = "unavailable"
			status = http.StatusServiceUnavailable
		} else {
			checks[name] = "ok"
		}
	}
	state := "ok"
	if status != http.StatusOK {
		state = "not_ready"
	}
	writeJSON(w, status, map[string]any{"status": state, "checks": checks})
}
func writeJSON(w http.ResponseWriter, status int, body any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(body)
}
