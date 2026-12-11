package partners

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

var ErrApplicationExists = errors.New("partner application already exists")
var ErrApplicationNotFound = errors.New("partner application not found")

type Application struct {
	ID               string    `json:"id"`
	UserID           string    `json:"user_id,omitempty"`
	OrganizationName string    `json:"organization_name"`
	PartnerType      string    `json:"partner_type"`
	ContactName      string    `json:"contact_name"`
	Status           string    `json:"status"`
	CreatedAt        time.Time `json:"created_at"`
}
type Store interface {
	Create(context.Context, string, string, string, string) (Application, error)
	Get(context.Context, string) (Application, error)
}
type Handler struct {
	auth  *auth.Service
	store Store
}

func NewHandler(a *auth.Service, s Store) http.Handler {
	h := &Handler{auth: a, store: s}
	m := http.NewServeMux()
	m.HandleFunc("POST /v1/partner/register", h.register)
	m.HandleFunc("GET /v1/partner/application", h.get)
	return m
}
func (h *Handler) current(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	if h.auth == nil {
		writePartnerError(w, 503, "service unavailable")
		return auth.User{}, false
	}
	parts := strings.Fields(r.Header.Get("Authorization"))
	if len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		writePartnerError(w, 401, "authentication required")
		return auth.User{}, false
	}
	u, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		writePartnerError(w, 401, "authentication required")
		return auth.User{}, false
	}
	if u.PhoneVerifiedAt == nil {
		writePartnerError(w, 401, "phone verification required")
		return auth.User{}, false
	}
	if u.Role != "customer" {
		writePartnerError(w, 403, "customer account required")
		return auth.User{}, false
	}
	return u, true
}
func decode(w http.ResponseWriter, r *http.Request, dst any) bool {
	d := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
	d.DisallowUnknownFields()
	if d.Decode(dst) != nil || !errors.Is(d.Decode(&struct{}{}), io.EOF) {
		writePartnerError(w, 400, "invalid request body")
		return false
	}
	return true
}
func (h *Handler) register(w http.ResponseWriter, r *http.Request) {
	u, ok := h.current(w, r)
	if !ok {
		return
	}
	var in struct {
		OrganizationName string `json:"organization_name"`
		PartnerType      string `json:"partner_type"`
		ContactName      string `json:"contact_name"`
	}
	if !decode(w, r, &in) {
		return
	}
	in.OrganizationName = strings.TrimSpace(in.OrganizationName)
	in.PartnerType = strings.TrimSpace(in.PartnerType)
	in.ContactName = strings.TrimSpace(in.ContactName)
	if len([]rune(in.OrganizationName)) < 2 || len([]rune(in.OrganizationName)) > 120 || len(in.PartnerType) < 2 || len(in.PartnerType) > 40 || len([]rune(in.ContactName)) < 2 || len([]rune(in.ContactName)) > 120 {
		writePartnerError(w, 400, "invalid partner application")
		return
	}
	if h.store == nil {
		writePartnerError(w, 503, "partner enrollment unavailable")
		return
	}
	a, err := h.store.Create(r.Context(), u.ID, in.OrganizationName, in.PartnerType, in.ContactName)
	if errors.Is(err, ErrApplicationExists) {
		writePartnerError(w, 409, "partner application already exists")
		return
	}
	if err != nil {
		writePartnerError(w, 500, "partner application could not be created")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(201)
	_ = json.NewEncoder(w).Encode(map[string]any{"application": a})
}
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	u, ok := h.current(w, r)
	if !ok {
		return
	}
	if h.store == nil {
		writePartnerError(w, 503, "partner enrollment unavailable")
		return
	}
	a, err := h.store.Get(r.Context(), u.ID)
	if errors.Is(err, ErrApplicationNotFound) {
		writePartnerError(w, 404, "partner application not found")
		return
	}
	if err != nil {
		writePartnerError(w, 500, "partner application unavailable")
		return
	}
	if a.UserID != u.ID {
		writePartnerError(w, 404, "partner application not found")
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(map[string]any{"application": a})
}

func writePartnerError(w http.ResponseWriter, status int, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message})
}

type PostgresStore struct{ pool *pgxpool.Pool }

func NewPostgresStore(pool *pgxpool.Pool) *PostgresStore { return &PostgresStore{pool: pool} }
func (s *PostgresStore) Create(ctx context.Context, userID, org, kind, contact string) (Application, error) {
	var a Application
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return a, err
	}
	id := "partner_app_" + hex.EncodeToString(b)
	err := s.pool.QueryRow(ctx, `INSERT INTO wallet_partner_applications(id,user_id,organization_name,partner_type,contact_name,status) VALUES($1,$2,$3,$4,$5,'pending') RETURNING id,user_id,organization_name,partner_type,contact_name,status,created_at`, id, userID, org, kind, contact).Scan(&a.ID, &a.UserID, &a.OrganizationName, &a.PartnerType, &a.ContactName, &a.Status, &a.CreatedAt)
	if err != nil && strings.Contains(strings.ToLower(err.Error()), "unique") {
		return a, ErrApplicationExists
	}
	return a, err
}
func (s *PostgresStore) Get(ctx context.Context, userID string) (Application, error) {
	var a Application
	err := s.pool.QueryRow(ctx, `SELECT id,user_id,organization_name,partner_type,contact_name,status,created_at FROM wallet_partner_applications WHERE user_id=$1 ORDER BY created_at DESC LIMIT 1`, userID).Scan(&a.ID, &a.UserID, &a.OrganizationName, &a.PartnerType, &a.ContactName, &a.Status, &a.CreatedAt)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrApplicationNotFound
	}
	return a, err
}
