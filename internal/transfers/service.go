package transfers

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	blnkgo "github.com/blnkfinance/blnk-go"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/fees"
	"github.com/dawoodalbarakani/Momken-Digital-Wallet/internal/ledger"
)

var (
	ErrInvalidTransfer     = errors.New("invalid wallet transfer")
	ErrUnauthorized        = errors.New("wallet transfer is not authorized")
	ErrIdempotencyConflict = errors.New("idempotency key was already used with a different request")
	ErrOutcomeUnknown      = errors.New("ledger outcome is unknown; retry with the same idempotency key")
)

const (
	StatusInitiating = "initiating"
	StatusPending    = "pending"
	StatusApplied    = "applied"
	StatusRejected   = "rejected"
	StatusUnknown    = "unknown"
)

type Request struct {
	ActorID             string
	IdempotencyKey      string
	SourceWalletID      string
	DestinationWalletID string
	Amount              *big.Int
	Currency            string
	Description         string
	ReferencePrefix     string
	ParentOperationID   string
	ApplyMerchantFee    bool
	LimitOperation      string
}

type Transfer struct {
	ID                        string
	ActorID                   string
	IdempotencyKey            string
	RequestFingerprint        string
	Reference                 string
	SourceWalletID            string
	DestinationWalletID       string
	SourceBalanceID           string
	DestinationBalanceID      string
	Amount                    string
	Precision                 int64
	CurrencyPolicyVersion     int64
	Currency                  string
	Description               string
	CreatedAt                 time.Time
	Status                    string
	BlnkTransactionID         string
	Direction                 string
	CounterpartyName          string
	CounterpartyAccountNumber string
	FeeAmount                 string
	MerchantNetAmount         string
	FeePolicyVersion          int64
	FeeBalanceID              string
	SourceLegs                []ledger.SourceLeg
}

type Store interface {
	Reserve(context.Context, Transfer) (Transfer, bool, error)
	Update(context.Context, string, string, string) error
	LockTransfer(context.Context, string) (func(), error)
}

type Ledger interface {
	CreateTransaction(ledger.TransactionRequest) (*blnkgo.Transaction, error)
	GetTransactionByReference(string) (*blnkgo.Transaction, error)
	CommitInflight(string, string) (*blnkgo.Transaction, error)
}

type Policy struct {
	Version      int64
	Currency     string
	Precision    int64
	MinAmount    *big.Int
	MaxAmount    *big.Int
	RoundingMode string
}

type LimitEnforcer interface {
	Reserve(context.Context, string, string, string, string, string) error
	MarkApplied(context.Context, string) error
	Release(context.Context, string) error
}

type PolicyProvider interface {
	ActivePolicy(context.Context, string) (Policy, error)
}

type MerchantFeePolicyProvider interface {
	ActivePolicy(context.Context, string) (fees.Policy, error)
}

type Authorizer interface {
	// ResolveBalances verifies actor ownership/control and returns trusted Blnk IDs.
	ResolveBalances(context.Context, string, string, string, string) (string, string, error)
}

type Service struct {
	store        Store
	ledger       Ledger
	authorizer   Authorizer
	policies     PolicyProvider
	merchantFees MerchantFeePolicyProvider
	limits       LimitEnforcer
}

func NewService(store Store, ledgerClient Ledger, authorizer Authorizer, policies PolicyProvider) *Service {
	return NewServiceWithMerchantFees(store, ledgerClient, authorizer, policies, nil)
}

func NewServiceWithMerchantFees(store Store, ledgerClient Ledger, authorizer Authorizer, policies PolicyProvider, merchantFees MerchantFeePolicyProvider) *Service {
	return NewServiceWithControls(store, ledgerClient, authorizer, policies, merchantFees, nil)
}

func NewServiceWithControls(store Store, ledgerClient Ledger, authorizer Authorizer, policies PolicyProvider, merchantFees MerchantFeePolicyProvider, limits LimitEnforcer) *Service {
	return &Service{store: store, ledger: ledgerClient, authorizer: authorizer, policies: policies, merchantFees: merchantFees, limits: limits}
}

