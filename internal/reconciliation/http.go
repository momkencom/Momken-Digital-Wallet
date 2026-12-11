package reconciliation

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/wallets"
	"github.com/jackc/pgx/v5"
)

type Handler struct {
	auth            *auth.Service
	preview         *PreviewService
	runs            *RunService
	scheduleHistory interface {
		List(context.Context, int) ([]ScheduleRun, error)
	}
	alerts        AlertStore
	notifications NotificationStore
	checker       wallets.AdminPermissionChecker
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
	return NewHandlerWithAlerts(a, p, runs, scheduleHistory, nil)
}
func NewHandlerWithAlerts(a *auth.Service, p *PreviewService, runs *RunService, scheduleHistory interface {
	List(context.Context, int) ([]ScheduleRun, error)
}, alerts AlertStore) http.Handler {
	return NewHandlerWithNotifications(a, p, runs, scheduleHistory, alerts, nil)
}
func NewHandlerWithNotifications(a *auth.Service, p *PreviewService, runs *RunService, scheduleHistory interface {
	List(context.Context, int) ([]ScheduleRun, error)
}, alerts AlertStore, notifications NotificationStore) http.Handler {
	return NewHandlerWithNotificationsAndAuthorization(a, p, runs, scheduleHistory, alerts, notifications, nil)
}
func NewHandlerWithNotificationsAndAuthorization(a *auth.Service, p *PreviewService, runs *RunService, scheduleHistory interface {
	List(context.Context, int) ([]ScheduleRun, error)
}, alerts AlertStore, notifications NotificationStore, checker wallets.AdminPermissionChecker) http.Handler {
	h := &Handler{auth: a, preview: p, runs: runs, scheduleHistory: scheduleHistory, alerts: alerts, notifications: notifications, checker: checker}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/reconciliation/preview", h.get)
	mux.HandleFunc("POST /v1/admin/reconciliation/runs", h.createRun)
	mux.HandleFunc("GET /v1/admin/reconciliation/runs", h.listRuns)
	mux.HandleFunc("GET /v1/admin/reconciliation/reports/daily", h.dailyReport)
	mux.HandleFunc("GET /v1/admin/reconciliation/reports/compare", h.compareRuns)
	mux.HandleFunc("GET /v1/admin/reconciliation/schedule/runs", h.listScheduleRuns)
	mux.HandleFunc("GET /v1/admin/reconciliation/alerts", h.listAlerts)
	mux.HandleFunc("GET /v1/admin/reconciliation/alerts/policies", h.alertPolicies)
	mux.HandleFunc("POST /v1/admin/reconciliation/alerts/{id}/acknowledge", h.acknowledgeAlert)
	mux.HandleFunc("GET /v1/admin/reconciliation/notifications/recipients", h.listNotificationRecipients)
	mux.HandleFunc("POST /v1/admin/reconciliation/notifications/recipients", h.createNotificationRecipient)
	mux.HandleFunc("POST /v1/admin/reconciliation/notifications/recipients/{id}/disable", h.disableNotificationRecipient)
	mux.HandleFunc("POST /v1/admin/reconciliation/notifications/recipients/{id}/enable", h.enableNotificationRecipient)
	mux.HandleFunc("GET /v1/admin/reconciliation/notifications/deliveries", h.listNotificationDeliveries)
	mux.HandleFunc("GET /v1/admin/reconciliation/notifications/deliveries/stats", h.notificationDeliveryStats)
	mux.HandleFunc("GET /v1/admin/reconciliation/notifications/deliveries/{id}/attempts", h.listNotificationAttempts)
	mux.HandleFunc("POST /v1/admin/reconciliation/notifications/deliveries/{id}/retry", h.retryNotificationDelivery)
	return mux
}
func (h *Handler) admin(w http.ResponseWriter, r *http.Request, permission string) (auth.User, bool) {
	return wallets.AuthorizeAdminPermission(w, r, h.auth, h.checker, permission, "admin authorization service unavailable")
}

func (h *Handler) createRun(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r, "admin.reconciliation.manage")
	if !ok {
		return
	}
	if h.runs == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "run history unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	run, err := h.runs.Create(ctx, u.ID)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "reconciliation run unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(run)
}
func (h *Handler) listRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.reconciliation.read"); !ok {
		return
	}
	if h.runs == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "run history unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	runs, err := h.runs.List(ctx, 50)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "reconciliation history unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(runs)
}
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.reconciliation.read"); !ok {
		return
	}
	if h.preview == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "ledger-backed reconciliation preview unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 35*time.Second)
	defer cancel()
	result, err := h.preview.Preview(ctx)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "reconciliation preview unavailable")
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
	if _, ok := h.admin(w, r, "admin.reconciliation.read"); !ok {
		return
	}
	if h.runs == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "run history unavailable")
		return
	}
	date, err := time.Parse("2006-01-02", r.URL.Query().Get("date"))
	if err != nil {
		writeReconciliationError(w, http.StatusBadRequest, "date must use YYYY-MM-DD")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	runs, err := h.runs.List(ctx, 100)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "reconciliation history unavailable")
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
	if _, ok := h.admin(w, r, "admin.reconciliation.read"); !ok {
		return
	}
	if h.runs == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "run history unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	runs, err := h.runs.List(ctx, 100)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "reconciliation history unavailable")
		return
	}
	byID := make(map[string]SavedRun, len(runs))
	for _, run := range runs {
		byID[run.ID] = run
	}
	before, ok1 := byID[r.URL.Query().Get("from_run_id")]
	after, ok2 := byID[r.URL.Query().Get("to_run_id")]
	if !ok1 || !ok2 {
		writeReconciliationError(w, http.StatusNotFound, "both run IDs must identify retained runs")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(CompareRuns(before, after))
}

