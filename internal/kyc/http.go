package kyc

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/wallets"
)

type Handler struct {
	auth    *auth.Service
	service *Service
	checker wallets.AdminPermissionChecker
	activation *wallets.CustomerActivationService
}

func NewHandler(a *auth.Service, s *Service, c wallets.AdminPermissionChecker) http.Handler {
	return NewHandlerWithActivation(a,s,c,nil)
}
func NewHandlerWithActivation(a *auth.Service, s *Service, c wallets.AdminPermissionChecker, activation *wallets.CustomerActivationService) http.Handler {
	h := &Handler{auth:a,service:s,checker:c,activation:activation}
	m := http.NewServeMux()
	m.HandleFunc("POST /v1/kyc/cases", h.submit)
	m.HandleFunc("POST /v1/kyc/onboarding/cases", h.submitOnboarding)
	m.HandleFunc("GET /v1/kyc/cases/current", h.current)
	m.HandleFunc("GET /v1/admin/kyc/cases", h.list)
	m.HandleFunc("GET /v1/admin/kyc/cases/{id}", h.detail)
	m.HandleFunc("POST /v1/admin/kyc/cases/{id}/review", h.review)
	m.HandleFunc("POST /v1/admin/kyc/cases/{id}/approve", h.approve)
	m.HandleFunc("POST /v1/admin/kyc/cases/{id}/activate", h.activate)
	return m
}
func (h *Handler) customer(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	if h.auth == nil {
		writeKYC(w, 503, map[string]string{"error": "KYC unavailable"})
		return auth.User{}, false
	}
	p := strings.Fields(r.Header.Get("Authorization"))
	if len(p) != 2 || !strings.EqualFold(p[0], "Bearer") {
		writeKYC(w, 401, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	u, e := h.auth.Authenticate(r.Context(), p[1])
	if e != nil {
		writeKYC(w, 401, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	if u.PhoneVerifiedAt == nil || (u.Role != "customer" && u.Role != "merchant") || u.Status != "active" {
		writeKYC(w, 403, map[string]string{"error": "active phone-verified customer account required"})
		return auth.User{}, false
	}
	return u, true
}
func (h *Handler) admin(w http.ResponseWriter, r *http.Request, p string) (auth.User, bool) {
	return wallets.AuthorizeAdminPermission(w, r, h.auth, h.checker, p, "KYC authorization unavailable")
}
func decodeKYC(w http.ResponseWriter, r *http.Request, v any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10))
	d.DisallowUnknownFields()
	if d.Decode(v) != nil || d.Decode(&struct{}{}) != io.EOF {
		writeKYC(w, 400, map[string]string{"error": "invalid request body"})
		return false
	}
	return true
}
type submitKYCBody struct {
	LegalName          string     `json:"legal_name"`
	DateOfBirth        string     `json:"date_of_birth"`
	DocumentType       string     `json:"document_type"`
	IssuingCountry     string     `json:"issuing_country"`
	DocumentNumber     string     `json:"document_number"`
	DocumentExpiryDate *time.Time `json:"document_expiry_date"`
	ConsentVersion     string     `json:"consent_version"`
	Consented          bool       `json:"consented"`
	OnboardingToken    string     `json:"onboarding_token,omitempty"`
}
func (h *Handler) submitOnboarding(w http.ResponseWriter, r *http.Request) {
	var b submitKYCBody
	if !decodeKYC(w, r, &b) {
		return
	}
	if strings.TrimSpace(b.OnboardingToken) == "" {
		writeKYC(w, 401, map[string]string{"error":"onboarding continuation required"})
		return
	}
	c, err := h.service.Submit(r.Context(), SubmitRequest{
		OnboardingToken:b.OnboardingToken, LegalName:b.LegalName, DateOfBirth:b.DateOfBirth,
		DocumentType:b.DocumentType, IssuingCountry:b.IssuingCountry, DocumentNumber:b.DocumentNumber,
		DocumentExpiryDate:b.DocumentExpiryDate, ConsentVersion:b.ConsentVersion, Consented:b.Consented,
	})
	if err != nil {
		kycError(w, err)
		return
	}
	writeKYC(w, 201, map[string]any{"case":c})
}
func (h *Handler) submit(w http.ResponseWriter, r *http.Request) {
	u, ok := h.customer(w, r)
	if !ok {
		return
	}
	var b struct {
		LegalName          string     `json:"legal_name"`
		DateOfBirth        string     `json:"date_of_birth"`
		DocumentType       string     `json:"document_type"`
		IssuingCountry     string     `json:"issuing_country"`
		DocumentNumber     string     `json:"document_number"`
		DocumentExpiryDate *time.Time `json:"document_expiry_date"`
		ConsentVersion     string     `json:"consent_version"`
		Consented          bool       `json:"consented"`
	}
	if !decodeKYC(w, r, &b) {
		return
	}
	c, e := h.service.Submit(r.Context(), SubmitRequest{UserID: u.ID, LegalName: b.LegalName, DateOfBirth: b.DateOfBirth, DocumentType: b.DocumentType, IssuingCountry: b.IssuingCountry, DocumentNumber: b.DocumentNumber, DocumentExpiryDate: b.DocumentExpiryDate, ConsentVersion: b.ConsentVersion, Consented: b.Consented})
	if e != nil {
		kycError(w, e)
		return
	}
	writeKYC(w, 201, map[string]any{"case": c})
}
func (h *Handler) current(w http.ResponseWriter, r *http.Request) {
	u, ok := h.customer(w, r)
	if !ok {
		return
	}
	c, e := h.service.OwnCase(r.Context(), u.ID)
	if e != nil {
		kycError(w, e)
		return
	}
	writeKYC(w, 200, map[string]any{"case": c})
}
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.kyc.read"); !ok {
		return
	}
	limit := 50
	offset := 0
	var e error
	if v := r.URL.Query().Get("limit"); v != "" {
		limit, e = strconv.Atoi(v)
	}
	if e == nil && r.URL.Query().Get("offset") != "" {
		offset, e = strconv.Atoi(r.URL.Query().Get("offset"))
	}
	if e != nil {
		writeKYC(w, 400, map[string]string{"error": "invalid pagination"})
		return
	}
	items, e := h.service.List(r.Context(), ListFilter{Status: r.URL.Query().Get("status"), Limit: limit, Offset: offset})
	if e != nil {
		kycError(w, e)
		return
	}
	writeKYC(w, 200, map[string]any{"cases": items})
}
func (h *Handler) detail(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.admin(w, r, "admin.kyc.read"); !ok {
		return
	}
	c, e := h.service.AdminCase(r.Context(), r.PathValue("id"))
	if e != nil {
		kycError(w, e)
		return
	}
	writeKYC(w, 200, map[string]any{"case": c})
}
func (h *Handler) review(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r, "admin.kyc.review")
	if !ok {
		return
	}
	var in ReviewRequest
	if !decodeKYC(w, r, &in) {
		return
	}
	c, e := h.service.Review(r.Context(), r.PathValue("id"), u.ID, in)
	if e != nil {
		kycError(w, e)
		return
	}
	writeKYC(w, 200, map[string]any{"case": c})
}
func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	u, ok := h.admin(w, r, "admin.kyc.approve")
	if !ok {
		return
	}
	c, e := h.service.Approve(r.Context(), r.PathValue("id"), u.ID)
	if e != nil {
		kycError(w, e)
		return
	}
	if h.activation != nil {
		if activationErr:=h.activation.Activate(r.Context(),c.UserID);activationErr!=nil {
			writeKYC(w,http.StatusAccepted,map[string]any{"case":c,"activation_status":"pending","message":"KYC approved; account activation is pending wallet provisioning reconciliation"})
			return
		}
		writeKYC(w,http.StatusOK,map[string]any{"case":c,"activation_status":"active"})
		return
	}
	writeKYC(w, 200, map[string]any{"case": c})
}

