package settlements

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/wallets"
)

type Handler struct {
	auth    *auth.Service
	service *Service
	checker wallets.AdminPermissionChecker
}

type createBatchBody struct {
	MerchantUserID string    `json:"merchant_user_id"`
	Currency       string    `json:"currency"`
	CutoffAt       time.Time `json:"cutoff_at"`
}

func NewHandlerWithAuthorization(a *auth.Service, service *Service, checker wallets.AdminPermissionChecker) http.Handler {
	h := &Handler{auth: a, service: service, checker: checker}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/merchant-settlements", h.list)
	mux.HandleFunc("POST /v1/admin/merchant-settlements", h.create)
	mux.HandleFunc("GET /v1/admin/merchant-settlements/{id}", h.get)
	mux.HandleFunc("POST /v1/admin/merchant-settlements/{id}/approve", h.approve)
	mux.HandleFunc("POST /v1/admin/merchant-settlements/{id}/cancel", h.cancel)
	mux.HandleFunc("POST /v1/admin/merchant-settlements/{id}/reconcile", h.reconcile)
	mux.HandleFunc("GET /v1/admin/merchant-settlements/{id}/reconciliations", h.listReconciliations)
	mux.HandleFunc("GET /v1/admin/merchant-settlements/{id}/reconciliations/{runID}", h.getReconciliation)
	mux.HandleFunc("GET /v1/admin/merchant-payouts", h.listPayouts)
	mux.HandleFunc("POST /v1/admin/merchant-payouts", h.createPayout)
	mux.HandleFunc("GET /v1/admin/merchant-payouts/{id}", h.getPayout)
	mux.HandleFunc("POST /v1/admin/merchant-payouts/{id}/approve", h.approvePayout)
	mux.HandleFunc("GET /v1/admin/merchant-beneficiaries", h.listBeneficiaries)
	mux.HandleFunc("POST /v1/admin/merchant-beneficiaries", h.createBeneficiary)
	mux.HandleFunc("GET /v1/admin/merchant-beneficiaries/{id}", h.getBeneficiary)
	mux.HandleFunc("GET /v1/admin/merchant-beneficiaries/{id}/events", h.listBeneficiaryEvents)
	mux.HandleFunc("POST /v1/admin/merchant-beneficiaries/{id}/verify", h.verifyBeneficiary)
	mux.HandleFunc("POST /v1/admin/merchant-beneficiaries/{id}/disable", h.disableBeneficiary)
	return mux
}

func (h *Handler) authorize(w http.ResponseWriter, r *http.Request, permission string) (auth.User, bool) {
	return wallets.AuthorizeAdminPermission(w, r, h.auth, h.checker, permission, "merchant settlement authorization unavailable")
}

func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.merchant_settlements.read"); !ok {
		return
	}
	q := r.URL.Query()
	limit, err := parseBoundedInt(q.Get("limit"), 25, 1, 100)
	if err != nil {
		writeSettlementJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid pagination"})
		return
	}
	offset, err := parseBoundedInt(q.Get("offset"), 0, 0, 10000)
	if err != nil {
		writeSettlementJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid pagination"})
		return
	}
	items, err := h.service.List(r.Context(), ListFilter{MerchantUserID: q.Get("merchant_user_id"), Currency: q.Get("currency"), Status: q.Get("status"), Limit: limit, Offset: offset})
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, http.StatusOK, map[string]any{"settlements": items})
}

func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.authorize(w, r, "admin.merchant_settlements.manage")
	if !ok {
		return
	}
	key := r.Header.Get("Idempotency-Key")
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var body createBatchBody
	if decoder.Decode(&body) != nil {
		writeSettlementJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeSettlementJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid request"})
		return
	}
	batch, err := h.service.CreateBatch(r.Context(), CreateRequest{ActorID: actor.ID, MerchantUserID: body.MerchantUserID, Currency: body.Currency, CutoffAt: body.CutoffAt, IdempotencyKey: key})
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, http.StatusCreated, map[string]any{"settlement": batch})
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.merchant_settlements.read"); !ok {
		return
	}
	batch, items, err := h.service.GetBatch(r.Context(), r.PathValue("id"))
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, http.StatusOK, map[string]any{"settlement": batch, "items": items})
}

func (h *Handler) approve(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.authorize(w, r, "admin.merchant_settlements.approve")
	if !ok {
		return
	}
	batch, err := h.service.Approve(r.Context(), r.PathValue("id"), actor.ID)
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, http.StatusOK, map[string]any{"settlement": batch})
}

func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.authorize(w, r, "admin.merchant_settlements.manage")
	if !ok {
		return
	}
	batch, err := h.service.Cancel(r.Context(), r.PathValue("id"), actor.ID)
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, http.StatusOK, map[string]any{"settlement": batch})
}

