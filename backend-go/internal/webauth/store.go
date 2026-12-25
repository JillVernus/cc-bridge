package webauth

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
	"github.com/google/uuid"
)

type Store struct {
	db database.DB
}

func NewStore(db database.DB) *Store {
	return &Store{db: db}
}

func NormalizeUsername(username string) string {
	return strings.ToLower(strings.TrimSpace(username))
}

func (s *Store) CreateUser(ctx context.Context, username, passwordHash, role string) (*User, error) {
	if !validRole(role) {
		return nil, ErrInvalidRole
	}

	now := time.Now().UTC()
	user := &User{
		ID:                 uuid.NewString(),
		Username:           strings.TrimSpace(username),
		UsernameNormalized: NormalizeUsername(username),
		PasswordHash:       passwordHash,
		Role:               role,
		Status:             UserStatusActive,
		CreatedAt:          now,
		UpdatedAt:          now,
	}
	if user.UsernameNormalized == "" {
		return nil, fmt.Errorf("username is required")
	}

	_, err := s.db.ExecContext(ctx, `
		INSERT INTO users (
			id, username, username_normalized, password_hash, role, status, created_at, updated_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?)`,
		user.ID, user.Username, user.UsernameNormalized, user.PasswordHash, user.Role, user.Status, user.CreatedAt, user.UpdatedAt,
	)
	if err != nil {
		if isUniqueConstraintError(err) {
			return nil, ErrDuplicateUsername
		}
		return nil, fmt.Errorf("create user: %w", err)
	}

	return user, nil
}

func (s *Store) GetUserByID(ctx context.Context, id string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.username_normalized, u.password_hash, u.role, u.status,
			u.allowed_endpoints, u.allowed_models,
			COALESCE(bp.company_name, ''), COALESCE(bp.address, ''), COALESCE(bp.attn, ''),
			u.created_at, u.updated_at, u.last_login_at
		FROM users u
		LEFT JOIN user_billing_profiles bp ON bp.user_id = u.id
		WHERE u.id = ?`, id))
}

func (s *Store) GetUserByUsername(ctx context.Context, username string) (*User, error) {
	return scanUser(s.db.QueryRowContext(ctx, `
		SELECT u.id, u.username, u.username_normalized, u.password_hash, u.role, u.status,
			u.allowed_endpoints, u.allowed_models,
			COALESCE(bp.company_name, ''), COALESCE(bp.address, ''), COALESCE(bp.attn, ''),
			u.created_at, u.updated_at, u.last_login_at
		FROM users u
		LEFT JOIN user_billing_profiles bp ON bp.user_id = u.id
		WHERE u.username_normalized = ?`, NormalizeUsername(username)))
}

func (s *Store) ListUsers(ctx context.Context) ([]User, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT u.id, u.username, u.username_normalized, u.password_hash, u.role, u.status,
			u.allowed_endpoints, u.allowed_models,
			COALESCE(bp.company_name, ''), COALESCE(bp.address, ''), COALESCE(bp.attn, ''),
			u.created_at, u.updated_at, u.last_login_at
		FROM users u
		LEFT JOIN user_billing_profiles bp ON bp.user_id = u.id
		ORDER BY u.username_normalized ASC`)
	if err != nil {
		return nil, fmt.Errorf("list users: %w", err)
	}
	defer rows.Close()

	users := []User{}
	for rows.Next() {
		user, err := scanUserRows(rows)
		if err != nil {
			return nil, err
		}
		users = append(users, *user)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("list users rows: %w", err)
	}
	return users, nil
}

func (s *Store) SetUserStatus(ctx context.Context, id, status string) error {
	if !validStatus(status) {
		return ErrInvalidStatus
	}
	return s.execUserUpdate(ctx, `
		UPDATE users
		SET status = ?, updated_at = ?
		WHERE id = ?`, status, time.Now().UTC(), id)
}

