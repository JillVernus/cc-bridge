package credit

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
	"github.com/google/uuid"
)

type Store struct {
	db      database.DB
	dialect database.Dialect
}

type accountQuerier interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

func NewStore(db database.DB) *Store {
	return &Store{db: db, dialect: db.Dialect()}
}

func (s *Store) convert(query string) string {
	if s.dialect == database.DialectPostgreSQL {
		return database.ConvertPlaceholders(query, s.dialect)
	}
	return query
}

func (s *Store) GetAccount(ctx context.Context, userID string) (*Account, error) {
	if err := s.ensureAccount(ctx, s.db, userID); err != nil {
		return nil, err
	}
	account, err := s.getAccount(ctx, s.db, userID)
	if err != nil {
		return nil, err
	}
	return account, nil
}

func (s *Store) Grant(ctx context.Context, input GrantInput) (*Transaction, *Account, error) {
	if input.Amount <= 0 {
		return nil, nil, ErrInvalidAmount
	}
	remark := strings.TrimSpace(input.Remark)
	if remark == "" {
		return nil, nil, ErrRemarkRequired
	}

	var txRecord *Transaction
	var account *Account
	err := database.TransactionContext(ctx, s.db, func(tx *database.Tx) error {
		if err := s.ensureAccount(ctx, tx, input.UserID); err != nil {
			return err
		}

		current, err := s.getAccountForUpdate(ctx, tx, input.UserID)
		if err != nil {
			return err
		}

		now := time.Now().UTC()
		nextBalance := current.Balance + input.Amount
		if _, err := tx.ExecContext(ctx, s.convert(`
			UPDATE user_credit_accounts
			SET balance = ?, updated_at = ?
			WHERE user_id = ?`),
			nextBalance, now, input.UserID,
		); err != nil {
			return fmt.Errorf("update credit account: %w", err)
		}

		txRecord = &Transaction{
			ID:            uuid.NewString(),
			UserID:        input.UserID,
			Type:          TransactionTypeGrant,
			Amount:        input.Amount,
			BalanceBefore: current.Balance,
			BalanceAfter:  nextBalance,
			ActorUserID:   input.ActorUserID,
			Remark:        remark,
			CreatedAt:     now,
		}
		if _, err := tx.ExecContext(ctx, s.convert(`
			INSERT INTO user_credit_transactions (
				id, user_id, type, amount, balance_before, balance_after, actor_user_id, remark, created_at
			) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`),
			txRecord.ID, txRecord.UserID, txRecord.Type, txRecord.Amount, txRecord.BalanceBefore,
			txRecord.BalanceAfter, txRecord.ActorUserID, txRecord.Remark, txRecord.CreatedAt,
		); err != nil {
			return fmt.Errorf("insert grant transaction: %w", err)
		}

		account = &Account{
			UserID:    current.UserID,
			Balance:   nextBalance,
			CreatedAt: current.CreatedAt,
			UpdatedAt: now,
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return txRecord, account, nil
}

func (s *Store) Debit(ctx context.Context, input DebitInput) (*Transaction, *Account, error) {
	if input.Amount <= 0 {
		return nil, nil, ErrInvalidAmount
	}
	if strings.TrimSpace(input.SourceRequestLogID) == "" {
		return nil, nil, ErrSourceRequestLogIDRequired
	}

	var txRecord *Transaction
	var account *Account
	err := database.TransactionContext(ctx, s.db, func(tx *database.Tx) error {
		sourceRequestLogID := strings.TrimSpace(input.SourceRequestLogID)
		existing, err := s.getDebitBySourceRequestLogID(ctx, tx, sourceRequestLogID)
		if err != nil {
			return err
		}
		if existing != nil {
			txRecord = existing
			current, err := s.getAccount(ctx, tx, existing.UserID)
			if err != nil {
				return err
			}
			account = current
			return nil
		}

		if err := s.ensureAccount(ctx, tx, input.UserID); err != nil {
			return err
		}
		current, err := s.getAccountForUpdate(ctx, tx, input.UserID)
		if err != nil {
			return err
		}

		now := time.Now().UTC()
		nextBalance := current.Balance - input.Amount
		txRecord = &Transaction{
			ID:                 uuid.NewString(),
			UserID:             input.UserID,
			Type:               TransactionTypeDebit,
			Amount:             input.Amount,
			BalanceBefore:      current.Balance,
			BalanceAfter:       nextBalance,
			SourceRequestLogID: sourceRequestLogID,
			CreatedAt:          now,
		}
		inserted, err := s.insertDebitTransaction(ctx, tx, txRecord)
		if err != nil {
			return err
		}
		if !inserted {
			existing, err := s.getDebitBySourceRequestLogID(ctx, tx, sourceRequestLogID)
			if err != nil {
				return err
			}
			if existing == nil {
				return fmt.Errorf("credit debit conflict for source request log %q was not readable", sourceRequestLogID)
			}
			txRecord = existing
			current, err := s.getAccount(ctx, tx, existing.UserID)
			if err != nil {
				return err
			}
			account = current
			return nil
		}

		if _, err := tx.ExecContext(ctx, s.convert(`
			UPDATE user_credit_accounts
			SET balance = ?, updated_at = ?
			WHERE user_id = ?`),
			nextBalance, now, input.UserID,
		); err != nil {
			return fmt.Errorf("update credit account: %w", err)
		}

		account = &Account{
			UserID:    current.UserID,
			Balance:   nextBalance,
			CreatedAt: current.CreatedAt,
			UpdatedAt: now,
		}
		return nil
	})
	if err != nil {
		return nil, nil, err
	}
	return txRecord, account, nil
}

func (s *Store) ListTransactions(ctx context.Context, filter TransactionFilter) ([]Transaction, int64, error) {
	where, args := transactionFilterWhere(filter)

	var total int64
	countQuery := "SELECT COUNT(*) FROM user_credit_transactions t" + where
	if err := s.db.QueryRowContext(ctx, s.convert(countQuery), args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count credit transactions: %w", err)
	}

	queryArgs := append([]interface{}{}, args...)
	limitClause := ""
	if filter.Limit > 0 {
		limitClause = " LIMIT ?"
		queryArgs = append(queryArgs, filter.Limit)
		if filter.Offset > 0 {
			limitClause += " OFFSET ?"
			queryArgs = append(queryArgs, filter.Offset)
		}
	}

	rows, err := s.db.QueryContext(ctx, s.convert(`
		SELECT
			t.id,
			t.user_id,
			COALESCE(target_user.username, ''),
			t.type,
			t.amount,
			t.balance_before,
			t.balance_after,
			COALESCE(t.actor_user_id, ''),
			COALESCE(actor_user.username, ''),
			COALESCE(t.source_request_log_id, ''),
			COALESCE(t.remark, ''),
			COALESCE(request_logs.model, ''),
			COALESCE(request_logs.endpoint, ''),
			COALESCE(request_logs.provider_name, ''),
			COALESCE(request_logs.client_id, ''),
			COALESCE(request_logs.input_tokens, 0),
			COALESCE(request_logs.output_tokens, 0),
			COALESCE(request_logs.cache_creation_input_tokens, 0),
			COALESCE(request_logs.cache_read_input_tokens, 0),
			COALESCE(request_logs.input_cost, 0),
			COALESCE(request_logs.output_cost, 0),
			COALESCE(request_logs.cache_creation_cost, 0),
			COALESCE(request_logs.cache_read_cost, 0),
			request_logs.initial_time,
			t.created_at
		FROM user_credit_transactions t
		LEFT JOIN users target_user ON target_user.id = t.user_id
		LEFT JOIN users actor_user ON actor_user.id = t.actor_user_id
		LEFT JOIN request_logs ON request_logs.id = t.source_request_log_id`+
		where+`
		ORDER BY t.created_at DESC, t.id DESC`+limitClause),
		queryArgs...,
	)
	if err != nil {
		return nil, 0, fmt.Errorf("list credit transactions: %w", err)
	}
	defer rows.Close()

	transactions := []Transaction{}
	for rows.Next() {
		transaction, err := scanTransactionRows(rows)
		if err != nil {
			return nil, 0, err
		}
		transactions = append(transactions, transaction)
	}
	if err := rows.Err(); err != nil {
		return nil, 0, fmt.Errorf("list credit transactions rows: %w", err)
	}

	return transactions, total, nil
}

func (s *Store) ensureAccount(ctx context.Context, db accountQuerier, userID string) error {
	now := time.Now().UTC()
	query := `
		INSERT OR IGNORE INTO user_credit_accounts (user_id, balance, created_at, updated_at)
		VALUES (?, 0, ?, ?)`
	if s.dialect == database.DialectPostgreSQL {
		query = `
			INSERT INTO user_credit_accounts (user_id, balance, created_at, updated_at)
			VALUES (?, 0, ?, ?)
			ON CONFLICT (user_id) DO NOTHING`
	}
	if _, err := db.ExecContext(ctx, s.convert(query), userID, now, now); err != nil {
		return fmt.Errorf("ensure credit account: %w", err)
	}
	return nil
}

func (s *Store) getAccount(ctx context.Context, db accountQuerier, userID string) (*Account, error) {
	return s.getAccountLocked(ctx, db, userID, false)
}

func (s *Store) getAccountForUpdate(ctx context.Context, db accountQuerier, userID string) (*Account, error) {
	return s.getAccountLocked(ctx, db, userID, true)
}

func (s *Store) getAccountLocked(ctx context.Context, db accountQuerier, userID string, lock bool) (*Account, error) {
	account := &Account{}
	err := db.QueryRowContext(ctx, s.convert(s.accountSelectQuery(lock)),
		userID,
	).Scan(&account.UserID, &account.Balance, &account.CreatedAt, &account.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("get credit account: %w", err)
	}
	return account, nil
}

func (s *Store) accountSelectQuery(lock bool) string {
	query := `
		SELECT user_id, balance, created_at, updated_at
		FROM user_credit_accounts
		WHERE user_id = ?`
	if lock && s.dialect == database.DialectPostgreSQL {
		query += `
		FOR UPDATE`
	}
	return query
}

func (s *Store) insertDebitTransaction(ctx context.Context, tx *database.Tx, transaction *Transaction) (bool, error) {
	result, err := tx.ExecContext(ctx, s.convert(s.insertDebitTransactionQuery()),
		transaction.ID,
		transaction.UserID,
		transaction.Type,
		transaction.Amount,
		transaction.BalanceBefore,
		transaction.BalanceAfter,
		transaction.SourceRequestLogID,
		transaction.CreatedAt,
	)
	if err != nil {
		return false, fmt.Errorf("insert debit transaction: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		return true, nil
	}
	return rowsAffected > 0, nil
}

func (s *Store) insertDebitTransactionQuery() string {
	return `
		INSERT INTO user_credit_transactions (
			id, user_id, type, amount, balance_before, balance_after, source_request_log_id, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT DO NOTHING`
}

func (s *Store) getDebitBySourceRequestLogID(ctx context.Context, db accountQuerier, sourceRequestLogID string) (*Transaction, error) {
	transaction := &Transaction{}
	err := db.QueryRowContext(ctx, s.convert(`
		SELECT
			id,
			user_id,
			type,
			amount,
			balance_before,
			balance_after,
			COALESCE(actor_user_id, ''),
			COALESCE(source_request_log_id, ''),
			COALESCE(remark, ''),
			created_at
		FROM user_credit_transactions
		WHERE type = ? AND source_request_log_id = ?`),
		TransactionTypeDebit, sourceRequestLogID,
	).Scan(
		&transaction.ID,
		&transaction.UserID,
		&transaction.Type,
		&transaction.Amount,
		&transaction.BalanceBefore,
		&transaction.BalanceAfter,
		&transaction.ActorUserID,
		&transaction.SourceRequestLogID,
		&transaction.Remark,
		&transaction.CreatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("get existing debit transaction: %w", err)
	}
	return transaction, nil
}

func transactionFilterWhere(filter TransactionFilter) (string, []interface{}) {
	conditions := []string{}
	args := []interface{}{}
	if filter.UserID != "" {
		conditions = append(conditions, "t.user_id = ?")
		args = append(args, filter.UserID)
	}
	if filter.Type != "" {
		conditions = append(conditions, "t.type = ?")
		args = append(args, filter.Type)
	}
	if len(conditions) == 0 {
		return "", args
	}
	return " WHERE " + strings.Join(conditions, " AND "), args
}

func scanTransactionRows(rows *sql.Rows) (Transaction, error) {
	var transaction Transaction
	var requestTime sql.NullTime

	err := rows.Scan(
		&transaction.ID,
		&transaction.UserID,
		&transaction.Username,
		&transaction.Type,
		&transaction.Amount,
		&transaction.BalanceBefore,
		&transaction.BalanceAfter,
		&transaction.ActorUserID,
		&transaction.ActorUsername,
		&transaction.SourceRequestLogID,
		&transaction.Remark,
		&transaction.Model,
		&transaction.Endpoint,
		&transaction.ProviderName,
		&transaction.ClientID,
		&transaction.InputTokens,
		&transaction.OutputTokens,
		&transaction.CacheCreationInputTokens,
		&transaction.CacheReadInputTokens,
		&transaction.InputCost,
		&transaction.OutputCost,
		&transaction.CacheCreationCost,
		&transaction.CacheReadCost,
		&requestTime,
		&transaction.CreatedAt,
	)
	if err != nil {
		return Transaction{}, fmt.Errorf("scan credit transaction: %w", err)
	}
	if requestTime.Valid {
		transaction.RequestTime = requestTime.Time
	}
	return transaction, nil
}
