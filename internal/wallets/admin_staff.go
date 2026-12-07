package wallets

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
)

// AdminStaff is a safe, read-only summary of a non-customer wallet user.
type AdminStaff struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

var (
	ErrAdminStaffNotFound         = errors.New("admin staff not found")
	ErrAdminStaffSelfChange       = errors.New("cannot change own role")
	ErrAdminLastAdministrator     = errors.New("cannot remove last active administrator")
	ErrAdminStaffActorUnavailable = errors.New("admin staff actor unavailable")
	ErrAdminStaffPermissionDenied = errors.New("admin staff permission denied")
	ErrAdminStaffElevationDenied  = errors.New("admin elevation permission denied")
)

type AdminStaffStore interface {
	AdminPermissionChecker
	ListAdminStaff(context.Context, int) ([]AdminStaff, error)
	SetAdminStaffRole(context.Context, string, string, string, string, string) (bool, error)
}

type AdminStaffHandler struct {
	auth  *auth.Service
	store AdminStaffStore
}

func NewAdminStaffHandler(authService *auth.Service, store AdminStaffStore) http.Handler {
	h := &AdminStaffHandler{auth: authService, store: store}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/staff", h.list)
	mux.HandleFunc("PATCH /v1/admin/staff/{id}/role", h.setRole)
	mux.HandleFunc("GET /v1/admin/staff/invitations", h.listInvitations)
	mux.HandleFunc("POST /v1/admin/staff/invitations", h.createInvitation)
	mux.HandleFunc("POST /v1/admin/staff/invitations/{id}/revoke", h.revokeInvitation)
	mux.HandleFunc("PATCH /v1/admin/staff/{id}/status", h.changeStatus)
	mux.HandleFunc("POST /v1/auth/accept-invitation", h.acceptInvitation)
	return mux
}

func (h *AdminStaffHandler) list(w http.ResponseWriter, r *http.Request) {
	if !authorizeAdminPermission(w, r, h.auth, h.store, "admin.staff.read", "admin staff listing unavailable") {
		return
	}
	for key, values := range r.URL.Query() {
		if key != "limit" || len(values) != 1 {
			writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid query parameters"})
			return
		}
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		parsed, parseErr := strconv.Atoi(raw)
		if parseErr != nil || parsed < 1 || parsed > 100 {
			writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be between 1 and 100"})
			return
		}
		limit = parsed
	}
	staff, err := h.store.ListAdminStaff(r.Context(), limit)
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "staff could not be loaded"})
		return
	}
	if staff == nil {
		staff = []AdminStaff{}
	}
	writeWalletJSON(w, http.StatusOK, map[string]any{"staff": staff})
}

func (h *AdminStaffHandler) setRole(w http.ResponseWriter, r *http.Request) {
	actor, ok := AuthorizeAdminPermission(w, r, h.auth, h.store, "admin.users.manage", "admin staff management unavailable")
	if !ok {
		return
	}
	targetID := strings.TrimSpace(r.PathValue("id"))
	if targetID == "" || len(targetID) > 128 {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid staff identifier"})
		return
	}
	var in struct {
		Role   string `json:"role"`
		Reason string `json:"reason"`
	}
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&in); err != nil {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return
	}
	in.Role = strings.TrimSpace(in.Role)
	in.Reason = strings.TrimSpace(in.Reason)
	validRoles := map[string]bool{"merchant": true, "agent": true, "operations": true, "admin": true}
	validReasons := map[string]bool{"role_change": true, "access_review": true, "staff_onboarding": true, "staff_offboarding": true, "security_incident": true}
	if !validRoles[in.Role] || !validReasons[in.Reason] {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "a valid staff role and reason code are required"})
		return
	}
	if in.Role == "admin" {
		allowed, err := h.store.HasAdminPermission(r.Context(), actor.Role, "admin.roles.manage")
		if err != nil {
			writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "administrator elevation authorization unavailable"})
			return
		}
		if !allowed {
			writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "administrator elevation requires role management permission"})
			return
		}
	}
	correlation := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if len(correlation) > 128 {
		correlation = ""
	}
	for _, char := range correlation {
		if !((char >= 'a' && char <= 'z') || (char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9') || strings.ContainsRune("._:-", char)) {
			correlation = ""
			break
		}
	}
	changed, err := h.store.SetAdminStaffRole(r.Context(), actor.ID, targetID, in.Role, in.Reason, correlation)
	switch {
	case errors.Is(err, ErrAdminStaffNotFound):
		writeWalletJSON(w, http.StatusNotFound, map[string]string{"error": "staff account not found"})
	case errors.Is(err, ErrAdminStaffSelfChange):
		writeWalletJSON(w, http.StatusConflict, map[string]string{"error": "you cannot change your own role"})
	case errors.Is(err, ErrAdminLastAdministrator):
		writeWalletJSON(w, http.StatusConflict, map[string]string{"error": "the last active administrator cannot be demoted"})
	case errors.Is(err, ErrAdminStaffActorUnavailable), errors.Is(err, ErrAdminStaffPermissionDenied), errors.Is(err, ErrAdminStaffElevationDenied):
		writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "staff role management permission is no longer available"})
	case err != nil:
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "staff role could not be updated"})
	default:
		writeWalletJSON(w, http.StatusOK, map[string]any{"staff_id": targetID, "role": in.Role, "changed": changed})
	}
}