func (s *Store) SetUserStatusGuardingLastAdmin(ctx context.Context, id, status string) error {
	if !validStatus(status) {
		return ErrInvalidStatus
	}

	return database.TransactionContext(ctx, s.db, func(tx *database.Tx) error {
		if err := s.lockActiveAdmins(ctx, tx); err != nil {
			return err
		}

		user, err := scanUser(tx.QueryRowContext(ctx, `
			SELECT u.id, u.username, u.username_normalized, u.password_hash, u.role, u.status,
				u.allowed_endpoints, u.allowed_models,
				COALESCE(bp.company_name, ''), COALESCE(bp.address, ''), COALESCE(bp.attn, ''),
				u.created_at, u.updated_at, u.last_login_at
			FROM users u
			LEFT JOIN user_billing_profiles bp ON bp.user_id = u.id
			WHERE u.id = ?`, id))
		if err != nil {
			return err
		}
		if user.Role == RoleAdmin && user.Status == UserStatusActive && status == UserStatusDisabled {
			count, err := countActiveAdminsTx(ctx, tx)
			if err != nil {
				return err
			}
			if count <= 1 {
				return ErrLastActiveAdmin
			}
		}

		result, err := tx.ExecContext(ctx, `
			UPDATE users
			SET status = ?, updated_at = ?
			WHERE id = ?`, status, time.Now().UTC(), id)
		if err != nil {
			return fmt.Errorf("update user status: %w", err)
		}
		return checkRowsAffected(result)
	})
}

func (s *Store) SetUserRole(ctx context.Context, id, role string) error {
	if !validRole(role) {
		return ErrInvalidRole
	}
	return s.execUserUpdate(ctx, `
		UPDATE users
		SET role = ?, updated_at = ?
		WHERE id = ?`, role, time.Now().UTC(), id)
}

func (s *Store) SetUserRoleGuardingLastAdmin(ctx context.Context, id, role string) error {
	if !validRole(role) {
		return ErrInvalidRole
	}

	return database.TransactionContext(ctx, s.db, func(tx *database.Tx) error {
		if err := s.lockActiveAdmins(ctx, tx); err != nil {
			return err
		}

		user, err := scanUser(tx.QueryRowContext(ctx, `
			SELECT u.id, u.username, u.username_normalized, u.password_hash, u.role, u.status,
				u.allowed_endpoints, u.allowed_models,
				COALESCE(bp.company_name, ''), COALESCE(bp.address, ''), COALESCE(bp.attn, ''),
				u.created_at, u.updated_at, u.last_login_at
			FROM users u
			LEFT JOIN user_billing_profiles bp ON bp.user_id = u.id
			WHERE u.id = ?`, id))
		if err != nil {
			return err
		}
		if user.Role == RoleAdmin && user.Status == UserStatusActive && role != RoleAdmin {
			count, err := countActiveAdminsTx(ctx, tx)
			if err != nil {
				return err
			}
			if count <= 1 {
				return ErrLastActiveAdmin
			}
		}

		result, err := tx.ExecContext(ctx, `
			UPDATE users
			SET role = ?, updated_at = ?
			WHERE id = ?`, role, time.Now().UTC(), id)
		if err != nil {
			return fmt.Errorf("update user role: %w", err)
		}
		return checkRowsAffected(result)
	})
}

func (s *Store) SetPasswordHash(ctx context.Context, id, hash string) error {
	return s.execUserUpdate(ctx, `
		UPDATE users
		SET password_hash = ?, updated_at = ?
		WHERE id = ?`, hash, time.Now().UTC(), id)
}

// ReplacePasswordHash sets a new hash only while oldHash is still current. It returns ErrNotFound
// when the password has changed since oldHash was read.
func (s *Store) ReplacePasswordHash(ctx context.Context, id, oldHash, newHash string) error {
	return s.execUserUpdate(ctx, `
		UPDATE users
		SET password_hash = ?, updated_at = ?
		WHERE id = ? AND password_hash = ?`, newHash, time.Now().UTC(), id, oldHash)
}

func (s *Store) SetUserPermissions(ctx context.Context, id string, allowedEndpoints, allowedModels []string) error {
	return s.execUserUpdate(ctx, `
		UPDATE users
		SET allowed_endpoints = ?, allowed_models = ?, updated_at = ?
		WHERE id = ?`, marshalStringSliceNullable(allowedEndpoints), marshalStringSliceNullable(allowedModels), time.Now().UTC(), id)
}

func (s *Store) SetUserBillingProfile(ctx context.Context, id, companyName, address, attn string) error {
	_, err := s.db.ExecContext(ctx, `
		INSERT INTO user_billing_profiles (user_id, company_name, address, attn, updated_at)
		VALUES (?, ?, ?, ?, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id) DO UPDATE SET
			company_name = excluded.company_name,
			address = excluded.address,
			attn = excluded.attn,
			updated_at = CURRENT_TIMESTAMP`,
		id, strings.TrimSpace(companyName), strings.TrimSpace(address), strings.TrimSpace(attn),
	)
	if err != nil {
		return fmt.Errorf("update user billing profile: %w", err)
	}
	return nil
}