func (h *Handler) reconcile(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.authorize(w, r, "admin.merchant_settlements.reconcile")
	if !ok {
		return
	}
	if h.service == nil {
		writeSettlementJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "merchant settlement reconciliation unavailable"})
		return
	}
	run, err := h.service.ReconcileBatch(r.Context(), r.PathValue("id"), actor.ID)
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	_, items, err := h.service.GetReconciliationRun(r.Context(), r.PathValue("id"), run.ID)
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, http.StatusCreated, map[string]any{"reconciliation": run, "items": items})
}

func (h *Handler) listReconciliations(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.merchant_settlements.read"); !ok {
		return
	}
	if h.service == nil {
		writeSettlementJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "merchant settlement reconciliation unavailable"})
		return
	}
	limit, err := parseBoundedInt(r.URL.Query().Get("limit"), 25, 1, 100)
	if err != nil {
		writeSettlementJSON(w, http.StatusBadRequest, map[string]string{"error": "invalid pagination"})
		return
	}
	runs, err := h.service.ListReconciliationRuns(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, http.StatusOK, map[string]any{"reconciliations": runs})
}

func (h *Handler) getReconciliation(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.merchant_settlements.read"); !ok {
		return
	}
	if h.service == nil {
		writeSettlementJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "merchant settlement reconciliation unavailable"})
		return
	}
	run, items, err := h.service.GetReconciliationRun(r.Context(), r.PathValue("id"), r.PathValue("runID"))
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, http.StatusOK, map[string]any{"reconciliation": run, "items": items})
}

func parseBoundedInt(raw string, fallback, min, max int) (int, error) {
	if raw == "" {
		return fallback, nil
	}
	value, err := strconv.Atoi(raw)
	if err != nil || value < min || value > max {
		return 0, ErrInvalidRequest
	}
	return value, nil
}

func writeSettlementError(w http.ResponseWriter, err error) {
	switch {
	case errors.Is(err, ErrBeneficiarySelfApproval):
		writeSettlementJSON(w, http.StatusForbidden, map[string]string{"error": "a different administrator must verify this beneficiary"})
	case errors.Is(err, ErrBeneficiaryNotFound):
		writeSettlementJSON(w, http.StatusNotFound, map[string]string{"error": "merchant beneficiary not found"})
	case errors.Is(err, ErrPayoutNotEligible):
		writeSettlementJSON(w, http.StatusConflict, map[string]string{"error": "payout requires an approved batch, latest matched reconciliation, and verified beneficiary"})
	case errors.Is(err, ErrPayoutSelfApproval):
		writeSettlementJSON(w, http.StatusForbidden, map[string]string{"error": "a different administrator must approve this payout"})
	case errors.Is(err, ErrPayoutExecutionDisabled):
		writeSettlementJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "payout execution is disabled"})
	case errors.Is(err, ErrReconciliationUnavailable):
		writeSettlementJSON(w, http.StatusServiceUnavailable, map[string]string{"error": "merchant settlement reconciliation unavailable"})
	case errors.Is(err, ErrReconciliationNotFound), errors.Is(err, ErrNotFound):
		writeSettlementJSON(w, http.StatusNotFound, map[string]string{"error": "merchant settlement record not found"})
	case errors.Is(err, ErrInvalidRequest):
		writeSettlementJSON(w, http.StatusUnprocessableEntity, map[string]string{"error": "invalid merchant settlement request"})
	case errors.Is(err, ErrSelfApproval):
		writeSettlementJSON(w, http.StatusForbidden, map[string]string{"error": "a different administrator must approve this settlement"})
	case errors.Is(err, ErrInvalidState):
		writeSettlementJSON(w, http.StatusConflict, map[string]string{"error": "merchant settlement is not in a mutable state"})
	case errors.Is(err, ErrTooManySettlementItems):
		writeSettlementJSON(w, http.StatusRequestEntityTooLarge, map[string]string{"error": "settlement source window exceeds the maximum item count"})
	case errors.Is(err, ErrIdempotencyConflict), errors.Is(err, ErrNoSettlementItems), errors.Is(err, ErrNonPositiveSettlement), errors.Is(err, ErrPrecisionMismatch):
		writeSettlementJSON(w, http.StatusConflict, map[string]string{"error": "merchant settlement could not be created from the selected postings"})
	default:
		writeSettlementJSON(w, http.StatusInternalServerError, map[string]string{"error": "merchant settlement operation failed"})
	}
}

func writeSettlementJSON(w http.ResponseWriter, status int, value any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(value)
}

type createPayoutBody struct {
	BatchID              string `json:"batch_id"`
	BeneficiaryReference string `json:"beneficiary_reference"`
}