func (s *Service) Transfer(ctx context.Context, req Request) (Transfer, error) {
	if s == nil || s.store == nil || s.ledger == nil || s.authorizer == nil || s.policies == nil {
		return Transfer{}, fmt.Errorf("%w: transfer service is not configured", ErrInvalidTransfer)
	}
	referencePrefix := req.ReferencePrefix
	if referencePrefix == "" {
		referencePrefix = "wallet_"
	}
	if referencePrefix != "wallet_" && referencePrefix != "purchase_refund_" {
		return Transfer{}, ErrInvalidTransfer
	}
	if (referencePrefix == "purchase_refund_" && strings.TrimSpace(req.ParentOperationID) == "") || (referencePrefix == "wallet_" && req.ParentOperationID != "") {
		return Transfer{}, ErrInvalidTransfer
	}
	if strings.TrimSpace(req.ActorID) == "" || strings.TrimSpace(req.IdempotencyKey) == "" ||
		req.IdempotencyKey != strings.TrimSpace(req.IdempotencyKey) ||
		strings.TrimSpace(req.SourceWalletID) == "" || strings.TrimSpace(req.DestinationWalletID) == "" ||
		req.SourceWalletID == req.DestinationWalletID || req.Amount == nil || req.Amount.Sign() <= 0 ||
		req.Currency != strings.TrimSpace(req.Currency) ||
		(req.Currency != "YER" && req.Currency != "SAR" && req.Currency != "USD") {
		return Transfer{}, ErrInvalidTransfer
	}
	policy, err := s.policies.ActivePolicy(ctx, req.Currency)
	if err != nil || policy.Version <= 0 || policy.Currency != req.Currency || policy.Precision <= 0 || policy.RoundingMode != "reject" || policy.MinAmount == nil || policy.MaxAmount == nil || policy.MinAmount.Sign() <= 0 || policy.MaxAmount.Cmp(policy.MinAmount) < 0 || req.Amount.Cmp(policy.MinAmount) < 0 || req.Amount.Cmp(policy.MaxAmount) > 0 {
		return Transfer{}, ErrInvalidTransfer
	}
	feeAmount, merchantNetAmount, feeBalanceID := "0", req.Amount.String(), ""
	feePolicyVersion := int64(0)
	if req.ApplyMerchantFee {
		if s.merchantFees == nil {
			return Transfer{}, ErrInvalidTransfer
		}
		feePolicy, feeErr := s.merchantFees.ActivePolicy(ctx, req.Currency)
		if feeErr != nil {
			return Transfer{}, ErrInvalidTransfer
		}
		feeQuote, quoteErr := fees.Calculate(req.Amount, req.Currency, feePolicy)
		if quoteErr != nil {
			return Transfer{}, ErrInvalidTransfer
		}
		feeAmount = feeQuote.FeeAmount.String()
		merchantNetAmount = feeQuote.MerchantNetAmount.String()
		feePolicyVersion = feeQuote.PolicyVersion
		if feeQuote.FeeAmount.Sign() > 0 {
			feeBalanceID = feeQuote.PlatformBalanceID
		}
	}
	sourceBalance, destinationBalance, err := s.authorizer.ResolveBalances(ctx, req.ActorID, req.SourceWalletID, req.DestinationWalletID, req.Currency)
	if err != nil {
		return Transfer{}, fmt.Errorf("%w: %v", ErrUnauthorized, err)
	}
	if strings.TrimSpace(sourceBalance) == "" || strings.TrimSpace(destinationBalance) == "" || sourceBalance == destinationBalance {
		return Transfer{}, ErrInvalidTransfer
	}
	if feeAmount != "0" && (feeBalanceID == "" || feeBalanceID == sourceBalance || feeBalanceID == destinationBalance) {
		return Transfer{}, ErrInvalidTransfer
	}

	fingerprint := fingerprint(req)
	id, err := randomID()
	if err != nil {
		return Transfer{}, fmt.Errorf("generate transfer ID: %w", err)
	}
	refID, err := randomID()
	if err != nil {
		return Transfer{}, fmt.Errorf("generate ledger reference: %w", err)
	}
	candidate := Transfer{
		ID: id, ActorID: req.ActorID, IdempotencyKey: req.IdempotencyKey,
		RequestFingerprint: fingerprint, Reference: referencePrefix + refID,
		SourceWalletID: req.SourceWalletID, DestinationWalletID: req.DestinationWalletID,
		SourceBalanceID: sourceBalance, DestinationBalanceID: destinationBalance,
		Amount: req.Amount.String(), Precision: policy.Precision, CurrencyPolicyVersion: policy.Version, Currency: req.Currency,
		Description: req.Description, Status: StatusInitiating,
		FeeAmount: feeAmount, MerchantNetAmount: merchantNetAmount, FeePolicyVersion: feePolicyVersion, FeeBalanceID: feeBalanceID,
	}
	reserved, created, err := s.store.Reserve(ctx, candidate)
	if err != nil {
		return Transfer{}, fmt.Errorf("reserve transfer: %w", err)
	}
	unlock, err := s.store.LockTransfer(ctx, reserved.ID)
	if err != nil {
		return Transfer{}, fmt.Errorf("lock transfer operation: %w", err)
	}
	defer unlock()
	// Re-read after acquiring the per-transfer lock. Reserve is idempotent and
	// returns the latest durable row without creating a second transfer.
	reserved, _, err = s.store.Reserve(ctx, candidate)
	if err != nil {
		return Transfer{}, fmt.Errorf("reload reserved transfer: %w", err)
	}
	created = created && reserved.Status == StatusInitiating
	if reserved.RequestFingerprint != fingerprint {
		return Transfer{}, ErrIdempotencyConflict
	}
	limitOperation := requestLimitOperation(req)
	if created {
		if err := s.reserveLimit(ctx, reserved, limitOperation); err != nil {
			if updateErr := s.store.Update(ctx, reserved.ID, StatusRejected, ""); updateErr != nil {
				return unknownTransfer(reserved), fmt.Errorf("reject transfer after limit denial: %w", updateErr)
			}
			reserved.Status = StatusRejected
			return reserved, err
		}
	}
	if !created {
		switch reserved.Status {
		case StatusPending:
			if err := s.reserveLimit(ctx, reserved, limitOperation); err != nil {
				return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, err)
			}
			return reserved, nil
		case StatusApplied, StatusRejected:
			return reserved, nil
		case StatusInitiating:
			txn, lookupErr := s.ledger.GetTransactionByReference(reserved.Reference)
			if lookupErr != nil {
				if limitErr := s.reserveLimit(ctx, reserved, limitOperation); limitErr != nil {
					return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, limitErr)
				}
				return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, lookupErr)
			}
			if txn == nil {
				if limitErr := s.reserveLimit(ctx, reserved, limitOperation); limitErr != nil {
					return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, limitErr)
				}
				// The reservation exists but no ledger transaction does. Since this
				// caller owns the transfer lock, it can safely become the creator;
				// the original reserver will observe the durable result afterwards.
				created = true
				break
			}
			if strings.EqualFold(string(txn.Status), "INFLIGHT") {
				if limitErr := s.reserveLimit(ctx, reserved, limitOperation); limitErr != nil {
					return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, limitErr)
				}
				return s.commitHeldTransfer(ctx, reserved, txn)
			}
			if strings.EqualFold(string(txn.Status), "QUEUED") {
				if limitErr := s.reserveLimit(ctx, reserved, limitOperation); limitErr != nil {
					return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, limitErr)
				}
				_ = s.store.Update(ctx, reserved.ID, StatusUnknown, txn.TransactionID)
				return unknownTransfer(reserved), ErrOutcomeUnknown
			}
			return s.persistLedgerResult(ctx, reserved, txn)
		case StatusUnknown:
			committed, commitLookupErr := s.ledger.GetTransactionByReference(reserved.Reference + "_commit")
			if commitLookupErr == nil && committed != nil && strings.EqualFold(string(committed.Status), "APPLIED") {
				return s.persistLedgerResult(ctx, reserved, committed)
			}
			txn, lookupErr := s.ledger.GetTransactionByReference(reserved.Reference)
			if lookupErr != nil || txn == nil {
				if limitErr := s.reserveLimit(ctx, reserved, limitOperation); limitErr != nil {
					return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, limitErr)
				}
				return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, lookupErr)
			}
			if strings.EqualFold(string(txn.Status), "INFLIGHT") {
				if limitErr := s.reserveLimit(ctx, reserved, limitOperation); limitErr != nil {
					return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, limitErr)
				}
				return s.commitHeldTransfer(ctx, reserved, txn)
			}
			if strings.EqualFold(string(txn.Status), "QUEUED") {
				if limitErr := s.reserveLimit(ctx, reserved, limitOperation); limitErr != nil {
					return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, limitErr)
				}
				_ = s.store.Update(ctx, reserved.ID, StatusUnknown, txn.TransactionID)
				return unknownTransfer(reserved), ErrOutcomeUnknown
			}
			return s.persistLedgerResult(ctx, reserved, txn)
		default:
			return reserved, nil
		}
	}

	expiresAt := time.Now().UTC().Add(15 * time.Minute)
	metadata := transactionMetadata(referencePrefix, reserved.ID, req.ParentOperationID, reserved.CurrencyPolicyVersion)
	ledgerRequest := ledger.TransactionRequest{
		PreciseAmount: new(big.Int).Set(req.Amount), Precision: reserved.Precision,
		Currency: reserved.Currency, Reference: reserved.Reference,
		Source: reserved.SourceBalanceID, Destination: reserved.DestinationBalanceID, Description: reserved.Description,
		MetaData: metadata, InflightExpiryDate: &expiresAt,
	}
	if len(reserved.SourceLegs) > 0 {
		total := new(big.Int)
		seenSources := make(map[string]struct{}, len(reserved.SourceLegs))
		for _, leg := range reserved.SourceLegs {
			if leg.PreciseAmount == nil || leg.PreciseAmount.Sign() <= 0 || leg.BalanceID == "" ||
				leg.BalanceID == reserved.DestinationBalanceID {
				return Transfer{}, ErrInvalidTransfer
			}
			if _, duplicate := seenSources[leg.BalanceID]; duplicate {
				return Transfer{}, ErrInvalidTransfer
			}
			seenSources[leg.BalanceID] = struct{}{}
			total.Add(total, leg.PreciseAmount)
		}
		gross, ok := new(big.Int).SetString(reserved.Amount, 10)
		if !ok || total.Cmp(gross) != 0 || len(reserved.SourceLegs) < 1 {
			return Transfer{}, ErrInvalidTransfer
		}
		if len(reserved.SourceLegs) == 1 {
			ledgerRequest.Source = reserved.SourceLegs[0].BalanceID
		} else {
			ledgerRequest.Source = ""
			ledgerRequest.Sources = append([]ledger.SourceLeg(nil), reserved.SourceLegs...)
		}
		metadata["refund_fee_amount"] = reserved.FeeAmount
		metadata["refund_merchant_net_amount"] = reserved.MerchantNetAmount
		metadata["merchant_fee_policy_version"] = reserved.FeePolicyVersion
	} else if reserved.FeeAmount != "" && reserved.FeeAmount != "0" {
		fee, feeOK := new(big.Int).SetString(reserved.FeeAmount, 10)
		net, netOK := new(big.Int).SetString(reserved.MerchantNetAmount, 10)
		gross, grossOK := new(big.Int).SetString(reserved.Amount, 10)
		if !feeOK || !netOK || !grossOK || fee.Sign() <= 0 || net.Sign() <= 0 ||
			new(big.Int).Add(new(big.Int).Set(fee), net).Cmp(gross) != 0 ||
			reserved.FeeBalanceID == "" || reserved.FeePolicyVersion <= 0 ||
			reserved.FeeBalanceID == reserved.SourceBalanceID || reserved.FeeBalanceID == reserved.DestinationBalanceID {
			return Transfer{}, ErrInvalidTransfer
		}
		ledgerRequest.Destination = ""
		ledgerRequest.Destinations = []ledger.DestinationLeg{
			{BalanceID: reserved.DestinationBalanceID, PreciseAmount: net},
			{BalanceID: reserved.FeeBalanceID, PreciseAmount: fee},
		}
		metadata["merchant_fee_amount"] = fee.String()
		metadata["merchant_net_amount"] = net.String()
		metadata["merchant_fee_policy_version"] = reserved.FeePolicyVersion
	}
	txn, err := s.ledger.CreateTransaction(ledgerRequest)
	if err != nil {
		txn, err = s.ledger.GetTransactionByReference(reserved.Reference)
		if err != nil || txn == nil {
			_ = s.store.Update(ctx, reserved.ID, StatusUnknown, "")
			return unknownTransfer(reserved), fmt.Errorf("%w: %v", ErrOutcomeUnknown, err)
		}
	}
	if txn == nil {
		_ = s.store.Update(ctx, reserved.ID, StatusUnknown, "")
		return unknownTransfer(reserved), ErrOutcomeUnknown
	}
	if strings.EqualFold(string(txn.Status), "INFLIGHT") {
		return s.commitHeldTransfer(ctx, reserved, txn)
	}
	if strings.EqualFold(string(txn.Status), "QUEUED") {
		_ = s.store.Update(ctx, reserved.ID, StatusUnknown, txn.TransactionID)
		return unknownTransfer(reserved), ErrOutcomeUnknown
	}
	return s.persistLedgerResult(ctx, reserved, txn)
}