func (s *Store) CountActiveAdmins(ctx context.Context) (int, error) {
	var count int
	err := s.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM users
		WHERE role = ? AND status = ?`, RoleAdmin, UserStatusActive).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count active admins: %w", err)
	}
	return count, nil
}

// CreateSession stores a session for a user whose password was just verified against
// verifiedPasswordHash. The insert is conditional on that hash still being current and the user
// still being active, so a login overlapping a password reset cannot outlive it: either the
// session is refused here, or it is committed first and the reset's session deletion removes it.
func (s *Store) CreateSession(ctx context.Context, userID, verifiedPasswordHash, tokenHash, csrfHash string, expiresAt time.Time) (*Session, error) {
	now := time.Now().UTC()
	session := &Session{
		ID:            uuid.NewString(),
		UserID:        userID,
		TokenHash:     tokenHash,
		CSRFTokenHash: csrfHash,
		ExpiresAt:     expiresAt.UTC(),
		CreatedAt:     now,
	}

	query := `
		INSERT INTO web_sessions (
			id, user_id, token_hash, csrf_token_hash, expires_at, created_at
		)
		SELECT ?, id, ?, ?, ?, ?
		FROM users
		WHERE id = ? AND password_hash = ? AND status = ?`
	if s.db.Dialect() == database.DialectPostgreSQL {
		// Make this insert and a concurrent password update wait for each other. SQLite has a
		// single writer and needs no lock clause.
		query += " FOR SHARE"
	}
	result, err := s.db.ExecContext(ctx, query,
		session.ID, session.TokenHash, session.CSRFTokenHash, session.ExpiresAt, session.CreatedAt,
		userID, verifiedPasswordHash, UserStatusActive,
	)
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	rows, err := result.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("create session: %w", err)
	}
	if rows == 0 {
		return nil, ErrInvalidCredentials
	}
	return session, nil
}

func (s *Store) GetSessionByTokenHash(ctx context.Context, tokenHash string) (*Session, *User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT
			ws.id, ws.user_id, ws.token_hash, ws.csrf_token_hash, ws.expires_at, ws.created_at, ws.last_seen_at,
			u.id, u.username, u.username_normalized, u.password_hash, u.role, u.status, u.allowed_endpoints, u.allowed_models,
			COALESCE(bp.company_name, ''), COALESCE(bp.address, ''), COALESCE(bp.attn, ''),
			u.created_at, u.updated_at, u.last_login_at
		FROM web_sessions ws
		JOIN users u ON u.id = ws.user_id
		LEFT JOIN user_billing_profiles bp ON bp.user_id = u.id
		WHERE ws.token_hash = ? AND ws.expires_at > ?`,
		tokenHash, time.Now().UTC(),
	)

	session, user, err := scanSessionAndUser(row)
	if err != nil {
		return nil, nil, err
	}
	return session, user, nil
}

func (s *Store) GetSessionByID(ctx context.Context, sessionID string) (*Session, *User, error) {
	row := s.db.QueryRowContext(ctx, `
		SELECT
			ws.id, ws.user_id, ws.token_hash, ws.csrf_token_hash, ws.expires_at, ws.created_at, ws.last_seen_at,
			u.id, u.username, u.username_normalized, u.password_hash, u.role, u.status, u.allowed_endpoints, u.allowed_models,
			COALESCE(bp.company_name, ''), COALESCE(bp.address, ''), COALESCE(bp.attn, ''),
			u.created_at, u.updated_at, u.last_login_at
		FROM web_sessions ws
		JOIN users u ON u.id = ws.user_id
		LEFT JOIN user_billing_profiles bp ON bp.user_id = u.id
		WHERE ws.id = ? AND ws.expires_at > ?`,
		sessionID, time.Now().UTC(),
	)

	session, user, err := scanSessionAndUser(row)
	if err != nil {
		return nil, nil, err
	}
	return session, user, nil
}

func (s *Store) UpdateSessionCSRFHash(ctx context.Context, sessionID, csrfHash string) error {
	return s.execSessionUpdate(ctx, `
		UPDATE web_sessions
		SET csrf_token_hash = ?
		WHERE id = ? AND expires_at > ?`, csrfHash, sessionID, time.Now().UTC())
}

