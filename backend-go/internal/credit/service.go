package credit

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/webauth"
)

var (
	ErrAdminRequired        = errors.New("credit grant requires admin actor")
	ErrInvalidCreditTarget  = errors.New("credit target must be an active normal user")
	ErrUserResolverRequired = errors.New("credit user resolver is required")
)

type UserResolver func(ctx context.Context, userID string) (*webauth.User, error)

type Service struct {
	store       *Store
	resolveUser UserResolver
}

type GrantCreditCommand struct {
	ActorUserID  string
	TargetUserID string
	TargetRole   string
	TargetStatus string
	Amount       float64
	Remark       string
}

type requestLogDebitSource struct {
	id          string
	price       float64
	ownerUserID string
}

func NewService(store *Store, resolver UserResolver) *Service {
	return &Service{store: store, resolveUser: resolver}
}

func (s *Service) ResolveUser(ctx context.Context, userID string) (*webauth.User, error) {
	if s.resolveUser == nil {
		return nil, ErrUserResolverRequired
	}
	return s.resolveUser(ctx, userID)
}

func (s *Service) GetAccount(ctx context.Context, userID string, role string) (*Account, error) {
	if role == webauth.RoleAdmin {
		return &Account{UserID: userID, Unlimited: true}, nil
	}
	return s.store.GetAccount(ctx, userID)
}

func (s *Service) GetSummary(ctx context.Context, userID string, role string) (*Summary, error) {
	account, err := s.GetAccount(ctx, userID, role)
	if err != nil {
		return nil, err
	}
	if role == webauth.RoleAdmin {
		return &Summary{Account: *account, Transactions: []Transaction{}}, nil
	}

	transactions, total, err := s.ListTransactions(ctx, TransactionFilter{UserID: userID, Limit: 50})
	if err != nil {
		return nil, err
	}
	return &Summary{
		Account:      *account,
		Transactions: transactions,
		Total:        total,
		HasMore:      total > int64(len(transactions)),
	}, nil
}

func (s *Service) ListTransactions(ctx context.Context, filter TransactionFilter) ([]Transaction, int64, error) {
	if filter.Limit <= 0 {
		filter.Limit = 50
	}
	if filter.Limit > 500 {
		filter.Limit = 500
	}
	if filter.Offset < 0 {
		filter.Offset = 0
	}
	return s.store.ListTransactions(ctx, filter)
}

func (s *Service) GrantCredit(ctx context.Context, cmd GrantCreditCommand) (*Transaction, *Account, error) {
	if cmd.Amount <= 0 {
		return nil, nil, ErrInvalidAmount
	}

	remark := strings.TrimSpace(cmd.Remark)
	if remark == "" {
		return nil, nil, ErrRemarkRequired
	}

	actor, err := s.ResolveUser(ctx, cmd.ActorUserID)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve credit grant actor: %w", err)
	}
	if actor.Role != webauth.RoleAdmin {
		return nil, nil, ErrAdminRequired
	}

	target, err := s.ResolveUser(ctx, cmd.TargetUserID)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve credit grant target: %w", err)
	}
	if target.Role != webauth.RoleUser || target.Status != webauth.UserStatusActive {
		return nil, nil, ErrInvalidCreditTarget
	}

	return s.store.Grant(ctx, GrantInput{
		UserID:      cmd.TargetUserID,
		ActorUserID: cmd.ActorUserID,
		Amount:      cmd.Amount,
		Remark:      remark,
	})
}

func (s *Service) CheckUserCanSpend(ctx context.Context, userID, role string) error {
	if role == webauth.RoleAdmin {
		return nil
	}

	account, err := s.store.GetAccount(ctx, userID)
	if err != nil {
		return err
	}
	if account.Balance <= 0 {
		return ErrInsufficientCredit
	}
	return nil
}

func (s *Service) DebitRequestLog(ctx context.Context, requestLogID string) error {
	source, err := s.readRequestLogDebitSource(ctx, requestLogID)
	if err != nil {
		return err
	}
	if source == nil {
		return nil
	}

	owner, err := s.ResolveUser(ctx, source.ownerUserID)
	if err != nil {
		return fmt.Errorf("resolve credit debit owner: %w", err)
	}
	if owner.Role == webauth.RoleAdmin {
		return nil
	}

	_, _, err = s.store.Debit(ctx, DebitInput{
		UserID:             owner.ID,
		Amount:             source.price,
		SourceRequestLogID: source.id,
	})
	return err
}

func (s *Service) readRequestLogDebitSource(ctx context.Context, requestLogID string) (*requestLogDebitSource, error) {
	var id string
	var price float64
	var apiKeyID sql.NullInt64
	err := s.store.db.QueryRowContext(ctx, s.store.convert(`
		SELECT id, COALESCE(price, 0), api_key_id
		FROM request_logs
		WHERE id = ?`),
		requestLogID,
	).Scan(&id, &price, &apiKeyID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read request log credit source: %w", err)
	}
	if price <= 0 || !apiKeyID.Valid || apiKeyID.Int64 == 0 {
		return nil, nil
	}

	var ownerUserID sql.NullString
	err = s.store.db.QueryRowContext(ctx, s.store.convert(`
		SELECT owner_user_id
		FROM api_keys
		WHERE id = ?`),
		apiKeyID.Int64,
	).Scan(&ownerUserID)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read request log api key owner: %w", err)
	}

	ownerID := strings.TrimSpace(ownerUserID.String)
	if !ownerUserID.Valid || ownerID == "" {
		return nil, nil
	}
	return &requestLogDebitSource{id: id, price: price, ownerUserID: ownerID}, nil
}
