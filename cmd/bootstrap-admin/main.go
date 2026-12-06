package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	walletauth "github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/jackc/pgx/v5/pgxpool"
	"log"
	"os"
	"strings"
	"time"
)

func main() {
	databaseURL := os.Getenv("APP_DATABASE_URL")
	email := strings.ToLower(strings.TrimSpace(os.Getenv("AUTH_BOOTSTRAP_EMAIL")))
	password := os.Getenv("AUTH_BOOTSTRAP_PASSWORD")
	defer os.Unsetenv("AUTH_BOOTSTRAP_PASSWORD")
	if databaseURL == "" || !strings.Contains(email, "@") || password == "" {
		log.Fatal("APP_DATABASE_URL, AUTH_BOOTSTRAP_EMAIL and AUTH_BOOTSTRAP_PASSWORD are required")
	}
	hash, err := walletauth.HashPassword(password)
	if err != nil {
		log.Fatalf("password policy: %v", err)
	}
	var idBytes [16]byte
	if _, err := rand.Read(idBytes[:]); err != nil {
		log.Fatal(err)
	}
	id := hex.EncodeToString(idBytes[:])
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, databaseURL)
	if err != nil {
		log.Fatalf("database: %v", err)
	}
	defer pool.Close()
	tx, err := pool.Begin(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err = tx.Exec(ctx, "SELECT pg_advisory_xact_lock(8812042601)"); err != nil {
		log.Fatal(err)
	}
	var count int
	if err = tx.QueryRow(ctx, "SELECT count(*) FROM wallet_users").Scan(&count); err != nil {
		log.Fatalf("identity migration must be applied first: %v", err)
	}
	if count != 0 {
		log.Fatal("bootstrap refused: wallet_users is not empty")
	}
	_, err = tx.Exec(ctx, "INSERT INTO wallet_users(id,email,password_hash,role,status) VALUES($1,$2,$3,'admin','active')", id, email, hash)
	if err != nil {
		log.Fatalf("create bootstrap admin: %v", err)
	}
	if _, err = tx.Exec(ctx, "INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id) VALUES($1,'admin.bootstrap','user',$1)", id); err != nil {
		log.Fatalf("record bootstrap audit: %v", err)
	}
	if err = tx.Commit(ctx); err != nil {
		log.Fatal(err)
	}
	fmt.Printf("Created initial admin account %s (%s)\n", email, id)
}