func (h *Handler) listScheduleRuns(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.reconciliation.read"); !ok {
		return
	}
	if h.scheduleHistory == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "scheduler history unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.scheduleHistory.List(ctx, 50)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "scheduler history unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(items)
}

func (h *Handler) listAlerts(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.reconciliation.read"); !ok {
		return
	}
	if h.alerts == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "alert store unavailable")
		return
	}
	filter, err := NormalizeAlertFilter(r.URL.Query().Get("severity"), r.URL.Query().Get("state"))
	if err != nil {
		writeReconciliationError(w, http.StatusBadRequest, "invalid alert filter")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.alerts.ListAlerts(ctx, filter, 100)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "alert history unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(items)
}
func (h *Handler) alertPolicies(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.reconciliation.read"); !ok {
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(AlertPolicies())
}
func (h *Handler) acknowledgeAlert(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r, "admin.reconciliation.manage")
	if !ok {
		return
	}
	if h.alerts == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "alert store unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	alert, err := h.alerts.AcknowledgeAlert(ctx, r.PathValue("id"), u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeReconciliationError(w, http.StatusNotFound, "alert not found")
		return
	}
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "alert acknowledgement unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(alert)
}

func (h *Handler) listNotificationRecipients(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.notifications.read"); !ok {
		return
	}
	if h.notifications == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "notification store unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.notifications.ListRecipients(ctx)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "recipient list unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(items)
}
func (h *Handler) createNotificationRecipient(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r, "admin.notifications.manage")
	if !ok {
		return
	}
	if h.notifications == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "notification store unavailable")
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4096)
	var input struct {
		Channel         DeliveryChannel `json:"channel"`
		Address         string          `json:"address"`
		MinimumSeverity AlertSeverity   `json:"minimum_severity"`
	}
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(&input); err != nil {
		writeReconciliationError(w, http.StatusBadRequest, "invalid request")
		return
	}
	if err := ValidateNotificationRecipient(string(input.Channel), input.Address); err != nil {
		writeReconciliationError(w, http.StatusBadRequest, "invalid recipient")
		return
	}
	if !severityMeetsMinimum(input.MinimumSeverity, input.MinimumSeverity) {
		writeReconciliationError(w, http.StatusBadRequest, "invalid minimum severity")
		return
	}
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		writeReconciliationError(w, http.StatusInternalServerError, "request unavailable")
		return
	}
	recipient := NotificationRecipient{ID: hex.EncodeToString(raw[:]), Channel: input.Channel, Address: input.Address, MinimumSeverity: input.MinimumSeverity}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	created, err := h.notifications.CreateRecipient(ctx, recipient, u.ID)
	if err != nil {
		writeReconciliationError(w, http.StatusConflict, "recipient could not be created")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(http.StatusCreated)
	_ = json.NewEncoder(w).Encode(created)
}
func (h *Handler) disableNotificationRecipient(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r, "admin.notifications.manage")
	if !ok {
		return
	}
	if h.notifications == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "notification store unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	err := h.notifications.DisableRecipient(ctx, r.PathValue("id"), u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeReconciliationError(w, http.StatusNotFound, "recipient not found or already disabled")
		return
	}
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "recipient could not be disabled")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
func (h *Handler) listNotificationDeliveries(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.notifications.read"); !ok {
		return
	}
	if h.notifications == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "notification store unavailable")
		return
	}
	status := strings.TrimSpace(r.URL.Query().Get("status"))
	channel := strings.TrimSpace(r.URL.Query().Get("channel"))
	if channel != "" && channel != "whatsapp" && channel != "email" && channel != "webhook" {
		writeReconciliationError(w, http.StatusBadRequest, "invalid delivery channel")
		return
	}
	switch status {
	case "", "pending", "processing", "sent", "failed", "dead_letter":
	default:
		writeReconciliationError(w, http.StatusBadRequest, "invalid delivery status")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.notifications.ListDeliveries(ctx, status, channel, 100)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "delivery history unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(items)
}

func (h *Handler) enableNotificationRecipient(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r, "admin.notifications.manage")
	if !ok {
		return
	}
	if h.notifications == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "notification store unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	err := h.notifications.EnableRecipient(ctx, r.PathValue("id"), u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeReconciliationError(w, http.StatusNotFound, "recipient not found or already enabled")
		return
	}
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "recipient could not be enabled")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) notificationDeliveryStats(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.notifications.read"); !ok {
		return
	}
	if h.notifications == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "notification store unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	stats, err := h.notifications.DeliveryStats(ctx)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "delivery statistics unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(stats)
}
func (h *Handler) listNotificationAttempts(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.notifications.read"); !ok {
		return
	}
	if h.notifications == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "notification store unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	items, err := h.notifications.ListAttempts(ctx, r.PathValue("id"), 100)
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "delivery attempts unavailable")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(items)
}
func (h *Handler) retryNotificationDelivery(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r, "admin.notifications.manage")
	if !ok {
		return
	}
	if h.notifications == nil {
		writeReconciliationError(w, http.StatusServiceUnavailable, "notification store unavailable")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	err := h.notifications.RetryDelivery(ctx, r.PathValue("id"), u.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		writeReconciliationError(w, http.StatusConflict, "only failed deliveries can be manually retried")
		return
	}
	if err != nil {
		writeReconciliationError(w, http.StatusBadGateway, "delivery could not be retried")
		return
	}
	w.WriteHeader(http.StatusAccepted)
}

func writeReconciliationError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}