func (h *Handler) activate(w http.ResponseWriter,r *http.Request) {
	if _,ok:=h.admin(w,r,"admin.kyc.approve");!ok{return}
	if h.activation==nil {
		writeKYC(w,http.StatusServiceUnavailable,map[string]string{"error":"customer activation is not configured"})
		return
	}
	c,err:=h.service.AdminCase(r.Context(),r.PathValue("id"))
	if err!=nil {kycError(w,err);return}
	if c.Status!=StatusVerified {
		kycError(w,ErrInvalidState)
		return
	}
	if err=h.activation.Activate(r.Context(),c.UserID);err!=nil {
		writeKYC(w,http.StatusAccepted,map[string]any{"case":publicCase(c),"activation_status":"pending","message":"Account activation remains pending; reconcile any unknown Blnk outcome before retrying"})
		return
	}
	writeKYC(w,http.StatusOK,map[string]any{"case":publicCase(c),"activation_status":"active"})
}
func kycError(w http.ResponseWriter, e error) {
	switch {
	case errors.Is(e, ErrInvalidRequest), errors.Is(e, ErrConsentRequired):
		writeKYC(w, 422, map[string]string{"error": "invalid KYC submission"})
	case errors.Is(e, ErrCaseNotFound):
		writeKYC(w, 404, map[string]string{"error": "KYC case not found"})
	case errors.Is(e, ErrDuplicateDocument), errors.Is(e, ErrActiveCaseExists):
		writeKYC(w, 409, map[string]string{"error": "KYC case conflicts with an existing case"})
	case errors.Is(e, ErrSelfApproval):
		writeKYC(w, 403, map[string]string{"error": "independent checker required"})
	case errors.Is(e, ErrEvidenceRequired):
		writeKYC(w, 409, map[string]string{"error": "verified evidence is required before KYC approval"})
	case errors.Is(e, ErrInvalidState):
		writeKYC(w, 409, map[string]string{"error": "invalid KYC case state"})
	default:
		writeKYC(w, 503, map[string]string{"error": "KYC service unavailable"})
	}
}
func writeKYC(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
