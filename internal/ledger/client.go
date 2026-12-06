package ledger

import (
	"errors"
	"fmt"
	"math/big"
	"net/url"
	"strings"
	"time"

	blnkgo "github.com/blnkfinance/blnk-go"
)

var ErrInvalidRequest = errors.New("invalid ledger request")

type Client struct {
	sdk *blnkgo.Client
}

type TransactionRequest struct {
	PreciseAmount      *big.Int
	Precision          int64
	Currency           string
	Reference          string
	Source             string
	Destination        string
	Description        string
	MetaData           blnkgo.MetaData
	InflightExpiryDate *time.Time
}

func NewClient(baseURL *url.URL, apiKey string) (*Client, error) {
	if baseURL == nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Host == "" {
		return nil, fmt.Errorf("%w: Blnk base URL must be an absolute HTTP(S) URL", ErrInvalidRequest)
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("%w: scoped Blnk API key is required", ErrInvalidRequest)
	}
	key := strings.TrimSpace(apiKey)
	sdk := blnkgo.NewClient(baseURL, &key, blnkgo.WithTimeout(8*time.Second), blnkgo.WithRetry(1))
	return &Client{sdk: sdk}, nil
}

func (c *Client) CreateIdentity(userID, email string) (string, error) {
	if c == nil || c.sdk == nil {
		return "", fmt.Errorf("%w: Blnk client is not configured", ErrInvalidRequest)
	}
	if strings.TrimSpace(userID) == "" || userID != strings.TrimSpace(userID) || strings.TrimSpace(email) == "" || email != strings.TrimSpace(email) {
		return "", fmt.Errorf("%w: stable user reference and email are required", ErrInvalidRequest)
	}
	identity, _, err := c.sdk.Identity.Create(blnkgo.Identity{
		IdentityType: blnkgo.Individual,
		EmailAddress: email,
		Category:     "customer",
		MetaData:     blnkgo.MetaData{"momken_user_id": userID},
	})
	if err != nil {
		return "", fmt.Errorf("create Blnk identity: %w", err)
	}
	if identity == nil || strings.TrimSpace(identity.IdentityId) == "" {
		return "", fmt.Errorf("create Blnk identity: empty identity ID in response")
	}
	return identity.IdentityId, nil
}

func (c *Client) CreateBalance(ledgerID, identityID, currency string) (string, error) {
	if c == nil || c.sdk == nil {
		return "", fmt.Errorf("%w: Blnk client is not configured", ErrInvalidRequest)
	}
	if strings.TrimSpace(ledgerID) == "" || ledgerID != strings.TrimSpace(ledgerID) ||
		strings.TrimSpace(identityID) == "" || identityID != strings.TrimSpace(identityID) ||
		(currency != "YER" && currency != "SAR" && currency != "USD") {
		return "", fmt.Errorf("%w: valid ledger, identity, and supported currency are required", ErrInvalidRequest)
	}
	balance, _, err := c.sdk.LedgerBalance.Create(blnkgo.CreateLedgerBalanceRequest{
		LedgerID:   ledgerID,
		IdentityID: identityID,
		Currency:   currency,
	})
	if err != nil {
		return "", fmt.Errorf("create Blnk balance: %w", err)
	}
	if balance == nil || strings.TrimSpace(balance.BalanceID) == "" {
		return "", fmt.Errorf("create Blnk balance: empty balance ID in response")
	}
	if balance.Currency != currency || balance.LedgerID != ledgerID || balance.IdentityID != identityID {
		return "", fmt.Errorf("create Blnk balance: response does not match requested ledger, identity, and currency")
	}
	if balance.Balance == nil || balance.Balance.Sign() != 0 {
		return "", fmt.Errorf("create Blnk balance: new wallet balance must be zero")
	}
	return balance.BalanceID, nil
}

