package wallets

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/mail"
	"strconv"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/recipients"
)

var (
	ErrStaffInvitationInvalid     = errors.New("staff invitation invalid")
	ErrStaffInvitationEmailExists = errors.New("staff invitation email already exists")
	ErrStaffSelfSuspend           = errors.New("cannot suspend own staff account")
	ErrStaffLastAdministrator     = errors.New("cannot suspend last active administrator")
	ErrStaffNotFound              = errors.New("staff account not found")
	ErrStaffInvitationNotFound    = errors.New("staff invitation not found")
)

type AdminStaffLifecycleStore interface {
	CreateAdminStaffInvitation(context.Context, string, string, string, string, time.Time) error
	AcceptAdminStaffInvitation(context.Context, string, string, string, string) (string, error)
	SetAdminStaffStatus(context.Context, string, string, string, string, string) (bool, error)
	ListAdminStaffInvitations(context.Context, int) ([]AdminStaffInvitation, error)
	RevokeAdminStaffInvitation(context.Context, string, string, string, string) (bool, error)
}

type AdminStaffInvitation struct {
	ID        string    `json:"id"`
	Email     string    `json:"email"`
	Role      string    `json:"role"`
	ExpiresAt time.Time `json:"expires_at"`
	CreatedAt time.Time `json:"created_at"`
}

func (h *AdminStaffHandler) listInvitations(w http.ResponseWriter, r *http.Request) {
	if !authorizeAdminPermission(w, r, h.auth, h.store, "admin.staff.read", "staff invitation listing unavailable") {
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
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 || parsed > 100 {
			writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "limit must be between 1 and 100"})
			return
		}
		limit = parsed
	}
	store, ok := h.store.(AdminStaffLifecycleStore)
	if !ok {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "staff lifecycle unavailable"})
		return
	}
	items, err := store.ListAdminStaffInvitations(r.Context(), limit)
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "staff invitations could not be loaded"})
		return
	}
	if items == nil {
		items = []AdminStaffInvitation{}
	}
	writeWalletJSON(w, http.StatusOK, map[string]any{"invitations": items})
}

func (h *AdminStaffHandler) revokeInvitation(w http.ResponseWriter, r *http.Request) {
	actor, ok := AuthorizeAdminPermission(w, r, h.auth, h.store, "admin.users.manage", "staff invitation management unavailable")
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || len(id) > 128 {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid invitation identifier"})
		return
	}
	var in struct {
		Reason string `json:"reason"`
	}
	if !decodeStaffJSON(w, r, &in) {
		return
	}
	in.Reason = strings.TrimSpace(in.Reason)
	if !validStaffReason(in.Reason) {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "valid reason code required"})
		return
	}
	store, ok := h.store.(AdminStaffLifecycleStore)
	if !ok {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "staff lifecycle unavailable"})
		return
	}
	changed, err := store.RevokeAdminStaffInvitation(r.Context(), actor.ID, id, in.Reason, staffCorrelation(r))
	switch {
	case errors.Is(err, ErrStaffInvitationNotFound):
		writeWalletJSON(w, http.StatusNotFound, map[string]string{"error": "staff invitation not found or no longer pending"})
	case errors.Is(err, ErrAdminStaffPermissionDenied), errors.Is(err, ErrAdminStaffActorUnavailable):
		writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "staff invitation permission is no longer available"})
	case err != nil:
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "staff invitation could not be revoked"})
	default:
		writeWalletJSON(w, http.StatusOK, map[string]any{"invitation_id": id, "revoked": changed})
	}
}

func (h *AdminStaffHandler) createInvitation(w http.ResponseWriter, r *http.Request) {
	actor, ok := AuthorizeAdminPermission(w, r, h.auth, h.store, "admin.users.manage", "staff invitation unavailable")
	if !ok {
		return
	}
	var in struct {
		Email string
		Role  string
	}
	if !decodeStaffJSON(w, r, &in) {
		return
	}
	email, err := normalizeStaffEmail(in.Email)
	if err != nil {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "valid email and staff role required"})
		return
	}
	in.Role = strings.TrimSpace(in.Role)
	if !validStaffRole(in.Role) {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "valid staff role required"})
		return
	}
	if in.Role == "admin" {
		allowed, e := h.store.HasAdminPermission(r.Context(), actor.Role, "admin.roles.manage")
		if e != nil {
			writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "role elevation authorization unavailable"})
			return
		}
		if !allowed {
			writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "administrator invitation requires role management permission"})
			return
		}
	}
	raw, err := staffRandomToken(32)
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "invitation could not be created"})
		return
	}
	id := staffTokenHash(raw)[:32]
	store, ok := h.store.(AdminStaffLifecycleStore)
	if !ok {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "staff lifecycle unavailable"})
		return
	}
	expires := time.Now().UTC().Add(72 * time.Hour)
	if err = store.CreateAdminStaffInvitation(r.Context(), actor.ID, email, in.Role, staffTokenHash(raw), expires); err != nil {
		writeWalletJSON(w, http.StatusConflict, map[string]string{"error": "invitation could not be created; the email may already belong to an account"})
		return
	}
	writeWalletJSON(w, http.StatusCreated, map[string]any{"invitation_id": id, "email": email, "role": in.Role, "token": raw, "expires_at": expires})
}