func (s *Service) commitHeldTransfer(ctx context.Context, transfer Transfer, held *blnkgo.Transaction) (Transfer, error) {
	if strings.TrimSpace(held.TransactionID) == "" {
		_ = s.store.Update(ctx, transfer.ID, StatusUnknown, "")
		return unknownTransfer(transfer), ErrOutcomeUnknown
	}
	committed, err := s.ledger.CommitInflight(held.TransactionID, transfer.Reference+"_commit")
	if err != nil || committed == nil {
		latest, lookupErr := s.ledger.GetTransactionByReference(transfer.Reference + "_commit")
		if lookupErr == nil && latest != nil && strings.EqualFold(string(latest.Status), "APPLIED") {
			return s.persistLedgerResult(ctx, transfer, latest)
		}
		latest, lookupErr = s.ledger.GetTransactionByReference(transfer.Reference)
		if lookupErr == nil && latest != nil && strings.EqualFold(string(latest.Status), "APPLIED") {
			return s.persistLedgerResult(ctx, transfer, latest)
		}
		_ = s.store.Update(ctx, transfer.ID, StatusUnknown, held.TransactionID)
		transfer.BlnkTransactionID = held.TransactionID
		return unknownTransfer(transfer), fmt.Errorf("%w: commit result requires reconciliation", ErrOutcomeUnknown)
	}
	status := strings.ToUpper(string(committed.Status))
	if status != "APPLIED" && status != "REJECTED" && status != "VOID" {
		_ = s.store.Update(ctx, transfer.ID, StatusUnknown, committed.TransactionID)
		return unknownTransfer(transfer), ErrOutcomeUnknown
	}
	return s.persistLedgerResult(ctx, transfer, committed)
}

