package paylinks

import (
	"encoding/json"
	"errors"
	"fmt"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"html/template"
	"io"
	"net/http"
	"strings"
	"time"
)

type Handler struct {
	auth    *auth.Service
	service *Service
}

func NewHandler(a *auth.Service, s *Service) http.Handler {
	h := &Handler{auth: a, service: s}
	m := http.NewServeMux()
	m.HandleFunc("POST /v1/paylinks", h.create)
	m.HandleFunc("GET /v1/paylinks", h.list)
	m.HandleFunc("GET /v1/paylinks/{id}", h.get)
	m.HandleFunc("GET /v1/paylinks/{id}/events", h.events)
	m.HandleFunc("POST /v1/paylinks/{id}/events/shared", h.shared)
	m.HandleFunc("POST /v1/paylinks/{id}/sandbox/pay", h.simulatePayment)
	m.HandleFunc("POST /v1/paylinks/{id}/cancel", h.cancel)
	m.HandleFunc("GET /pay/{id}", h.page)
	return m
}

type createRequest struct {
	Title       string `json:"title"`
	AmountMinor int64  `json:"amount_minor"`
	Currency    string `json:"currency"`
	Description string `json:"description"`
}

func (h *Handler) user(w http.ResponseWriter, r *http.Request) (auth.User, bool) {
	if h.auth == nil {
		write(w, 503, map[string]string{"error": "paylinks unavailable"})
		return auth.User{}, false
	}
	p := strings.Fields(r.Header.Get("Authorization"))
	if len(p) != 2 || !strings.EqualFold(p[0], "Bearer") {
		write(w, 401, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	u, err := h.auth.Authenticate(r.Context(), p[1])
	if err != nil {
		write(w, 401, map[string]string{"error": "authentication required"})
		return auth.User{}, false
	}
	if u.Role != "customer" || u.Status != "active" {
		write(w, 403, map[string]string{"error": "customer account required"})
		return auth.User{}, false
	}
	if u.PhoneVerifiedAt == nil {
		write(w, 401, map[string]string{"error": "phone verification required"})
		return auth.User{}, false
	}
	return u, true
}
func (h *Handler) create(w http.ResponseWriter, r *http.Request) {
	u, ok := h.user(w, r)
	if !ok {
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 8<<10)
	d := json.NewDecoder(r.Body)
	d.DisallowUnknownFields()
	var b createRequest
	if d.Decode(&b) != nil || !errors.Is(d.Decode(&struct{}{}), io.EOF) {
		write(w, 400, map[string]string{"error": "invalid paylink request"})
		return
	}
	l, err := h.service.Create(r.Context(), u.ID, b.Title, b.AmountMinor, b.Currency, b.Description)
	if errors.Is(err, ErrInvalid) {
		write(w, 400, map[string]string{"error": "invalid paylink request"})
		return
	}
	if err != nil {
		write(w, 500, map[string]string{"error": "paylink could not be created"})
		return
	}
	l.CanCancel = true
	write(w, 201, l)
}
func (h *Handler) list(w http.ResponseWriter, r *http.Request) {
	u, ok := h.user(w, r)
	if !ok {
		return
	}
	items, err := h.service.List(r.Context(), u.ID)
	if err != nil {
		write(w, 500, map[string]string{"error": "paylinks could not be loaded"})
		return
	}
	for i := range items {
		items[i].CanCancel = true
	}
	write(w, 200, map[string]any{"paylinks": items})
}
func (h *Handler) shared(w http.ResponseWriter, r *http.Request) {
	u, ok := h.user(w, r)
	if !ok {
		return
	}
	err := h.service.RecordShared(r.Context(), u.ID, r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "paylink not found"})
		return
	}
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "share event could not be recorded"})
		return
	}
	write(w, http.StatusCreated, map[string]bool{"recorded": true})
}

func (h *Handler) events(w http.ResponseWriter, r *http.Request) {
	u, ok := h.user(w, r)
	if !ok {
		return
	}
	items, err := h.service.Events(r.Context(), u.ID, r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "paylink not found"})
		return
	}
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "paylink events could not be loaded"})
		return
	}
	write(w, http.StatusOK, map[string]any{"events": items})
}

