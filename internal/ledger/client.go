package ledger

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	blnkgo "github.com/blnkfinance/blnk-go"
)

var ErrInvalidRequest = errors.New("invalid ledger request")
var ErrTransactionNotFound = errors.New("Blnk transaction not found")

type Client struct {
	sdk        *blnkgo.Client
	baseURL    *url.URL
	apiKey     string
	httpClient *http.Client
}

type DestinationLeg struct {
	BalanceID     string
	PreciseAmount *big.Int
}

type SourceLeg struct {
	BalanceID     string
	PreciseAmount *big.Int
}

type TransactionRequest struct {
	PreciseAmount      *big.Int
	Precision          int64
	Currency           string
	Reference          string
	Source             string
	Sources            []SourceLeg
	Destination        string
	Destinations       []DestinationLeg
	Description        string
	MetaData           blnkgo.MetaData
	InflightExpiryDate *time.Time
}

func NewClient(baseURL *url.URL, apiKey string) (*Client, error) {
	if baseURL == nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Host == "" || baseURL.User != nil || baseURL.RawQuery != "" || baseURL.Fragment != "" {
		return nil, fmt.Errorf("%w: Blnk base URL must be an absolute HTTP(S) URL", ErrInvalidRequest)
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("%w: scoped Blnk API key is required", ErrInvalidRequest)
	}
	key := strings.TrimSpace(apiKey)
	base := *baseURL
	sdk := blnkgo.NewClient(&base, &key, blnkgo.WithTimeout(8*time.Second), blnkgo.WithRetry(1))
	return &Client{sdk: sdk, baseURL: &base, apiKey: key, httpClient: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}, nil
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

func (c *Client) CreateIdentityForPhone(userID, phoneE164 string) (string, error) {
	if c == nil || c.sdk == nil {
		return "", fmt.Errorf("%w: Blnk client is not configured", ErrInvalidRequest)
	}
	if strings.TrimSpace(userID) == "" || userID != strings.TrimSpace(userID) ||
		!regexp.MustCompile(`^\\+9677[0-9]{8}package ledger

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strings"
	"time"

	blnkgo "github.com/blnkfinance/blnk-go"
)

var ErrInvalidRequest = errors.New("invalid ledger request")
var ErrTransactionNotFound = errors.New("Blnk transaction not found")

type Client struct {
	sdk        *blnkgo.Client
	baseURL    *url.URL
	apiKey     string
	httpClient *http.Client
}

type DestinationLeg struct {
	BalanceID     string
	PreciseAmount *big.Int
}

type SourceLeg struct {
	BalanceID     string
	PreciseAmount *big.Int
}

type TransactionRequest struct {
	PreciseAmount      *big.Int
	Precision          int64
	Currency           string
	Reference          string
	Source             string
	Sources            []SourceLeg
	Destination        string
	Destinations       []DestinationLeg
	Description        string
	MetaData           blnkgo.MetaData
	InflightExpiryDate *time.Time
}

func NewClient(baseURL *url.URL, apiKey string) (*Client, error) {
	if baseURL == nil || (baseURL.Scheme != "http" && baseURL.Scheme != "https") || baseURL.Host == "" || baseURL.User != nil || baseURL.RawQuery != "" || baseURL.Fragment != "" {
		return nil, fmt.Errorf("%w: Blnk base URL must be an absolute HTTP(S) URL", ErrInvalidRequest)
	}
	if strings.TrimSpace(apiKey) == "" {
		return nil, fmt.Errorf("%w: scoped Blnk API key is required", ErrInvalidRequest)
	}
	key := strings.TrimSpace(apiKey)
	base := *baseURL
	sdk := blnkgo.NewClient(&base, &key, blnkgo.WithTimeout(8*time.Second), blnkgo.WithRetry(1))
	return &Client{sdk: sdk, baseURL: &base, apiKey: key, httpClient: &http.Client{Timeout: 8 * time.Second, CheckRedirect: func(_ *http.Request, _ []*http.Request) error { return http.ErrUseLastResponse }}}, nil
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

).MatchString(phoneE164) {
		return "", fmt.Errorf("%w: stable user reference and verified Yemen phone are required", ErrInvalidRequest)
	}
	identity, _, err := c.sdk.Identity.Create(blnkgo.Identity{
		IdentityType: blnkgo.Individual,
		PhoneNumber:  phoneE164,
		Category:     "customer",
		MetaData:     blnkgo.MetaData{"momken_user_id": userID},
	})
	if err != nil {
		return "", fmt.Errorf("create Blnk phone identity: %w", err)
	}
	if identity == nil || strings.TrimSpace(identity.IdentityId) == "" {
		return "", fmt.Errorf("create Blnk phone identity: empty identity ID in response")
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
	var sources []blnkgo.Source
	var destinations []blnkgo.Source
	switch {
	case len(input.Sources) > 0:
		if input.Source != "" || input.Destination == "" || input.Destination != strings.TrimSpace(input.Destination) || len(input.Sources) < 2 || len(input.Destinations) > 0 {
			return nil, fmt.Errorf("%w: multi-source transactions require one destination and at least two sources", ErrInvalidRequest)
		}
		seen := make(map[string]struct{}, len(input.Sources))
		total := new(big.Int)
		sources = make([]blnkgo.Source, 0, len(input.Sources))
		for _, leg := range input.Sources {
			if leg.BalanceID == "" || leg.BalanceID != strings.TrimSpace(leg.BalanceID) ||
				leg.BalanceID == input.Destination || leg.PreciseAmount == nil || leg.PreciseAmount.Sign() <= 0 {
				return nil, fmt.Errorf("%w: split source must have a unique balance and positive exact amount", ErrInvalidRequest)
			}
			if _, duplicate := seen[leg.BalanceID]; duplicate {
				return nil, fmt.Errorf("%w: duplicate split source", ErrInvalidRequest)
			}
			seen[leg.BalanceID] = struct{}{}
			total.Add(total, leg.PreciseAmount)
			sources = append(sources, blnkgo.Source{Identifier: leg.BalanceID, PreciseDistribution: leg.PreciseAmount.String()})
		}
		if total.Cmp(input.PreciseAmount) != 0 {
			return nil, fmt.Errorf("%w: split source amounts must sum exactly to the transaction amount", ErrInvalidRequest)
		}
	case len(input.Destinations) > 0:
		if input.Source == "" || input.Source != strings.TrimSpace(input.Source) || input.Destination != "" || len(input.Destinations) < 2 {
			return nil, fmt.Errorf("%w: split destinations require one source and at least two destinations", ErrInvalidRequest)
		}
		seen := make(map[string]struct{}, len(input.Destinations))
		total := new(big.Int)
		destinations = make([]blnkgo.Source, 0, len(input.Destinations))
		for _, leg := range input.Destinations {
			if leg.BalanceID == "" || leg.BalanceID != strings.TrimSpace(leg.BalanceID) ||
				leg.BalanceID == input.Source || leg.PreciseAmount == nil || leg.PreciseAmount.Sign() <= 0 {
				return nil, fmt.Errorf("%w: split destination must have a unique balance and positive exact amount", ErrInvalidRequest)
			}
			if _, duplicate := seen[leg.BalanceID]; duplicate {
				return nil, fmt.Errorf("%w: duplicate split destination", ErrInvalidRequest)
			}
			seen[leg.BalanceID] = struct{}{}
			total.Add(total, leg.PreciseAmount)
			destinations = append(destinations, blnkgo.Source{Identifier: leg.BalanceID, PreciseDistribution: leg.PreciseAmount.String()})
		}
		if total.Cmp(input.PreciseAmount) != 0 {
			return nil, fmt.Errorf("%w: split destination amounts must sum exactly to the transaction amount", ErrInvalidRequest)
		}
	default:
		if strings.TrimSpace(input.Source) == "" || input.Source != strings.TrimSpace(input.Source) ||
			strings.TrimSpace(input.Destination) == "" || input.Destination != strings.TrimSpace(input.Destination) ||
			input.Source == input.Destination {
			return nil, fmt.Errorf("%w: source and destination must be different non-empty balances", ErrInvalidRequest)
		}
	}

	amount := new(big.Int).Set(input.PreciseAmount)
	transaction, _, err := c.sdk.Transaction.Create(blnkgo.CreateTransactionRequest{
		ParentTransaction: blnkgo.ParentTransaction{
			PreciseAmount: amount,
			Precision:     input.Precision,
			Currency:      input.Currency,
			Reference:     input.Reference,
			Source:        input.Source,
			Sources:       sources,
			Destination:   input.Destination,
			Destinations:  destinations,
			Atomic:        len(sources) > 0 || len(destinations) > 0,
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
	transaction, response, err := c.sdk.Transaction.GetByReference(reference)
	if err != nil {
		if response != nil && response.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("%w: %s", ErrTransactionNotFound, reference)
		}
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

type TransactionSnapshot struct {
	Reference           string
	ParentTransactionID string
	PreciseAmount       string
	Precision           int
	Currency            string
	Source              string
	Destination         string
	Description         string
	Status              string
	CreatedAt           time.Time
}

// ListTransactionsForBalance uses Blnk's database filter endpoint so statement
// pagination is scoped to a wallet rather than scanning unrelated ledger rows.
// The response is decoded from raw JSON to preserve arbitrary-precision amounts.
func (c *Client) ListTransactionsForBalance(balanceID string, limit, offset int, from, to time.Time) ([]TransactionSnapshot, int64, error) {
	if c == nil || c.sdk == nil || c.baseURL == nil || c.httpClient == nil ||
		strings.TrimSpace(balanceID) == "" || balanceID != strings.TrimSpace(balanceID) ||
		limit < 1 || limit > 100 || offset < 0 || offset > 1000 {
		return nil, 0, fmt.Errorf("%w: invalid wallet transaction page request", ErrInvalidRequest)
	}
	rawTarget := minInt((offset+limit)*2, 2200)
	debits, debitCount, err := c.listAppliedBalanceSide(balanceID, "source", rawTarget, from, to)
	if err != nil {
		return nil, 0, err
	}
	credits, creditCount, err := c.listAppliedBalanceSide(balanceID, "destination", rawTarget, from, to)
	if err != nil {
		return nil, 0, err
	}
	items := append(debits, credits...)
	seenReferences := make(map[string]struct{}, len(items))
	for _, item := range items {
		if _, exists := seenReferences[item.Reference]; exists {
			return nil, 0, errors.New("Blnk returned a duplicate transaction in both wallet directions")
		}
		seenReferences[item.Reference] = struct{}{}
	}

	grouped := make([]TransactionSnapshot, 0, len(items))
	groupIndexes := make(map[string]int, len(items))
	for _, item := range items {
		if item.ParentTransactionID == "" {
			grouped = append(grouped, item)
			continue
		}
		direction := ""
		switch {
		case item.Source == balanceID && item.Destination != balanceID:
			direction = "debit"
		case item.Destination == balanceID && item.Source != balanceID:
			direction = "credit"
		default:
			return nil, 0, errors.New("Blnk returned a split leg outside the requested wallet")
		}
		key := item.ParentTransactionID + "\x00" + direction
		if index, exists := groupIndexes[key]; exists {
			current, ok := new(big.Int).SetString(grouped[index].PreciseAmount, 10)
			legAmount, legOK := new(big.Int).SetString(item.PreciseAmount, 10)
			if !ok || !legOK || legAmount.Sign() <= 0 {
				return nil, 0, errors.New("Blnk split legs contain an invalid precise amount")
			}
			current.Add(current, legAmount)
			grouped[index].PreciseAmount = current.String()
			if direction == "debit" && grouped[index].Destination != item.Destination {
				grouped[index].Destination = ""
			}
			if direction == "credit" && grouped[index].Source != item.Source {
				grouped[index].Source = ""
			}
			if item.CreatedAt.After(grouped[index].CreatedAt) {
				grouped[index].CreatedAt = item.CreatedAt
			}
			continue
		}
		groupIndexes[key] = len(grouped)
		grouped = append(grouped, item)
	}
	sort.Slice(grouped, func(i, j int) bool {
		if !grouped[i].CreatedAt.Equal(grouped[j].CreatedAt) {
			return grouped[i].CreatedAt.After(grouped[j].CreatedAt)
		}
		return grouped[i].Reference > grouped[j].Reference
	})
	rawTotal := debitCount + creditCount
	complete := int64(len(debits)) == debitCount && int64(len(credits)) == creditCount
	if len(grouped) < offset+limit && int64(len(items)) < rawTotal {
		return nil, 0, errors.New("Blnk split transaction scan did not cover the requested statement page")
	}
	total := int64(-1)
	if complete {
		total = int64(len(grouped))
	}
	if offset >= len(grouped) {
		return []TransactionSnapshot{}, total, nil
	}
	end := minInt(offset+limit, len(grouped))
	page := append([]TransactionSnapshot(nil), grouped[offset:end]...)
	return page, total, nil
}

func (c *Client) listAppliedBalanceSide(balanceID, field string, target int, from, to time.Time) ([]TransactionSnapshot, int64, error) {
	const pageSize = 100
	items := make([]TransactionSnapshot, 0, minInt(target, pageSize))
	var totalCount int64
	for offset := 0; offset < target; {
		limit := minInt(pageSize, target-offset)
		type filter struct {
			Field    string `json:"field"`
			Operator string `json:"operator"`
			Value    string `json:"value"`
		}
		filters := []filter{
			{Field: field, Operator: "eq", Value: balanceID},
			{Field: "status", Operator: "eq", Value: "APPLIED"},
		}
		if !from.IsZero() {
			filters = append(filters, filter{Field: "created_at", Operator: "gte", Value: from.UTC().Format(time.RFC3339Nano)})
		}
		if !to.IsZero() {
			filters = append(filters, filter{Field: "created_at", Operator: "lte", Value: to.UTC().Format(time.RFC3339Nano)})
		}
		payload := struct {
			LogicalOperator string   `json:"logical_operator"`
			Filters         []filter `json:"filters"`
			Limit           int      `json:"limit"`
			Offset          int      `json:"offset"`
			SortBy          string   `json:"sort_by"`
			SortOrder       string   `json:"sort_order"`
			IncludeCount    bool     `json:"include_count"`
		}{
			LogicalOperator: "and", Filters: filters,
			Limit: limit, Offset: offset, SortBy: "created_at", SortOrder: "desc", IncludeCount: true,
		}
		body, err := json.Marshal(payload)
		if err != nil {
			return nil, 0, fmt.Errorf("encode Blnk transaction filter: %w", err)
		}
		endpoint := *c.baseURL
		endpoint.Path = strings.TrimRight(endpoint.Path, "/") + "/transactions/filter"
		endpoint.RawPath = ""
		req, err := http.NewRequest(http.MethodPost, endpoint.String(), bytes.NewReader(body))
		if err != nil {
			return nil, 0, fmt.Errorf("build Blnk transaction filter request: %w", err)
		}
		req.Header.Set("X-Blnk-Key", c.apiKey)
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("Accept", "application/json")
		resp, err := c.httpClient.Do(req)
		if err != nil {
			return nil, 0, fmt.Errorf("request Blnk wallet transactions: %w", err)
		}
		var response struct {
			Data       []json.RawMessage `json:"data"`
			TotalCount *int64            `json:"total_count"`
		}
		decodeErr := json.NewDecoder(io.LimitReader(resp.Body, 8<<20)).Decode(&response)
		statusCode := resp.StatusCode
		_ = resp.Body.Close()
		if statusCode < http.StatusOK || statusCode >= http.StatusMultipleChoices {
			return nil, 0, fmt.Errorf("Blnk wallet transaction filter returned HTTP %d", statusCode)
		}
		if decodeErr != nil {
			return nil, 0, fmt.Errorf("decode Blnk wallet transaction page: %w", decodeErr)
		}
		if response.TotalCount == nil || *response.TotalCount < 0 || len(response.Data) > limit || int64(offset+len(response.Data)) > *response.TotalCount {
			return nil, 0, errors.New("Blnk wallet transaction page has invalid count or row bounds")
		}
		if offset == 0 {
			totalCount = *response.TotalCount
		} else if totalCount != *response.TotalCount {
			return nil, 0, errors.New("Blnk wallet transaction count changed during pagination")
		}
		for i, raw := range response.Data {
			var txn blnkgo.Transaction
			if err := json.Unmarshal(raw, &txn); err != nil {
				return nil, 0, fmt.Errorf("decode Blnk wallet transaction %d: %w", i, err)
			}
			balanceMatches := (field == "source" && txn.Source == balanceID) || (field == "destination" && txn.Destination == balanceID)
			if !balanceMatches || txn.Status != blnkgo.PryTransactionStatusApplied ||
				strings.TrimSpace(txn.Reference) == "" || txn.PreciseAmount == nil || txn.PreciseAmount.Sign() <= 0 ||
				txn.Precision <= 0 || strings.TrimSpace(txn.Currency) == "" || txn.CreatedAt.IsZero() {
				return nil, 0, fmt.Errorf("Blnk wallet transaction %d is missing required applied ledger fields", i)
			}
			reference := strings.TrimSuffix(txn.Reference, "_commit")
			if reference == "" {
				return nil, 0, fmt.Errorf("Blnk wallet transaction %d has an invalid reference", i)
			}
			items = append(items, TransactionSnapshot{
				Reference: reference, ParentTransactionID: txn.ParentTransactionID, PreciseAmount: txn.PreciseAmount.String(), Precision: int(txn.Precision),
				Currency: txn.Currency, Source: txn.Source, Destination: txn.Destination,
				Description: txn.Description, Status: string(txn.Status), CreatedAt: txn.CreatedAt,
			})
		}
		if len(response.Data) == 0 && int64(offset) < totalCount {
			return nil, 0, errors.New("Blnk wallet transaction page ended before its reported count")
		}
		offset += len(response.Data)
		if int64(offset) >= totalCount {
			break
		}
		if len(response.Data) < limit {
			return nil, 0, errors.New("Blnk wallet transaction page is incomplete")
		}
	}
	return items, totalCount, nil
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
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