func (s *Service) persistLedgerResult(ctx context.Context, transfer Transfer, txn *blnkgo.Transaction) (Transfer, error) {
	status := mapLedgerStatus(string(txn.Status))
	if err := s.store.Update(ctx, transfer.ID, status, txn.TransactionID); err != nil {
		transfer.Status = StatusUnknown
		return transfer, fmt.Errorf("persist ledger result: %w", err)
	}
	transfer.Status, transfer.BlnkTransactionID = status, txn.TransactionID
	if s.limits != nil {
		switch status {
		case StatusApplied:
			if err := s.limits.MarkApplied(ctx, transfer.ID); err != nil {
				return transfer, fmt.Errorf("mark transaction limit reservation applied: %w", err)
			}
		case StatusRejected:
			if err := s.limits.Release(ctx, transfer.ID); err != nil {
				return transfer, fmt.Errorf("release rejected transaction limit reservation: %w", err)
			}
		}
	}
	return transfer, nil
}

func (s *Service) reserveLimit(ctx context.Context, transfer Transfer, operation string) error {
	if s.limits == nil {
		return nil
	}
	return s.limits.Reserve(ctx, transfer.ActorID, transfer.ID, operation, transfer.Amount, transfer.Currency)
}

func requestLimitOperation(req Request) string {
	if req.LimitOperation != "" {
		return req.LimitOperation
	}
	if req.ReferencePrefix == "purchase_refund_" {
		return "merchant_refund"
	}
	if req.ApplyMerchantFee {
		return "merchant_purchase"
	}
	return "wallet_transfer"
}

