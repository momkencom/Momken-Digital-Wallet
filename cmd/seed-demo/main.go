package main

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"log"
	"os"
	"strings"
	"time"

	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/auth"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

type demoAccount struct {
	name  string
	phone string
}

func main() {
	if os.Getenv("APP_ENV") != "development" || os.Getenv("DEMO_SEED_ENABLED") != "true" {
		log.Fatal("refusing to seed: set APP_ENV=development and DEMO_SEED_ENABLED=true")
	}
	dsn := strings.TrimSpace(os.Getenv("APP_DATABASE_URL"))
	if dsn == "" {
		log.Fatal("APP_DATABASE_URL is required")
	}
	prefix := strings.TrimSpace(os.Getenv("DEMO_PHONE_PREFIX"))
	if prefix == "" {
		prefix = "77700000"
	}
	if len(prefix) != 8 || prefix[0] != '7' {
		log.Fatal("DEMO_PHONE_PREFIX must be exactly 8 digits and start with 7")
	}
	for _, r := range prefix {
		if r < '0' || r > '9' {
			log.Fatal("DEMO_PHONE_PREFIX must contain only digits")
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	pool, err := pgxpool.New(ctx, dsn)
	if err != nil {
		log.Fatalf("connect database: %v", err)
	}
	defer pool.Close()

	tx, err := pool.Begin(ctx)
	if err != nil {
		log.Fatal(err)
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "SELECT pg_advisory_xact_lock(8812042610)"); err != nil {
		log.Fatal(err)
	}

	accounts := []demoAccount{
		{name: "Momken Demo Customer One", phone: prefix + "1"},
		{name: "Momken Demo Customer Two", phone: prefix + "2"},
		{name: "Momken Demo Customer Three", phone: prefix + "3"},
	}
	type createdAccount struct {
		demoAccount
		accountNumber string
		password      string
	}
	created := make([]createdAccount, 0, len(accounts))
	for _, account := range accounts {
		var existing string
		err := tx.QueryRow(ctx, "SELECT id FROM wallet_users WHERE phone_e164=$1", "+967"+account.phone).Scan(&existing)
		if err == nil {
			log.Fatalf("refusing to overwrite existing account for phone +967%s", account.phone)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			log.Fatalf("check demo phone +967%s: %v", account.phone, err)
		}

		idBytes := make([]byte, 18)
		if _, err := rand.Read(idBytes); err != nil {
			log.Fatal(err)
		}
		passwordBytes := make([]byte, 24)
		if _, err := rand.Read(passwordBytes); err != nil {
			log.Fatal(err)
		}
		password := base64.RawURLEncoding.EncodeToString(passwordBytes)
		hash, err := auth.HashPassword(password)
		if err != nil {
			log.Fatalf("hash demo password: %v", err)
		}
		var accountNumber string
		err = tx.QueryRow(ctx, `INSERT INTO wallet_users
			(id,email,password_hash,role,status,created_at,display_name,phone_e164,phone_verified_at)
			VALUES($1,NULL,$2,'customer','active',now(),$3,$4,now())
			RETURNING account_number`,
			hex.EncodeToString(idBytes), hash, account.name, "+967"+account.phone,
		).Scan(&accountNumber)
		if err != nil {
			log.Fatalf("create demo customer +967%s: %v", account.phone, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO wallet_security_audit(actor_user_id,action,target_type,target_id)
			VALUES((SELECT id FROM wallet_users WHERE phone_e164=$1),'demo.customer.seeded','user',
			       (SELECT id FROM wallet_users WHERE phone_e164=$1))`, "+967"+account.phone); err != nil {
			log.Fatalf("audit demo customer +967%s: %v", account.phone, err)
		}
		created = append(created, createdAccount{demoAccount: account, accountNumber: accountNumber, password: password})
	}
	if err := tx.Commit(ctx); err != nil {
		log.Fatalf("commit demo seed: %v", err)
	}
	fmt.Println("DEVELOPMENT DEMO ACCOUNTS (passwords are shown once; save them securely)")
	for _, account := range created {
		fmt.Printf("name=%q phone=+967%s account_number=%s password=%s role=customer verified=true\n",
			account.name, account.phone, account.accountNumber, account.password)
	}
	fmt.Println("No wallets or balances were created. These accounts cannot move money until separately provisioned and governed.")
}
