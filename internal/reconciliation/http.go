package reconciliation

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

type Handler struct {
	auth            *auth.Service
	preview         *PreviewService
	runs            *RunService
	scheduleHistory interface {
		List(context.Context, int) ([]ScheduleRun, error)
	}
}

func NewHandler(a *auth.Service, p *PreviewService) http.Handler {
	return NewHandlerWithRuns(a, p, nil)
}
func NewHandlerWithRuns(a *auth.Service, p *PreviewService, runs *RunService) http.Handler {
	return NewHandlerWithSchedule(a, p, runs, nil)
}
func NewHandlerWithSchedule(a *auth.Service, p *PreviewService, runs *RunService, scheduleHistory interface {
	List(context.Context, int) ([]ScheduleRun, error)
}) http.Handler {
	h := &Handler{auth: a, preview: p, runs: runs, scheduleHistory: scheduleHistory}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/reconciliation/preview", h.get)
	mux.HandleFunc("POST /v1/admin/reconciliation/runs", h.createRun)
	mux.HandleFunc("GET /v1/admin/reconciliation/runs", h.listRuns)
	mux.HandleFunc("GET /v1/admin/reconciliation/reports/daily", h.dailyReport)
	mux.HandleFunc("GET /v1/admin/reconciliation/reports/compare", h.compareRuns)
	mux.HandleFunc("GET /v1/admin/reconciliation/schedule/runs", h.listScheduleRuns)
	return mux
}
func (h *Handler) admin(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if h.auth == nil || len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		http.Error(w, `{"error":"authentication required"}`, http.StatusUnauthorized)
		return auth.User{}, false
	}
	u, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		http.Error(w, `{"error":"authentication required"}`, http.StatusUnauthorized)
		return auth.User{}, false
	}
	if u.Role != "admin" {
		http.Error(w, `{"error":"administrator role required"}`, http.StatusForbidden)
		return auth.User{}, false
	}
	return u, true
}
func (h *Handler) createRun(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r)
	if !ok {
		return
	}
	if h.runs == nil {
		http.Error(w, `{"error":"run history unavailable"}`, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	run, err := h.runs.Create(ctx, u.ID)
	if err != nil {
		http.Error(w, `{"error":"reconciliation run unavailable"}`, http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(run)
}
func (h *Handler) listRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r); !ok {
		return
	}
	if h.runs == nil {
		http.Error(w, `{"error":"run history unavailable"}`, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	runs, err := h.runs.List(ctx, 50)
	if err != nil {
		http.Error(w, `{"error":"reconciliation history unavailable"}`, http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(runs)
}
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r); !ok {
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	result, err := h.preview.Preview(ctx)
	if err != nil {
		http.Error(w, `{"error":"reconciliation preview unavailable"}`, http.StatusBadGateway)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("format") == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="momken-reconciliation-preview.csv"`)
		if err := WriteCSV(w, result); err != nil {
			return
		}
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(result)
}

func (h *Handler) dailyReport(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r); !ok {
		return
	}
	if h.runs == nil {
		http.Error(w, `{"error":"run history unavailable"}`, http.StatusServiceUnavailable)
		return
	}
	date, err := time.Parse("2006-01-02", r.URL.Query().Get("date"))
	if err != nil {
		http.Error(w, `{"error":"date must use YYYY-MM-DD"}`, http.StatusBadRequest)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	runs, err := h.runs.List(ctx, 100)
	if err != nil {
		http.Error(w, `{"error":"reconciliation history unavailable"}`, http.StatusBadGateway)
		return
	}
	report := BuildDailyReport(runs, date)
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("format") == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", `attachment; filename="momken-reconciliation-daily.csv"`)
		_ = WriteDailyCSV(w, report)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(report)
}
func (h *Handler) compareRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r); !ok {
		return
	}
	if h.runs == nil {
		http.Error(w, `{"error":"run history unavailable"}`, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	runs, err := h.runs.List(ctx, 100)
	if err != nil {
		http.Error(w, `{"error":"reconciliation history unavailable"}`, http.StatusBadGateway)
		return
	}
	byID := make(map[string]SavedRun, len(runs))
	for _, run := range runs {
		byID[run.ID] = run
	}
	before, ok1 := byID[r.URL.Query().Get("from_run_id")]
	after, ok2 := byID[r.URL.Query().Get("to_run_id")]
	if !ok1 || !ok2 {
		http.Error(w, `{"error":"both run IDs must identify retained runs"}`, http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(CompareRuns(before, after))
}

func (h *Handler) listScheduleRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r); !ok {
		return
	}
	if h.scheduleHistory == nil {
		http.Error(w, `{"error":"scheduler history unavailable"}`, http.StatusServiceUnavailable)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.scheduleHistory.List(ctx, 50)
	if err != nil {
		http.Error(w, `{"error":"scheduler history unavailable"}`, http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(items)
}