func unknownTransfer(transfer Transfer) Transfer {
	transfer.Status = StatusUnknown
	return transfer
}

func mapLedgerStatus(status string) string {
	switch strings.ToUpper(status) {
	case "APPLIED":
		return StatusApplied
	case "REJECTED", "VOID":
		return StatusRejected
	case "INFLIGHT":
		return StatusPending
	default:
		return StatusUnknown
	}
}
func transactionMetadata(referencePrefix, operationID, parentOperationID string, policyVersion int64) blnkgo.MetaData {
	metadata := blnkgo.MetaData{"currency_policy_version": policyVersion}
	if referencePrefix == "purchase_refund_" {
		metadata["momken_purchase_refund_id"] = operationID
		metadata["momken_purchase_id"] = parentOperationID
	} else {
		metadata["momken_transfer_id"] = operationID
	}
	return metadata
}

func fingerprint(req Request) string {
	raw := strings.Join([]string{req.ActorID, req.SourceWalletID, req.DestinationWalletID, req.Amount.String(), req.Currency, req.Description, fmt.Sprintf("merchant_fee=%t", req.ApplyMerchantFee), requestLimitOperation(req)}, "\x00")
	if req.ReferencePrefix != "" && req.ReferencePrefix != "wallet_" {
		raw += "\x00" + req.ReferencePrefix + "\x00" + req.ParentOperationID
	}
	sum := sha256.Sum256([]byte(raw))
	return hex.EncodeToString(sum[:])
}
func randomID() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}
