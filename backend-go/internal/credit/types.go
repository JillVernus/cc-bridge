package credit

import (
	"errors"
	"time"
)

const (
	TransactionTypeGrant = "grant"
	TransactionTypeDebit = "debit"
)

var (
	ErrInsufficientCredit         = errors.New("insufficient credit")
	ErrInvalidAmount              = errors.New("credit amount must be positive")
	ErrRemarkRequired             = errors.New("credit remark is required")
	ErrDuplicateDebit             = errors.New("credit debit already recorded")
	ErrSourceRequestLogIDRequired = errors.New("credit debit source request log id is required")
)

type Account struct {
	UserID    string    `json:"userId"`
	Balance   float64   `json:"balance"`
	Unlimited bool      `json:"unlimited,omitempty"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

type Transaction struct {
	ID                       string    `json:"id"`
	UserID                   string    `json:"userId"`
	Username                 string    `json:"username,omitempty"`
	Type                     string    `json:"type"`
	Amount                   float64   `json:"amount"`
	BalanceBefore            float64   `json:"balanceBefore"`
	BalanceAfter             float64   `json:"balanceAfter"`
	ActorUserID              string    `json:"actorUserId,omitempty"`
	ActorUsername            string    `json:"actorUsername,omitempty"`
	SourceRequestLogID       string    `json:"sourceRequestLogId,omitempty"`
	Remark                   string    `json:"remark,omitempty"`
	Model                    string    `json:"model,omitempty"`
	Endpoint                 string    `json:"-"`
	ProviderName             string    `json:"-"`
	ClientID                 string    `json:"-"` // of the request
	InputTokens              int       `json:"inputTokens"`
	OutputTokens             int       `json:"outputTokens"`
	CacheCreationInputTokens int       `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int       `json:"cacheReadInputTokens"`
	InputCost                float64   `json:"inputCost"`
	OutputCost               float64   `json:"outputCost"`
	CacheCreationCost        float64   `json:"cacheCreationCost"`
	CacheReadCost            float64   `json:"cacheReadCost"`
	PricedByTargetModel      bool      `json:"pricedByTargetModel,omitempty"`
	RequestTime              time.Time `json:"requestTime,omitempty"`
	CreatedAt                time.Time `json:"createdAt"`
}

type GrantInput struct {
	UserID      string
	ActorUserID string
	Amount      float64
	Remark      string
}

type DebitInput struct {
	UserID             string
	Amount             float64
	SourceRequestLogID string
}

type TransactionFilter struct {
	UserID string
	Type   string
	Limit  int
	Offset int
}

type Summary struct {
	Account      Account       `json:"account"`
	Transactions []Transaction `json:"transactions"`
	Total        int64         `json:"total"`
	HasMore      bool          `json:"hasMore"`
}
