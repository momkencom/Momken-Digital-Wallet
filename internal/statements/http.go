package statements

import (
	"encoding/csv"
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/wallets"
)

type Handler struct {
	auth      *auth.Service
	service   *Service
	adminOnly bool
	checker   wallets.AdminPermissionChecker
}

func NewHandler(a *auth.Service, s *Service) http.Handler {
	h := &Handler{auth: a, service: s}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/wallets/{id}/statement", h.statement)
	mux.HandleFunc("GET /v1/wallets/balances", h.balances)
	return mux
}
func NewAdminHandler(a *auth.Service, s *Service) http.Handler {
	return NewAdminHandlerWithAuthorization(a, s, nil)
}
func NewAdminHandlerWithAuthorization(a *auth.Service, s *Service, checker wallets.AdminPermissionChecker) http.Handler {
	h := &Handler{auth: a, service: s, adminOnly: true, checker: checker}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/wallets/{id}/statement", h.statement)
	return mux
}
func (h *Handler) balances(w http.ResponseWriter, r *http.Request) {
	if len(r.URL.Query()) != 0 {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid query parameters"})
		return
	}
	user, ok := h.authenticatedUser(w, r)
	if !ok {
		return
	}
	if user.Role != "customer" {
		write(w, http.StatusForbidden, map[string]string{"error": "customer account required"})
		return
	}
	if user.PhoneVerifiedAt == nil {
		write(w, http.StatusUnauthorized, map[string]string{"error": "phone verification required"})
		return
	}
	if h.service == nil {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "wallet balances unavailable"})
		return
	}
	items, err := h.service.Balances(r.Context(), user.ID)
	if err != nil {
		write(w, http.StatusBadGateway, map[string]string{"error": "wallet balances unavailable"})
		return
	}
	write(w, http.StatusOK, map[string]any{"wallets": items, "source": "blnk_posted_balance"})
}

func (h *Handler) authenticatedUser(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		write(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	if h.auth == nil {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "statement authentication unavailable"})
		return auth.User{}, false
	}
	user, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		write(w, http.StatusUnauthorized, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	return user, true
}

func (h *Handler) statement(w http.ResponseWriter, r *http.Request) {
	if !validStatementQueryKeys(r.URL.Query()) {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid query parameters"})
		return
	}
	format := r.URL.Query().Get("format")
	if format != "" && format != "json" && format != "csv" {
		write(w, http.StatusBadRequest, map[string]string{"error": "unsupported statement format"})
		return
	}
	user, ok := h.authenticatedUser(w, r)
	if !ok {
		return
	}
	var err error
	if h.adminOnly {
		authorizedUser, ok := wallets.AuthorizeAdminPermission(w, r, h.auth, h.checker, "admin.wallets.read", "admin statement authorization unavailable")
		if !ok {
			return
		}
		user = authorizedUser
	} else if user.Role != "customer" {
		write(w, http.StatusForbidden, map[string]string{"error": "customer account required"})
		return
	} else if user.PhoneVerifiedAt == nil {
		write(w, http.StatusUnauthorized, map[string]string{"error": "phone verification required"})
		return
	}
	if h.service == nil {
		write(w, http.StatusServiceUnavailable, map[string]string{"error": "statement unavailable"})
		return
	}
	q := Query{Limit: 50}
	if v := r.URL.Query().Get("limit"); v != "" {
		q.Limit, err = strconv.Atoi(v)
		if err != nil {
			write(w, http.StatusBadRequest, map[string]string{"error": "invalid limit"})
			return
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		q.Offset, err = strconv.Atoi(v)
		if err != nil {
			write(w, http.StatusBadRequest, map[string]string{"error": "invalid offset"})
			return
		}
	}
	if v := r.URL.Query().Get("from"); v != "" {
		q.From, err = time.Parse(time.RFC3339, v)
		if err != nil {
			write(w, http.StatusBadRequest, map[string]string{"error": "invalid from date"})
			return
		}
	}
	if v := r.URL.Query().Get("to"); v != "" {
		q.To, err = time.Parse(time.RFC3339, v)
		if err != nil {
			write(w, http.StatusBadRequest, map[string]string{"error": "invalid to date"})
			return
		}
	}
	if q.Limit < 1 || q.Limit > 100 || q.Offset < 0 || q.Offset > 100000 || (!q.From.IsZero() && !q.To.IsZero() && q.From.After(q.To)) {
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid statement query"})
		return
	}
	var result Statement
	if h.adminOnly {
		result, err = h.service.AdminStatement(r.Context(), r.PathValue("id"), q)
	} else {
		result, err = h.service.Statement(r.Context(), user.ID, r.PathValue("id"), q)
	}
	if errors.Is(err, ErrWalletNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "wallet not found"})
		return
	}
	if err != nil {
		write(w, http.StatusBadGateway, map[string]string{"error": "statement unavailable"})
		return
	}
	if format := r.URL.Query().Get("format"); format == "csv" {
		w.Header().Set("Content-Type", "text/csv; charset=utf-8")
		w.Header().Set("Content-Disposition", "attachment; filename=wallet-statement.csv")
		w.Header().Set("Cache-Control", "no-store")
		writer := csv.NewWriter(w)
		_ = writer.Write([]string{"record_type", "id", "direction", "precise_amount", "precision", "currency", "description", "counterparty_display_name", "counterparty_account_number_masked", "status", "created_at"})
		_ = writer.Write([]string{safeCSVText("balance_snapshot"), "", safeCSVText("snapshot"), result.Balance.Amount, strconv.Itoa(result.Balance.Precision), safeCSVText(result.Balance.Currency), safeCSVText("current posted balance"), "", "", safeCSVText("current"), ""})
		for _, entry := range result.Entries {
			_ = writer.Write([]string{safeCSVText("movement"), safeCSVText(entry.ID), safeCSVText(entry.Direction), entry.Amount, strconv.Itoa(entry.Precision), safeCSVText(entry.Currency), safeCSVText(entry.Description), safeCSVText(entry.CounterpartyName), safeCSVText(entry.CounterpartyAccountNumberMasked), safeCSVText(entry.Status), safeCSVText(entry.CreatedAt.UTC().Format(time.RFC3339Nano))})
		}
		writer.Flush()
		return
	}
	write(w, http.StatusOK, result)
}

func validStatementQueryKeys(query map[string][]string) bool {
	allowed := map[string]struct{}{"limit": {}, "offset": {}, "from": {}, "to": {}, "format": {}}
	for key, values := range query {
		if _, ok := allowed[key]; !ok || len(values) != 1 {
			return false
		}
	}
	return true
}

// safeCSVText prevents spreadsheet applications from interpreting untrusted
// statement text as a formula when a customer opens an exported CSV.
func safeCSVText(value string) string {
	trimmed := strings.TrimLeft(value, " \t\r\n")
	if trimmed == "" {
		return value
	}
	switch trimmed[0] {
	case '=', '+', '-', '@', '\t', '\r', '\n':
		return "'" + value
	default:
		return value
	}
}

func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