func (s *Store) AddSessionCSRFHash(ctx context.Context, sessionID, csrfHash string, maxHashes int) error {
	for attempt := 0; attempt < 5; attempt++ {
		session, _, err := s.GetSessionByID(ctx, sessionID)
		if err != nil {
			return err
		}

		nextHashSet := appendCSRFHash(session.CSRFTokenHash, csrfHash, maxHashes)
		result, err := s.db.ExecContext(ctx, `
			UPDATE web_sessions
			SET csrf_token_hash = ?
			WHERE id = ? AND csrf_token_hash = ? AND expires_at > ?`,
			nextHashSet, sessionID, session.CSRFTokenHash, time.Now().UTC(),
		)
		if err != nil {
			return fmt.Errorf("update session csrf hash: %w", err)
		}
		affected, err := result.RowsAffected()
		if err != nil {
			return fmt.Errorf("check session csrf update: %w", err)
		}
		if affected == 1 {
			return nil
		}
	}

	return fmt.Errorf("update session csrf hash: concurrent updates exceeded retry limit")
}

func appendCSRFHash(current, csrfHash string, maxHashes int) string {
	hashes := make([]string, 0, maxHashes)
	for _, hash := range strings.Split(current, ",") {
		hash = strings.TrimSpace(hash)
		if hash == "" || hash == csrfHash {
			continue
		}
		hashes = append(hashes, hash)
	}
	hashes = append(hashes, csrfHash)
	if maxHashes > 0 && len(hashes) > maxHashes {
		hashes = hashes[len(hashes)-maxHashes:]
	}
	return strings.Join(hashes, ",")
}

func (s *Store) DeleteSession(ctx context.Context, sessionID string) error {
	result, err := s.db.ExecContext(ctx, `DELETE FROM web_sessions WHERE id = ?`, sessionID)
	if err != nil {
		return fmt.Errorf("delete session: %w", err)
	}
	return checkRowsAffected(result)
}

func (s *Store) DeleteSessionsForUser(ctx context.Context, userID string) error {
	if _, err := s.db.ExecContext(ctx, `DELETE FROM web_sessions WHERE user_id = ?`, userID); err != nil {
		return fmt.Errorf("delete sessions for user: %w", err)
	}
	return nil
}

func (s *Store) TouchSession(ctx context.Context, sessionID string) error {
	return s.execSessionUpdate(ctx, `
		UPDATE web_sessions
		SET last_seen_at = ?
		WHERE id = ?`, time.Now().UTC(), sessionID)
}

func (s *Store) setLastLoginAt(ctx context.Context, id string, loginAt time.Time) error {
	return s.execUserUpdate(ctx, `
		UPDATE users
		SET last_login_at = ?, updated_at = ?
		WHERE id = ?`, loginAt.UTC(), time.Now().UTC(), id)
}

func (s *Store) execUserUpdate(ctx context.Context, query string, args ...interface{}) error {
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("update user: %w", err)
	}
	return checkRowsAffected(result)
}

func (s *Store) execSessionUpdate(ctx context.Context, query string, args ...interface{}) error {
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return fmt.Errorf("update session: %w", err)
	}
	return checkRowsAffected(result)
}

func checkRowsAffected(result sql.Result) error {
	rows, err := result.RowsAffected()
	if err != nil {
		return nil
	}
	if rows == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) lockActiveAdmins(ctx context.Context, tx *database.Tx) error {
	if s.db.Dialect() != database.DialectPostgreSQL {
		return nil
	}

	rows, err := tx.QueryContext(ctx, `
		SELECT id
		FROM users
		WHERE role = ? AND status = ?
		ORDER BY id
		FOR UPDATE`, RoleAdmin, UserStatusActive)
	if err != nil {
		return fmt.Errorf("lock active admins: %w", err)
	}
	defer rows.Close()

	for rows.Next() {
		var id string
		if err := rows.Scan(&id); err != nil {
			return fmt.Errorf("scan locked admin: %w", err)
		}
	}
	if err := rows.Err(); err != nil {
		return fmt.Errorf("lock active admins rows: %w", err)
	}
	return nil
}

