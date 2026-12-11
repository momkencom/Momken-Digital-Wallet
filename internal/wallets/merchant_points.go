package wallets

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"io"
	"math/big"
	"net/http"
	"strings"
	"time"
)

var (
	ErrMerchantApplicationNotFound = errors.New("merchant application not found")
	ErrMerchantApplicationExists   = errors.New("merchant application already exists")
	ErrMerchantNotActive           = errors.New("merchant account is not active")
	ErrMerchantKYCRequired         = errors.New("verified KYC is required for merchant activation")
	ErrMerchantPointNotFound       = errors.New("merchant point not found")
)

type MerchantApplication struct {
	ID           string     `json:"id"`
	UserID       string     `json:"user_id,omitempty"`
	BusinessName string     `json:"business_name"`
	Status       string     `json:"status"`
	ReviewReason string     `json:"review_reason,omitempty"`
	CreatedAt    time.Time  `json:"created_at"`
	ReviewedAt   *time.Time `json:"reviewed_at,omitempty"`
}
type MerchantPoint struct {
	ID          string    `json:"id"`
	Number      string    `json:"point_number"`
	Name        string    `json:"name"`
	Description string    `json:"description,omitempty"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}
type MerchantStore interface {
	AdminPermissionChecker
	ApplyMerchant(context.Context, string, string) (MerchantApplication, error)
	GetMerchantApplication(context.Context, string) (MerchantApplication, error)
	ListMerchantApplications(context.Context, int) ([]MerchantApplication, error)
	ReviewMerchantApplication(context.Context, string, string, string, string) (bool, error)
	ListMerchantPoints(context.Context, string) ([]MerchantPoint, error)
	CreateMerchantPoint(context.Context, string, string, string) (MerchantPoint, error)
	SetMerchantPointStatus(context.Context, string, string, string) (bool, error)
}
type MerchantHandler struct {
	auth  *auth.Service
	store MerchantStore
}

func NewMerchantHandler(a *auth.Service, s MerchantStore) http.Handler {
	h := &MerchantHandler{a, s}
	m := http.NewServeMux()
	m.HandleFunc("POST /v1/merchant/application", h.apply)
	m.HandleFunc("POST /v1/merchant/register", h.apply)
	m.HandleFunc("GET /v1/merchant/application", h.application)
	m.HandleFunc("GET /v1/merchant/points", h.listPoints)
	m.HandleFunc("POST /v1/merchant/points", h.createPoint)
	m.HandleFunc("PATCH /v1/merchant/points/{id}/status", h.setPointStatus)
	m.HandleFunc("GET /v1/admin/merchant-applications", h.listApplications)
	m.HandleFunc("POST /v1/admin/merchant-applications/{id}/review", h.reviewApplication)
	return m
}
func (h *MerchantHandler) current(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	if h.auth == nil {
		writeWalletJSON(w, 503, map[string]string{"error": "merchant service unavailable"})
		return auth.User{}, false
	}
	p := strings.Fields(r.Header.Get("Authorization"))
	if len(p) != 2 || !strings.EqualFold(p[0], "Bearer") {
		writeWalletJSON(w, 401, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	u, e := h.auth.Authenticate(r.Context(), p[1])
	if e != nil {
		writeWalletJSON(w, 401, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	if u.PhoneVerifiedAt == nil {
		writeWalletJSON(w, 401, map[string]string{"error": "phone verification required"})
		return auth.User{}, false
	}
	return u, true
}
func decodeMerchantJSON(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if e := d.Decode(dst); e != nil {
		writeWalletJSON(w, 400, map[string]string{"error": "invalid request body"})
		return false
	}
	if e := d.Decode(&struct{}{}); !errors.Is(e, io.EOF) {
		writeWalletJSON(w, 400, map[string]string{"error": "invalid request body"})
		return false
	}
	return true
}
func (h *MerchantHandler) apply(w http.ResponseWriter, r *http.Request) {
	u, ok := h.current(w, r)
	if !ok {
		return
	}
	if u.Role != "customer" {
		writeWalletJSON(w, 400, map[string]string{"error": "only customer accounts can apply for merchant status"})
		return
	}
	var in struct {
		BusinessName string `json:"business_name"`
	}
	if !decodeMerchantJSON(w, r, &in) {
		return
	}
	in.BusinessName = strings.TrimSpace(in.BusinessName)
	n := len([]rune(in.BusinessName))
	if n < 2 || n > 120 {
		writeWalletJSON(w, 400, map[string]string{"error": "business_name must contain 2 to 120 characters"})
		return
	}
	a, e := h.store.ApplyMerchant(r.Context(), u.ID, in.BusinessName)
	if errors.Is(e, ErrMerchantApplicationExists) {
		writeWalletJSON(w, 409, map[string]string{"error": "merchant application already exists"})
		return
	}
	if e != nil {
		writeWalletJSON(w, 500, map[string]string{"error": "merchant application could not be created"})
		return
	}
	writeWalletJSON(w, 201, map[string]any{"application": a})
}
func (h *MerchantHandler) application(w http.ResponseWriter, r *http.Request) {
	u, ok := h.current(w, r)
	if !ok {
		return
	}
	a, e := h.store.GetMerchantApplication(r.Context(), u.ID)
	if errors.Is(e, ErrMerchantApplicationNotFound) {
		writeWalletJSON(w, 404, map[string]string{"error": "merchant application not found"})
		return
	}
	if e != nil {
		writeWalletJSON(w, 500, map[string]string{"error": "merchant application could not be loaded"})
		return
	}
	if a.UserID != u.ID {
		writeWalletJSON(w, 404, map[string]string{"error": "merchant application not found"})
		return
	}
	writeWalletJSON(w, 200, map[string]any{"application": a})
}
func (h *MerchantHandler) requireMerchant(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	u, ok := h.current(w, r)
	if !ok {
		return auth.User{}, false
	}
	if u.Role != "merchant" {
		writeWalletJSON(w, 403, map[string]string{"error": "active merchant account required"})
		return auth.User{}, false
	}
	return u, true
}
func (h *MerchantHandler) listPoints(w http.ResponseWriter, r *http.Request) {
	u, ok := h.requireMerchant(w, r)
	if !ok {
		return
	}
	p, e := h.store.ListMerchantPoints(r.Context(), u.ID)
	if errors.Is(e, ErrMerchantNotActive) {
		writeWalletJSON(w, 403, map[string]string{"error": "active merchant account required"})
		return
	}
	if e != nil {
		writeWalletJSON(w, 500, map[string]string{"error": "merchant points could not be loaded"})
		return
	}
	if p == nil {
		p = []MerchantPoint{}
	}
	writeWalletJSON(w, 200, map[string]any{"points": p})
}
func (h *MerchantHandler) createPoint(w http.ResponseWriter, r *http.Request) {
	u, ok := h.requireMerchant(w, r)
	if !ok {
		return
	}
	var in struct {
		Name        string `json:"name"`
		Description string `json:"description"`
	}
	if !decodeMerchantJSON(w, r, &in) {
		return
	}
	in.Name = strings.TrimSpace(in.Name)
	in.Description = strings.TrimSpace(in.Description)
	n := len([]rune(in.Name))
	if n < 2 || n > 80 || len([]rune(in.Description)) > 240 {
		writeWalletJSON(w, 400, map[string]string{"error": "name must be 2 to 80 characters and description at most 240"})
		return
	}
	p, e := h.store.CreateMerchantPoint(r.Context(), u.ID, in.Name, in.Description)
	if errors.Is(e, ErrMerchantNotActive) {
		writeWalletJSON(w, 403, map[string]string{"error": "active merchant account required"})
		return
	}
	if e != nil {
		writeWalletJSON(w, 500, map[string]string{"error": "merchant point could not be created"})
		return
	}
	writeWalletJSON(w, 201, map[string]any{"point": p})
}
func (h *MerchantHandler) setPointStatus(w http.ResponseWriter, r *http.Request) {
	u, ok := h.requireMerchant(w, r)
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || len(id) > 128 {
		writeWalletJSON(w, 400, map[string]string{"error": "invalid point identifier"})
		return
	}
	var in struct {
		Status string `json:"status"`
	}
	if !decodeMerchantJSON(w, r, &in) {
		return
	}
	if in.Status != "active" && in.Status != "suspended" {
		writeWalletJSON(w, 400, map[string]string{"error": "status must be active or suspended"})
		return
	}
	changed, e := h.store.SetMerchantPointStatus(r.Context(), u.ID, id, in.Status)
	if errors.Is(e, ErrMerchantNotActive) {
		writeWalletJSON(w, 403, map[string]string{"error": "active merchant account required"})
		return
	}
	if errors.Is(e, ErrMerchantPointNotFound) || (!changed && e == nil) {
		writeWalletJSON(w, 404, map[string]string{"error": "merchant point not found"})
		return
	}
	if e != nil {
		writeWalletJSON(w, 500, map[string]string{"error": "merchant point status could not be changed"})
		return
	}
	writeWalletJSON(w, 200, map[string]any{"point_id": id, "status": in.Status, "changed": changed})
}
func (h *MerchantHandler) listApplications(w http.ResponseWriter, r *http.Request) {
	if !authorizeAdminPermission(w, r, h.auth, h.store, "admin.merchants.read", "merchant administration unavailable") {
		return
	}
	limit := 50
	if raw := r.URL.Query().Get("limit"); raw != "" {
		n, e := strconvAtoi(raw)
		if e != nil || n < 1 || n > 100 {
			writeWalletJSON(w, 400, map[string]string{"error": "limit must be between 1 and 100"})
			return
		}
		limit = n
	}
	a, e := h.store.ListMerchantApplications(r.Context(), limit)
	if e != nil {
		writeWalletJSON(w, 500, map[string]string{"error": "merchant applications could not be loaded"})
		return
	}
	if a == nil {
		a = []MerchantApplication{}
	}
	writeWalletJSON(w, 200, map[string]any{"applications": a})
}
func (h *MerchantHandler) reviewApplication(w http.ResponseWriter, r *http.Request) {
	actor, ok := AuthorizeAdminPermission(w, r, h.auth, h.store, "admin.merchants.manage", "merchant administration unavailable")
	if !ok {
		return
	}
	id := strings.TrimSpace(r.PathValue("id"))
	if id == "" || len(id) > 128 {
		writeWalletJSON(w, 400, map[string]string{"error": "invalid application identifier"})
		return
	}
	var in struct {
		Decision string `json:"decision"`
		Reason   string `json:"reason"`
	}
	if !decodeMerchantJSON(w, r, &in) {
		return
	}
	valid := map[string]bool{"business_verified": true, "not_verified": true, "duplicate_application": true, "other": true}
	if (in.Decision != "approved" && in.Decision != "rejected") || !valid[in.Reason] {
		writeWalletJSON(w, 400, map[string]string{"error": "decision and a valid review reason are required"})
		return
	}
	changed, e := h.store.ReviewMerchantApplication(r.Context(), actor.ID, id, in.Decision, in.Reason)
	if errors.Is(e, ErrMerchantApplicationNotFound) || (!changed && e == nil) {
		writeWalletJSON(w, 404, map[string]string{"error": "pending merchant application not found"})
		return
	}
	if errors.Is(e, ErrMerchantKYCRequired) {
		writeWalletJSON(w, 409, map[string]string{"error": "verified identity is required before merchant activation"})
		return
	}
	if e != nil {
		writeWalletJSON(w, 500, map[string]string{"error": "merchant application could not be reviewed"})
		return
	}
	writeWalletJSON(w, 200, map[string]any{"application_id": id, "decision": in.Decision, "changed": changed})
}
func strconvAtoi(v string) (int, error) {
	n := 0
	if v == "" {
		return 0, errors.New("empty")
	}
	for _, c := range v {
		if c < 48 || c > 57 {
			return 0, errors.New("invalid")
		}
		n = n*10 + int(c-48)
		if n > 100000 {
			return 0, errors.New("large")
		}
	}
	return n, nil
}

type PostgresMerchantStore struct{ pool *pgxpool.Pool }

func NewPostgresMerchantStore(p *pgxpool.Pool) *PostgresMerchantStore {
	return &PostgresMerchantStore{pool: p}
}
func (s *PostgresMerchantStore) ApplyMerchant(ctx context.Context, userID, name string) (MerchantApplication, error) {
	var a MerchantApplication
	appID, idErr := randomMerchantID("app_")
	if idErr != nil {
		return a, idErr
	}
	e := s.pool.QueryRow(ctx, `INSERT INTO wallet_merchant_applications(id,user_id,business_name,status) VALUES($1,$2,$3,'pending') RETURNING id,user_id,business_name,status,created_at`, appID, userID, name).Scan(&a.ID, &a.UserID, &a.BusinessName, &a.Status, &a.CreatedAt)
	if e != nil && strings.Contains(strings.ToLower(e.Error()), "unique") {
		return a, ErrMerchantApplicationExists
	}
	return a, e
}
func (s *PostgresMerchantStore) GetMerchantApplication(ctx context.Context, userID string) (MerchantApplication, error) {
	var a MerchantApplication
	e := s.pool.QueryRow(ctx, `SELECT id,user_id,business_name,status,review_reason,created_at,reviewed_at FROM wallet_merchant_applications WHERE user_id=$1 ORDER BY created_at DESC LIMIT 1`, userID).Scan(&a.ID, &a.UserID, &a.BusinessName, &a.Status, &a.ReviewReason, &a.CreatedAt, &a.ReviewedAt)
	if errors.Is(e, pgx.ErrNoRows) {
		return a, ErrMerchantApplicationNotFound
	}
	return a, e
}
func (s *PostgresMerchantStore) ListMerchantApplications(ctx context.Context, limit int) ([]MerchantApplication, error) {
	rows, e := s.pool.Query(ctx, `SELECT id,user_id,business_name,status,review_reason,created_at,reviewed_at FROM wallet_merchant_applications ORDER BY created_at DESC LIMIT $1`, limit)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []MerchantApplication{}
	for rows.Next() {
		var a MerchantApplication
		if e = rows.Scan(&a.ID, &a.UserID, &a.BusinessName, &a.Status, &a.ReviewReason, &a.CreatedAt, &a.ReviewedAt); e != nil {
			return nil, e
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
func (s *PostgresMerchantStore) ReviewMerchantApplication(ctx context.Context, actor, id, decision, reason string) (bool, error) {
	tx, e := s.pool.Begin(ctx)
	if e != nil {
		return false, e
	}
	defer tx.Rollback(ctx)
	var userID, name string
	e = tx.QueryRow(ctx, `SELECT user_id,business_name FROM wallet_merchant_applications WHERE id=$1 AND status='pending' FOR UPDATE`, id).Scan(&userID, &name)
	if errors.Is(e, pgx.ErrNoRows) {
		return false, ErrMerchantApplicationNotFound
	}
	if e != nil {
		return false, e
	}
	if decision == "approved" {
		var verifiedKYC bool
		e = tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_kyc_cases WHERE user_id=$1 AND status='verified' AND (document_expiry_date IS NULL OR document_expiry_date>=CURRENT_DATE))`, userID).Scan(&verifiedKYC)
		if e != nil {
			return false, e
		}
		if !verifiedKYC {
			return false, ErrMerchantKYCRequired
		}
		tag, e := tx.Exec(ctx, `UPDATE wallet_users SET role='merchant',updated_at=now() WHERE id=$1 AND role='customer' AND status='active'`, userID)
		if e != nil {
			return false, e
		}
		if tag.RowsAffected() != 1 {
			return false, ErrMerchantNotActive
		}
		if _, e = tx.Exec(ctx, `INSERT INTO wallet_merchants(user_id,business_name,status) VALUES($1,$2,'active')`, userID, name); e != nil {
			return false, e
		}
	}
	if _, e = tx.Exec(ctx, `UPDATE wallet_merchant_applications SET status=$2,review_reason=$3,reviewed_by=$4,reviewed_at=now() WHERE id=$1`, id, decision, reason, actor); e != nil {
		return false, e
	}
	if _, e = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,details) VALUES($1,$2,'merchant_application',$3,jsonb_build_object('decision',$4::text,'reason',$5::text))`, actor, "admin.merchant_application."+decision, id, decision, reason); e != nil {
		return false, e
	}
	return true, tx.Commit(ctx)
}
func (s *PostgresMerchantStore) ListMerchantPoints(ctx context.Context, owner string) ([]MerchantPoint, error) {
	var active bool
	e := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM wallet_merchants WHERE user_id=$1 AND status='active')`, owner).Scan(&active)
	if e != nil {
		return nil, e
	}
	if !active {
		return nil, ErrMerchantNotActive
	}
	rows, e := s.pool.Query(ctx, `SELECT id,point_number,name,description,status,created_at FROM wallet_merchant_points WHERE merchant_user_id=$1 ORDER BY created_at DESC`, owner)
	if e != nil {
		return nil, e
	}
	defer rows.Close()
	out := []MerchantPoint{}
	for rows.Next() {
		var p MerchantPoint
		if e = rows.Scan(&p.ID, &p.Number, &p.Name, &p.Description, &p.Status, &p.CreatedAt); e != nil {
			return nil, e
		}
		out = append(out, p)
	}
	return out, rows.Err()
}
func (s *PostgresMerchantStore) CreateMerchantPoint(ctx context.Context, owner, name, description string) (MerchantPoint, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return MerchantPoint{}, err
	}
	defer tx.Rollback(ctx)
	var status string
	err = tx.QueryRow(ctx, `SELECT status FROM wallet_merchants WHERE user_id=$1 FOR UPDATE`, owner).Scan(&status)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && status != "active") {
		return MerchantPoint{}, ErrMerchantNotActive
	}
	if err != nil {
		return MerchantPoint{}, err
	}
	for i := 0; i < 12; i++ {
		number, err := randomPointNumber()
		if err != nil {
			return MerchantPoint{}, err
		}
		id, err := randomMerchantID("pt_")
		if err != nil {
			return MerchantPoint{}, err
		}
		var point MerchantPoint
		err = tx.QueryRow(ctx, `INSERT INTO wallet_merchant_points(id,merchant_user_id,point_number,name,description,status) VALUES($1,$2,$3,$4,$5,'active') ON CONFLICT(point_number) DO NOTHING RETURNING id,point_number,name,description,status,created_at`, id, owner, number, name, description).Scan(&point.ID, &point.Number, &point.Name, &point.Description, &point.Status, &point.CreatedAt)
		if errors.Is(err, pgx.ErrNoRows) {
			continue
		}
		if err != nil {
			return MerchantPoint{}, err
		}
		if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,details) VALUES($1,'merchant.point.created','merchant_point',$2,jsonb_build_object('point_number',$3))`, owner, id, number); err != nil {
			return MerchantPoint{}, err
		}
		if err = tx.Commit(ctx); err != nil {
			return MerchantPoint{}, err
		}
		return point, nil
	}
	return MerchantPoint{}, errors.New("could not allocate unique merchant point number")
}
func (s *PostgresMerchantStore) SetMerchantPointStatus(ctx context.Context, owner, id, status string) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	var merchantStatus string
	err = tx.QueryRow(ctx, `SELECT status FROM wallet_merchants WHERE user_id=$1 FOR UPDATE`, owner).Scan(&merchantStatus)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && merchantStatus != "active") {
		return false, ErrMerchantNotActive
	}
	if err != nil {
		return false, err
	}
	tag, err := tx.Exec(ctx, `UPDATE wallet_merchant_points SET status=$3,updated_at=now() WHERE id=$1 AND merchant_user_id=$2`, id, owner, status)
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, ErrMerchantPointNotFound
	}
	if _, err = tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id,details) VALUES($1,$2,'merchant_point',$3,jsonb_build_object('status',$4))`, owner, "merchant.point."+status, id, status); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}
func randomMerchantID(prefix string) (string, error) {
	b := make([]byte, 16)
	if _, e := rand.Read(b); e != nil {
		return "", e
	}
	return prefix + hex.EncodeToString(b), nil
}
func randomPointNumber() (string, error) {
	n, e := rand.Int(rand.Reader, big.NewInt(7))
	if e != nil {
		return "", e
	}
	length := 6 + int(n.Int64())
	max := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(length)), nil)
	min := new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(length-1)), nil)
	span := new(big.Int).Sub(max, min)
	v, e := rand.Int(rand.Reader, span)
	if e != nil {
		return "", e
	}
	return new(big.Int).Add(min, v).String(), nil
}

func (s *PostgresMerchantStore) HasAdminPermission(ctx context.Context, role, permission string) (bool, error) {
	var allowed bool
	err := s.pool.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM wallet_role_permissions rp JOIN wallet_roles r ON r.role_key=rp.role_key JOIN wallet_permissions p ON p.permission_key=rp.permission_key WHERE rp.role_key=$1 AND rp.permission_key=$2)", role, permission).Scan(&allowed)
	return allowed, err
}