func (c *Client) CreateTransaction(input TransactionRequest) (*blnkgo.Transaction, error) {
	if c == nil || c.sdk == nil {
		return nil, fmt.Errorf("%w: Blnk client is not configured", ErrInvalidRequest)
	}
	if input.PreciseAmount == nil || input.PreciseAmount.Sign() <= 0 {
		return nil, fmt.Errorf("%w: precise amount must be positive", ErrInvalidRequest)
	}
	if input.Precision <= 0 {
		return nil, fmt.Errorf("%w: precision must be positive", ErrInvalidRequest)
	}
	if currency := input.Currency; currency != strings.TrimSpace(currency) || len(currency) != 3 || currency != strings.ToUpper(currency) {
		return nil, fmt.Errorf("%w: currency must be a three-letter uppercase code", ErrInvalidRequest)
	}
	if strings.TrimSpace(input.Reference) == "" || input.Reference != strings.TrimSpace(input.Reference) {
		return nil, fmt.Errorf("%w: unique transaction reference is required", ErrInvalidRequest)
	}
	if strings.TrimSpace(input.Source) == "" || strings.TrimSpace(input.Destination) == "" || input.Source != strings.TrimSpace(input.Source) || input.Destination != strings.TrimSpace(input.Destination) || input.Source == input.Destination {
		return nil, fmt.Errorf("%w: source and destination must be different non-empty balances", ErrInvalidRequest)
	}

	amount := new(big.Int).Set(input.PreciseAmount)
	transaction, _, err := c.sdk.Transaction.Create(blnkgo.CreateTransactionRequest{
		ParentTransaction: blnkgo.ParentTransaction{
			PreciseAmount: amount,
			Precision:     input.Precision,
			Currency:      input.Currency,
			Reference:     input.Reference,
			Source:        input.Source,
			Destination:   input.Destination,
			Description:   input.Description,
			MetaData:      input.MetaData,
			SkipQueue:     true,
		},
		Inflight:           true,
		InflightExpiryDate: input.InflightExpiryDate,
		AllowOverdraft:     false,
	})
	if err != nil {
		return nil, fmt.Errorf("create Blnk transaction: %w", err)
	}
	return transaction, nil
}

func (c *Client) CommitInflight(transactionID, reference string) (*blnkgo.Transaction, error) {
	if c == nil || c.sdk == nil || strings.TrimSpace(transactionID) == "" || strings.TrimSpace(reference) == "" {
		return nil, fmt.Errorf("%w: transaction ID and commit reference are required", ErrInvalidRequest)
	}
	transaction, _, err := c.sdk.Transaction.Update(transactionID, blnkgo.UpdateStatus{
		Status: blnkgo.InflightStatusCommit, SkipQueue: true, Reference: reference,
	})
	if err != nil {
		return nil, fmt.Errorf("commit inflight transaction: %w", err)
	}
	return transaction, nil
}

func (c *Client) GetTransactionByReference(reference string) (*blnkgo.Transaction, error) {
	if c == nil || c.sdk == nil {
		return nil, fmt.Errorf("%w: Blnk client is not configured", ErrInvalidRequest)
	}
	if strings.TrimSpace(reference) == "" {
		return nil, fmt.Errorf("%w: transaction reference is required", ErrInvalidRequest)
	}
	transaction, _, err := c.sdk.Transaction.GetByReference(reference)
	if err != nil {
		return nil, fmt.Errorf("get Blnk transaction by reference: %w", err)
	}
	return transaction, nil
}

func (c *Client) GetBalance(balanceID string, withQueued bool) (*blnkgo.LedgerBalance, error) {
	if c == nil || c.sdk == nil {
		return nil, fmt.Errorf("%w: Blnk client is not configured", ErrInvalidRequest)
	}
	if strings.TrimSpace(balanceID) == "" {
		return nil, fmt.Errorf("%w: balance ID is required", ErrInvalidRequest)
	}
	balance, _, err := c.sdk.LedgerBalance.Get(balanceID, &blnkgo.GetBalanceRequest{WithQueued: withQueued})
	if err != nil {
		return nil, fmt.Errorf("get Blnk balance: %w", err)
	}
	return balance, nil
}

// GetBalanceSnapshot reads the authoritative Blnk balance in exact integer units.
func (c *Client) GetBalanceSnapshot(balanceID string) (*BalanceSnapshot, error) {
	balance, err := c.GetBalance(balanceID, false)
	if err != nil {
		return nil, err
	}
	if balance == nil || balance.Balance == nil || balance.Precision <= 0 || balance.Currency == "" {
		return nil, fmt.Errorf("get Blnk balance: incomplete balance response")
	}
	return &BalanceSnapshot{Amount: balance.Balance.String(), Precision: balance.Precision, Currency: balance.Currency}, nil
}

type BalanceSnapshot struct {
	Amount    string
	Precision int
	Currency  string
}

// ListTransactions reads a bounded, paginated transaction extract. Complete is
// true only when Blnk returns a short final page before the caller's hard cap.
// It never performs ledger writes.
func (c *Client) ListTransactions(pageSize, maxPages int) ([]blnkgo.Transaction, bool, error) {
	if c == nil || c.sdk == nil || pageSize < 1 || pageSize > 500 || maxPages < 1 || maxPages > 100 {
		return nil, false, fmt.Errorf("%w: invalid transaction extract bounds", ErrInvalidRequest)
	}
	items := make([]blnkgo.Transaction, 0, pageSize)
	for page := 0; page < maxPages; page++ {
		batch, _, err := c.sdk.Transaction.ListWithOptions(&blnkgo.ListOptions{Limit: pageSize, Offset: page * pageSize})
		if err != nil {
			return nil, false, fmt.Errorf("list Blnk transactions page %d: %w", page, err)
		}
		items = append(items, batch...)
		if len(batch) < pageSize {
			return items, true, nil
		}
	}
	return items, false, nil
}
