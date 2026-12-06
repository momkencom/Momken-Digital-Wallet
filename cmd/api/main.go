package main

import (
	"context"
	"errors"
	"log"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/redis/go-redis/v9"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/platform/config"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/platform/httpserver"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/wallets"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("load config: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	db, err := pgxpool.New(ctx, cfg.AppDatabaseURL)
	if err != nil {
		log.Fatalf("connect application database: %v", err)
	}
	defer db.Close()
	cache := redis.NewClient(&redis.Options{Addr: cfg.RedisAddress, Password: cfg.RedisPassword, DB: cfg.RedisDB})
	defer cache.Close()

	authService := auth.NewService(auth.NewPostgresStore(db), nil)
	walletStore := wallets.NewPostgresProvisioningStore(db)
	var ledgerClient *ledger.Client
	if cfg.BlnkProvisioningAPIKey != "" {
		baseURL, parseErr := url.Parse(cfg.BlnkBaseURL)
		if parseErr != nil {
			log.Fatalf("parse BLNK_BASE_URL: %v", parseErr)
		}
		ledgerClient, err = ledger.NewClient(baseURL, cfg.BlnkProvisioningAPIKey)
		if err != nil {
			log.Fatalf("configure Blnk provisioning client: %v", err)
		}
	}
	provisioningService := wallets.NewProvisioningService(walletStore, ledgerClient, cfg.BlnkCustomerLedgerID)

	mux := http.NewServeMux()
	mux.Handle("/health/", httpserver.NewHealthHandler(db, cache))
	mux.Handle("/v1/wallets", wallets.NewProvisioningHandler(authService, provisioningService))
	mux.Handle("/v1/wallets/", wallets.NewProvisioningHandler(authService, provisioningService))
	mux.Handle("/v1/auth/", auth.NewHandler(authService))
	server := &http.Server{Addr: cfg.HTTPAddress, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		log.Printf("API listening on %s", cfg.HTTPAddress)
		if err := server.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("serve API: %v", err)
		}
	}()
	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	<-stop
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer shutdownCancel()
	if err := server.Shutdown(shutdownCtx); err != nil {
		log.Printf("graceful shutdown: %v", err)
	}
}