func (h *Handler) simulatePayment(w http.ResponseWriter, r *http.Request) {
	_, ok := h.user(w, r)
	if !ok {
		return
	}
	l, err := h.service.SimulatePayment(r.Context(), r.PathValue("id"))
	h.transitionResponse(w, l, err)
}
func (h *Handler) cancel(w http.ResponseWriter, r *http.Request) {
	u, ok := h.user(w, r)
	if !ok {
		return
	}
	l, err := h.service.Cancel(r.Context(), u.ID, r.PathValue("id"))
	h.transitionResponse(w, l, err)
}
func (h *Handler) transitionResponse(w http.ResponseWriter, l Link, err error) {
	switch {
	case err == nil:
		write(w, http.StatusOK, l)
	case errors.Is(err, ErrNotFound):
		write(w, http.StatusNotFound, map[string]string{"error": "paylink not found"})
	case errors.Is(err, ErrConflict):
		write(w, http.StatusConflict, map[string]string{"error": "paylink is already terminal or expired"})
	case errors.Is(err, ErrInvalid):
		write(w, http.StatusBadRequest, map[string]string{"error": "invalid paylink transition"})
	default:
		write(w, http.StatusInternalServerError, map[string]string{"error": "paylink status could not be updated"})
	}
}

func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	l, err := h.service.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		write(w, 404, map[string]string{"error": "paylink not found"})
		return
	}
	if err != nil {
		write(w, 500, map[string]string{"error": "paylink could not be loaded"})
		return
	}
	if h.auth != nil {
		p := strings.Fields(r.Header.Get("Authorization"))
		if len(p) == 2 && strings.EqualFold(p[0], "Bearer") {
			if u, authErr := h.auth.Authenticate(r.Context(), p[1]); authErr == nil && u.ID == l.OwnerUserID && u.Role == "customer" && u.Status == "active" && u.PhoneVerifiedAt != nil {
				l.CanCancel = true
			}
		}
	}
	write(w, 200, l)
}
func write(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

var paylinkPage = template.Must(template.New("paylink").Parse(`<!doctype html>
<html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="robots" content="noindex,nofollow"><title>Momken payment request</title><style>body{font-family:system-ui,sans-serif;background:#f4f6fa;color:#172033;display:grid;min-height:100vh;place-items:center;margin:0}.card{background:white;border-radius:22px;padding:28px;max-width:440px;width:calc(100% - 48px);box-shadow:0 12px 40px #17203318}h1{font-size:22px}.amount{font-size:32px;font-weight:800;margin:22px 0}.muted{color:#687386;line-height:1.6}.button{display:block;background:#1457d9;color:white;text-align:center;text-decoration:none;padding:14px;border-radius:12px;font-weight:700;margin-top:24px}.tag{display:inline-block;background:#fff3d8;color:#805400;padding:6px 10px;border-radius:99px;font-size:12px}</style></head>
<body><main class="card"><div class="tag">DEMO · NO PAYMENT COLLECTED</div><h1>{{.Title}}</h1><div class="amount">{{.Amount}} {{.Currency}}</div><p><strong>Status: {{.Status}}</strong></p>{{if .Description}}<p class="muted">{{.Description}}</p>{{end}}<p class="muted">This is a demo payment request. No money is transferred or collected.</p>{{if .CanOpen}}<a class="button" href="{{.DeepLink}}">Open in Momken Wallet</a>{{end}}<p class="muted">Expires: {{.ExpiresAt}}</p></main></body></html>`))

func (h *Handler) page(w http.ResponseWriter, r *http.Request) {
	l, err := h.service.Get(r.Context(), r.PathValue("id"))
	if errors.Is(err, ErrNotFound) {
		write(w, http.StatusNotFound, map[string]string{"error": "paylink not found"})
		return
	}
	if err != nil {
		write(w, http.StatusInternalServerError, map[string]string{"error": "paylink could not be loaded"})
		return
	}
	amount := fmt.Sprintf("%d", l.AmountMinor)
	if l.Currency != "YER" {
		amount = fmt.Sprintf("%d.%02d", l.AmountMinor/100, l.AmountMinor%100)
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; form-action 'none'; frame-ancestors 'none'")
	data := struct {
		Title       string
		Amount      string
		Currency    string
		Description string
		DeepLink    template.URL
		Status      string
		CanOpen     bool
		ExpiresAt   string
	}{Title: l.Title, Amount: amount, Currency: l.Currency, Description: l.Description, DeepLink: template.URL("momkenwallet://pay/" + l.ID), Status: l.Status, CanOpen: l.Status == "unpaid", ExpiresAt: l.ExpiresAt.UTC().Format(time.RFC3339)}
	if err := paylinkPage.Execute(w, data); err != nil {
		return
	}
}
