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
	auth    *auth.Service
	preview *PreviewService
}

func NewHandler(a *auth.Service, p *PreviewService) http.Handler {
	h := &Handler{auth: a, preview: p}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/admin/reconciliation/preview", h.get)
	return mux
}
func (h *Handler) get(w http.ResponseWriter, r *http.Request) {
	parts := strings.Fields(r.Header.Get("Authorization"))
	if h.auth == nil || len(parts) != 2 || !strings.EqualFold(parts[0], "Bearer") {
		http.Error(w, `{"error":"authentication required"}`, http.StatusUnauthorized)
		return
	}
	u, err := h.auth.Authenticate(r.Context(), parts[1])
	if err != nil {
		http.Error(w, `{"error":"authentication required"}`, http.StatusUnauthorized)
		return
	}
	if u.Role != "admin" {
		http.Error(w, `{"error":"administrator role required"}`, http.StatusForbidden)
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