func countActiveAdminsTx(ctx context.Context, tx *database.Tx) (int, error) {
	var count int
	err := tx.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM users
		WHERE role = ? AND status = ?`, RoleAdmin, UserStatusActive).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("count active admins: %w", err)
	}
	return count, nil
}

func scanUser(row *sql.Row) (*User, error) {
	var user User
	var allowedEndpoints, allowedModels sql.NullString
	var lastLogin sql.NullTime
	err := row.Scan(
		&user.ID,
		&user.Username,
		&user.UsernameNormalized,
		&user.PasswordHash,
		&user.Role,
		&user.Status,
		&allowedEndpoints,
		&allowedModels,
		&user.BillingCompanyName,
		&user.BillingAddress,
		&user.BillingAttn,
		&user.CreatedAt,
		&user.UpdatedAt,
		&lastLogin,
	)
	if err != nil {
		if errorsIsNoRows(err) {
			return nil, ErrNotFound
		}
		return nil, fmt.Errorf("scan user: %w", err)
	}
	if lastLogin.Valid {
		user.LastLoginAt = &lastLogin.Time
	}
	user.AllowedEndpoints = unmarshalStringSlice(allowedEndpoints)
	user.AllowedModels = unmarshalStringSlice(allowedModels)
	return &user, nil
}

func scanUserRows(rows *sql.Rows) (*User, error) {
	var user User
	var allowedEndpoints, allowedModels sql.NullString
	var lastLogin sql.NullTime
	err := rows.Scan(
		&user.ID,
		&user.Username,
		&user.UsernameNormalized,
		&user.PasswordHash,
		&user.Role,
		&user.Status,
		&allowedEndpoints,
		&allowedModels,
		&user.BillingCompanyName,
		&user.BillingAddress,
		&user.BillingAttn,
		&user.CreatedAt,
		&user.UpdatedAt,
		&lastLogin,
	)
	if err != nil {
		return nil, fmt.Errorf("scan user rows: %w", err)
	}
	if lastLogin.Valid {
		user.LastLoginAt = &lastLogin.Time
	}
	user.AllowedEndpoints = unmarshalStringSlice(allowedEndpoints)
	user.AllowedModels = unmarshalStringSlice(allowedModels)
	return &user, nil
}

func scanSessionAndUser(row *sql.Row) (*Session, *User, error) {
	var session Session
	var user User
	var lastSeen sql.NullTime
	var allowedEndpoints, allowedModels sql.NullString
	var lastLogin sql.NullTime
	err := row.Scan(
		&session.ID,
		&session.UserID,
		&session.TokenHash,
		&session.CSRFTokenHash,
		&session.ExpiresAt,
		&session.CreatedAt,
		&lastSeen,
		&user.ID,
		&user.Username,
		&user.UsernameNormalized,
		&user.PasswordHash,
		&user.Role,
		&user.Status,
		&allowedEndpoints,
		&allowedModels,
		&user.BillingCompanyName,
		&user.BillingAddress,
		&user.BillingAttn,
		&user.CreatedAt,
		&user.UpdatedAt,
		&lastLogin,
	)
	if err != nil {
		if errorsIsNoRows(err) {
			return nil, nil, ErrNotFound
		}
		return nil, nil, fmt.Errorf("scan session: %w", err)
	}
	if lastSeen.Valid {
		session.LastSeenAt = &lastSeen.Time
	}
	if lastLogin.Valid {
		user.LastLoginAt = &lastLogin.Time
	}
	user.AllowedEndpoints = unmarshalStringSlice(allowedEndpoints)
	user.AllowedModels = unmarshalStringSlice(allowedModels)
	return &session, &user, nil
}

func marshalStringSliceNullable(values []string) interface{} {
	if len(values) == 0 {
		return nil
	}
	cleaned := make([]string, 0, len(values))
	for _, value := range values {
		if trimmed := strings.TrimSpace(value); trimmed != "" {
			cleaned = append(cleaned, trimmed)
		}
	}
	if len(cleaned) == 0 {
		return nil
	}
	data, err := json.Marshal(cleaned)
	if err != nil {
		return nil
	}
	return string(data)
}

func unmarshalStringSlice(value sql.NullString) []string {
	if !value.Valid || strings.TrimSpace(value.String) == "" {
		return nil
	}
	var values []string
	if err := json.Unmarshal([]byte(value.String), &values); err != nil {
		return nil
	}
	return values
}

func validRole(role string) bool {
	return role == RoleAdmin || role == RoleUser
}

func validStatus(status string) bool {
	return status == UserStatusActive || status == UserStatusDisabled
}

func errorsIsNoRows(err error) bool {
	return err == sql.ErrNoRows
}

func isUniqueConstraintError(err error) bool {
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "unique constraint") ||
		strings.Contains(msg, "duplicate key") ||
		strings.Contains(msg, "constraint failed")
}
