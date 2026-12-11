package main

import (
	"net/http"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/phoneverification"
)

// registerAuthRoutes is the single production registration point for customer
// authentication and phone-verification endpoints. Keep the more specific
// phone prefix registered alongside the general auth prefix.
func registerAuthRoutes(mux *http.ServeMux, authService *auth.Service, phoneService *phoneverification.Service) {
	mux.Handle("/v1/auth/phone/", phoneverification.NewHandler(authService, phoneService))
	mux.Handle("/v1/auth/", auth.NewHandler(authService))
	mux.Handle("/v1/individual/", auth.NewHandler(authService))
}