func (h *AdminStaffHandler) acceptInvitation(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Token    string
		Password string
		Phone    string
	}
	if !decodeStaffJSON(w, r, &in) {
		return
	}
	identifier, phoneErr := recipients.NormalizeIdentifier(in.Phone)
	if len(in.Token) < 32 || len(in.Token) > 256 || len(in.Password) < 12 || len(in.Password) > 128 || phoneErr != nil || identifier.Type != recipients.IdentifierMobile {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "valid invitation token, Yemen mobile number, and password of at least 12 characters required"})
		return
	}
	hash, err := auth.HashPassword(in.Password)
	if err != nil {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "password does not meet requirements"})
		return
	}
	store, ok := h.store.(AdminStaffLifecycleStore)
	if !ok {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "staff lifecycle unavailable"})
		return
	}
	userID, err := staffRandomUserID()
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "staff account could not be created"})
		return
	}
	id, err := store.AcceptAdminStaffInvitation(r.Context(), staffTokenHash(in.Token), hash, userID, identifier.Value)
	if errors.Is(err, ErrStaffInvitationInvalid) {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invitation is invalid, expired, or already used"})
		return
	}
	if err != nil {
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "invitation could not be accepted"})
		return
	}
	writeWalletJSON(w, http.StatusCreated, map[string]string{"staff_id": id, "status": "pending_verification"})
}

func (h *AdminStaffHandler) changeStatus(w http.ResponseWriter, r *http.Request) {
	actor, ok := AuthorizeAdminPermission(w, r, h.auth, h.store, "admin.users.manage", "staff status management unavailable")
	if !ok {
		return
	}
	target := strings.TrimSpace(r.PathValue("id"))
	if target == "" || len(target) > 128 {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid staff identifier"})
		return
	}
	var in struct {
		Status string
		Reason string
	}
	if !decodeStaffJSON(w, r, &in) {
		return
	}
	in.Status = strings.TrimSpace(in.Status)
	in.Reason = strings.TrimSpace(in.Reason)
	if (in.Status != "active" && in.Status != "suspended") || !validStaffReason(in.Reason) {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "valid status and reason code required"})
		return
	}
	store, ok := h.store.(AdminStaffLifecycleStore)
	if !ok {
		writeWalletJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "staff lifecycle unavailable"})
		return
	}
	changed, err := store.SetAdminStaffStatus(r.Context(), actor.ID, target, in.Status, in.Reason, staffCorrelation(r))
	switch {
	case errors.Is(err, ErrStaffNotFound):
		writeWalletJSON(w, http.StatusNotFound, map[string]string{"error": "staff account not found"})
	case errors.Is(err, ErrStaffSelfSuspend), errors.Is(err, ErrStaffLastAdministrator):
		writeWalletJSON(w, http.StatusConflict, map[string]string{"error": "staff status change conflicts with account protection"})
	case errors.Is(err, ErrAdminStaffPermissionDenied), errors.Is(err, ErrAdminStaffActorUnavailable):
		writeWalletJSON(w, http.StatusForbidden, map[string]string{"error": "staff management permission is no longer available"})
	case err != nil:
		writeWalletJSON(w, http.StatusInternalServerError, map[string]string{"error": "staff status could not be updated"})
	default:
		writeWalletJSON(w, http.StatusOK, map[string]any{"staff_id": target, "status": in.Status, "changed": changed, "sessions_revoked": in.Status == "suspended"})
	}
}

func decodeStaffJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	if d.Decode(&struct{}{}) != io.EOF {
		writeWalletJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request body"})
		return false
	}
	return true
}
func validStaffRole(v string) bool {
	return v == "merchant" || v == "agent" || v == "operations" || v == "admin"
}
func validStaffReason(v string) bool {
	return v == "role_change" || v == "access_review" || v == "staff_onboarding" || v == "staff_offboarding" || v == "security_incident"
}
func normalizeStaffEmail(v string) (string, error) {
	v = strings.ToLower(strings.TrimSpace(v))
	parsed, err := mail.ParseAddress(v)
	if err != nil || parsed.Address != v || len(v) > 254 {
		return "", errors.New("invalid email")
	}
	return v, nil
}
func staffRandomToken(n int) (string, error) {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}
func staffRandomUserID() (string, error) {
	v, err := staffRandomToken(18)
	if err != nil {
		return "", err
	}
	return "usr_" + v, nil
}
func staffTokenHash(v string) string { s := sha256.Sum256([]byte(v)); return hex.EncodeToString(s[:]) }
func staffCorrelation(r *http.Request) string {
	v := strings.TrimSpace(r.Header.Get("X-Request-ID"))
	if len(v) > 128 {
		return ""
	}
	for _, c := range v {
		if !(strings.ContainsRune("abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789._:-", c)) {
			return ""
		}
	}
	return v
}