func (h *Handler) listPayouts(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.merchant_payouts.read"); !ok {
		return
	}
	q := r.URL.Query()
	limit, err := parseBoundedInt(q.Get("limit"), 25, 1, 100)
	if err != nil {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid pagination"})
		return
	}
	offset, err := parseBoundedInt(q.Get("offset"), 0, 0, 10000)
	if err != nil {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid pagination"})
		return
	}
	items, err := h.service.ListPayouts(r.Context(), limit, offset, q.Get("status"))
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, 200, map[string]any{"payouts": items, "execution_enabled": payoutExecutionEnabled})
}
func (h *Handler) createPayout(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.authorize(w, r, "admin.merchant_payouts.manage")
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	decoder := json.NewDecoder(r.Body)
	decoder.DisallowUnknownFields()
	var body createPayoutBody
	if decoder.Decode(&body) != nil {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid request"})
		return
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid request"})
		return
	}
	p, err := h.service.CreatePayout(r.Context(), CreatePayoutRequest{ActorID: actor.ID, BatchID: body.BatchID, BeneficiaryReference: body.BeneficiaryReference, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, http.StatusCreated, map[string]any{"payout": p, "execution_enabled": payoutExecutionEnabled})
}
func (h *Handler) getPayout(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.merchant_payouts.read"); !ok {
		return
	}
	p, err := h.service.GetPayout(r.Context(), r.PathValue("id"))
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, 200, map[string]any{"payout": p, "execution_enabled": payoutExecutionEnabled})
}
func (h *Handler) approvePayout(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.authorize(w, r, "admin.merchant_payouts.approve")
	if !ok {
		return
	}
	p, err := h.service.ApprovePayout(r.Context(), r.PathValue("id"), actor.ID)
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, 200, map[string]any{"payout": p, "execution_enabled": payoutExecutionEnabled})
}

type createBeneficiaryBody struct {
	MerchantUserID    string `json:"merchant_user_id"`
	ProviderKey       string `json:"provider_key"`
	ProviderReference string `json:"provider_reference"`
}
type verifyBeneficiaryBody struct {
	VerificationMethod    string `json:"verification_method"`
	VerificationReference string `json:"verification_reference"`
}

func (h *Handler) listBeneficiaries(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.merchant_beneficiaries.read"); !ok {
		return
	}
	q := r.URL.Query()
	limit, err := parseBoundedInt(q.Get("limit"), 25, 1, 100)
	if err != nil {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid pagination"})
		return
	}
	offset, err := parseBoundedInt(q.Get("offset"), 0, 0, 10000)
	if err != nil {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid pagination"})
		return
	}
	items, err := h.service.ListBeneficiaries(r.Context(), q.Get("merchant_user_id"), q.Get("status"), limit, offset)
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, 200, map[string]any{"beneficiaries": items})
}
func (h *Handler) createBeneficiary(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.authorize(w, r, "admin.merchant_beneficiaries.manage")
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	var body createBeneficiaryBody
	if d.Decode(&body) != nil {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid request"})
		return
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid request"})
		return
	}
	b, err := h.service.CreateBeneficiary(r.Context(), CreateBeneficiaryRequest{ActorID: actor.ID, MerchantUserID: body.MerchantUserID, ProviderKey: body.ProviderKey, ProviderReference: body.ProviderReference, IdempotencyKey: r.Header.Get("Idempotency-Key")})
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, http.StatusCreated, map[string]any{"beneficiary": b})
}
func (h *Handler) getBeneficiary(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.merchant_beneficiaries.read"); !ok {
		return
	}
	b, err := h.service.GetBeneficiary(r.Context(), r.PathValue("id"))
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, 200, map[string]any{"beneficiary": b})
}
func (h *Handler) listBeneficiaryEvents(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.authorize(w, r, "admin.merchant_beneficiaries.read"); !ok {
		return
	}
	limit, err := parseBoundedInt(r.URL.Query().Get("limit"), 50, 1, 100)
	if err != nil {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid limit"})
		return
	}
	events, err := h.service.ListBeneficiaryEvents(r.Context(), r.PathValue("id"), limit)
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, 200, map[string]any{"events": events})
}
func (h *Handler) verifyBeneficiary(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.authorize(w, r, "admin.merchant_beneficiaries.verify")
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 16<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	var body verifyBeneficiaryBody
	if d.Decode(&body) != nil {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid request"})
		return
	}
	if err := d.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		writeSettlementJSON(w, 400, map[string]string{"error": "invalid request"})
		return
	}
	b, err := h.service.VerifyBeneficiary(r.Context(), VerifyBeneficiaryRequest{BeneficiaryID: r.PathValue("id"), ActorID: actor.ID, VerificationMethod: body.VerificationMethod, VerificationReference: body.VerificationReference})
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, 200, map[string]any{"beneficiary": b})
}
func (h *Handler) disableBeneficiary(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.authorize(w, r, "admin.merchant_beneficiaries.manage")
	if !ok {
		return
	}
	b, err := h.service.DisableBeneficiary(r.Context(), r.PathValue("id"), actor.ID)
	if err != nil {
		writeSettlementError(w, err)
		return
	}
	writeSettlementJSON(w, 200, map[string]any{"beneficiary": b})
}
