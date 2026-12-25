package apikey

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
	_ "modernc.org/sqlite"
)

const (
	keyPrefix    = "sk-"
	keyLength    = 48 // 48 random alphanumeric chars after prefix
	prefixLength = 8  // First 8 chars for display
)

var ErrOwnerKeyLimitExceeded = errors.New("api key owner limit exceeded")

// ChannelIDResolver resolves a channel index to its stable ID.
// endpointType: "messages", "responses", or "gemini"
// Returns empty string if index is invalid or channel not found.
type ChannelIDResolver func(endpointType string, index int) string

// OwnerStatusResolver resolves a portal user owner for API key validation.
type OwnerStatusResolver func(ownerUserID string) (active bool, role string, err error)

// OwnerPolicyResolver resolves account-level API key permission ceilings.
type OwnerPolicyResolver func(ownerUserID string) (allowedEndpoints []string, allowedModels []string, err error)

type apiKeyExecutor interface {
	ExecContext(ctx context.Context, query string, args ...interface{}) (sql.Result, error)
	QueryRowContext(ctx context.Context, query string, args ...interface{}) *sql.Row
}

// Manager manages API key storage and validation using SQLite
type Manager struct {
	assignmentChannelResolver func(pool, channelID string) bool
	db                        *sql.DB
	mu                        sync.RWMutex
	cache                     map[string]*ValidatedKey // key_hash -> ValidatedKey
	dialect                   database.Dialect
	channelIDResolver         ChannelIDResolver   // optional resolver for migrating int indices to string IDs
	ownerStatusResolver       OwnerStatusResolver // optional resolver for enforcing owner status/role
	ownerPolicyResolver       OwnerPolicyResolver // optional resolver for enforcing owner endpoint/model policy
}

// NewManager creates a new API key manager with SQLite storage
func NewManager(db *sql.DB) (*Manager, error) {
	m := &Manager{
		db:      db,
		cache:   make(map[string]*ValidatedKey),
		dialect: database.DialectSQLite,
	}

	if err := m.initSchema(); err != nil {
		return nil, fmt.Errorf("failed to initialize api_keys schema: %w", err)
	}

	// Load active keys into cache
	if err := m.refreshCache(); err != nil {
		log.Printf("Warning: failed to load API keys into cache: %v", err)
	}

	log.Printf("API key manager initialized")
	return m, nil
}

// initSchema creates the api_keys table and indexes
func (m *Manager) initSchema() error {
	schema := `
	CREATE TABLE IF NOT EXISTS api_keys (
		id INTEGER PRIMARY KEY AUTOINCREMENT,
		name TEXT NOT NULL,
		key_hash TEXT NOT NULL UNIQUE,
		key_prefix TEXT NOT NULL,
		description TEXT,
		status TEXT NOT NULL DEFAULT 'active',
		is_admin BOOLEAN NOT NULL DEFAULT 0,
		rate_limit_rpm INTEGER NOT NULL DEFAULT 0,
		owner_user_id TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		last_used_at DATETIME
	);
	CREATE INDEX IF NOT EXISTS idx_api_keys_key_hash ON api_keys(key_hash);
	CREATE INDEX IF NOT EXISTS idx_api_keys_status ON api_keys(status);
	`

	_, err := m.db.Exec(schema)
	if err != nil {
		return err
	}

	// Migration: add rate_limit_rpm column if it doesn't exist
	_, err = m.db.Exec(`ALTER TABLE api_keys ADD COLUMN rate_limit_rpm INTEGER NOT NULL DEFAULT 0`)
	if err != nil {
		// Ignore duplicate-column errors; otherwise fail fast since later queries rely on this column.
		if !strings.Contains(err.Error(), "duplicate column") {
			return fmt.Errorf("rate_limit_rpm column migration failed: %w", err)
		}
	}

	// Migration: add permission columns if they don't exist
	permissionColumns := []string{
		"allowed_endpoints TEXT",
		"allowed_channels_msg TEXT",
		"allowed_channels_resp TEXT",
		"allowed_channels_gemini TEXT",
		"allowed_channels_chat TEXT",
		"allowed_models TEXT",
		"model_assignments TEXT",
	}
	for _, col := range permissionColumns {
		colName := strings.Split(col, " ")[0]
		_, err = m.db.Exec(fmt.Sprintf(`ALTER TABLE api_keys ADD COLUMN %s`, col))
		if err != nil && !strings.Contains(err.Error(), "duplicate column") {
			log.Printf("Warning: failed to add %s column: %v", colName, err)
		}
	}

	_, err = m.db.Exec(`ALTER TABLE api_keys ADD COLUMN owner_user_id TEXT`)
	if err != nil && !strings.Contains(err.Error(), "duplicate column") {
		return fmt.Errorf("owner_user_id column migration failed: %w", err)
	}
	if _, err := m.db.Exec(`CREATE INDEX IF NOT EXISTS idx_api_keys_owner_user_id ON api_keys(owner_user_id)`); err != nil {
		return fmt.Errorf("owner_user_id index migration failed: %w", err)
	}

	return nil
}

// SetOwnerStatusResolver configures optional owner status and role validation.
func (m *Manager) SetOwnerStatusResolver(resolver OwnerStatusResolver) {
	m.mu.Lock()
	m.ownerStatusResolver = resolver
	m.mu.Unlock()

	if err := m.refreshCache(); err != nil {
		log.Printf("Warning: failed to refresh API key cache after setting owner resolver: %v", err)
	}
}

// SetOwnerPolicyResolver configures optional owner endpoint/model policy validation.
func (m *Manager) SetOwnerPolicyResolver(resolver OwnerPolicyResolver) {
	m.mu.Lock()
	m.ownerPolicyResolver = resolver
	m.mu.Unlock()
}

// RefreshCache reloads active keys from storage into the validation cache.
func (m *Manager) RefreshCache() error {
	return m.refreshCache()
}

// convertQuery converts ? placeholders to $1, $2, etc. for PostgreSQL
func (m *Manager) convertQuery(query string) string {
	if m.dialect != database.DialectPostgreSQL {
		return query
	}
	return database.ConvertPlaceholders(query, m.dialect)
}

// refreshCache loads all active keys into the in-memory cache
func (m *Manager) refreshCache() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	query := `
		SELECT id, name, key_hash, is_admin, rate_limit_rpm, owner_user_id,
			   allowed_endpoints, allowed_channels_msg, allowed_channels_resp, allowed_channels_gemini, allowed_channels_chat, allowed_models, model_assignments
		FROM api_keys
		WHERE status = ?
	`
	rows, err := m.db.Query(m.convertQuery(query), StatusActive)
	if err != nil {
		return err
	}
	defer rows.Close()

	newCache := make(map[string]*ValidatedKey)
	for rows.Next() {
		var id int64
		var name, keyHash string
		var isAdmin bool
		var rateLimitRPM int
		var ownerUserID sql.NullString
		var allowedEndpoints, allowedChannelsMsg, allowedChannelsResp, allowedChannelsGemini, allowedChannelsChat, allowedModels, modelAssignments sql.NullString

		if err := rows.Scan(&id, &name, &keyHash, &isAdmin, &rateLimitRPM,
			&ownerUserID, &allowedEndpoints, &allowedChannelsMsg, &allowedChannelsResp, &allowedChannelsGemini, &allowedChannelsChat, &allowedModels, &modelAssignments); err != nil {
			return err
		}
		newCache[keyHash] = &ValidatedKey{
			ID:                    id,
			Name:                  name,
			IsAdmin:               isAdmin,
			RateLimitRPM:          rateLimitRPM,
			OwnerUserID:           nullStringValue(ownerUserID),
			AllowedEndpoints:      unmarshalStringSlice(allowedEndpoints),
			AllowedChannelsMsg:    m.unmarshalChannelIDs(allowedChannelsMsg, "messages"),
			AllowedChannelsResp:   m.unmarshalChannelIDs(allowedChannelsResp, "responses"),
			AllowedChannelsGemini: m.unmarshalChannelIDs(allowedChannelsGemini, "gemini"),
			AllowedChannelsChat:   m.unmarshalChannelIDs(allowedChannelsChat, "chat"),
			AllowedModels:         unmarshalStringSlice(allowedModels),
			ModelAssignments:      unmarshalModelAssignments(modelAssignments),
		}
	}

	m.cache = newCache
	return nil
}

// generateKey creates a new random API key
func generateKey() (string, error) {
	const charset = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	b := make([]byte, keyLength)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	for i := range b {
		b[i] = charset[int(b[i])%len(charset)]
	}
	return keyPrefix + string(b), nil
}

// hashKey creates a SHA-256 hash of the key
func hashKey(key string) string {
	h := sha256.Sum256([]byte(key))
	return hex.EncodeToString(h[:])
}

// getKeyPrefix extracts the display prefix from a key
func getKeyPrefix(key string) string {
	if len(key) < prefixLength {
		return key + "..."
	}
	return key[:prefixLength] + "..."
}

// Create creates a new API key
func (m *Manager) Create(req *CreateAPIKeyRequest) (*CreateAPIKeyResponse, error) {
	result, keyHash, validatedKey, err := m.createRecord(context.Background(), m.db, req)
	if err != nil {
		return nil, err
	}
	m.cacheValidatedKey(keyHash, validatedKey)
	return result, nil
}

func (m *Manager) createRecord(ctx context.Context, exec apiKeyExecutor, req *CreateAPIKeyRequest) (*CreateAPIKeyResponse, string, *ValidatedKey, error) {
	if err := m.validateModelAssignments(&ValidatedKey{OwnerUserID: req.OwnerUserID, AllowedEndpoints: req.AllowedEndpoints, AllowedModels: req.AllowedModels, AllowedChannelsMsg: req.AllowedChannelsMsg, AllowedChannelsResp: req.AllowedChannelsResp, AllowedChannelsGemini: req.AllowedChannelsGemini, AllowedChannelsChat: req.AllowedChannelsChat, ModelAssignments: req.ModelAssignments}); err != nil {
		return nil, "", nil, err
	}
	ownerUserID := strings.TrimSpace(req.OwnerUserID)
	if err := m.validateOwnerForAdminKey(ownerUserID, req.IsAdmin); err != nil {
		return nil, "", nil, err
	}

	key, err := generateKey()
	if err != nil {
		return nil, "", nil, fmt.Errorf("failed to generate key: %w", err)
	}

	keyHash := hashKey(key)
	keyPrefixStr := getKeyPrefix(key)
	now := time.Now()

	// Marshal permission fields to JSON
	allowedEndpoints := marshalJSONNullable(req.AllowedEndpoints)
	allowedChannelsMsg := marshalJSONNullable(req.AllowedChannelsMsg)
	allowedChannelsResp := marshalJSONNullable(req.AllowedChannelsResp)
	allowedChannelsGemini := marshalJSONNullable(req.AllowedChannelsGemini)
	allowedChannelsChat := marshalJSONNullable(req.AllowedChannelsChat)
	allowedModels := marshalJSONNullable(req.AllowedModels)
	modelAssignments := marshalJSONNullable(req.ModelAssignments)

	var id int64

	if m.dialect == database.DialectPostgreSQL {
		// PostgreSQL doesn't support LastInsertId(), use RETURNING instead
		query := `
			INSERT INTO api_keys (name, key_hash, key_prefix, description, status, is_admin, rate_limit_rpm, owner_user_id,
				allowed_endpoints, allowed_channels_msg, allowed_channels_resp, allowed_channels_gemini, allowed_channels_chat, allowed_models, model_assignments,
				created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			RETURNING id
		`
		err = exec.QueryRowContext(ctx, m.convertQuery(query), req.Name, keyHash, keyPrefixStr, req.Description, StatusActive, req.IsAdmin, req.RateLimitRPM, nullStringFromValue(ownerUserID),
			allowedEndpoints, allowedChannelsMsg, allowedChannelsResp, allowedChannelsGemini, allowedChannelsChat, allowedModels, modelAssignments, now, now).Scan(&id)
		if err != nil {
			return nil, "", nil, fmt.Errorf("failed to insert API key: %w", err)
		}
	} else {
		result, err := exec.ExecContext(ctx, `
			INSERT INTO api_keys (name, key_hash, key_prefix, description, status, is_admin, rate_limit_rpm, owner_user_id,
				allowed_endpoints, allowed_channels_msg, allowed_channels_resp, allowed_channels_gemini, allowed_channels_chat, allowed_models, model_assignments,
				created_at, updated_at)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`, req.Name, keyHash, keyPrefixStr, req.Description, StatusActive, req.IsAdmin, req.RateLimitRPM, nullStringFromValue(ownerUserID),
			allowedEndpoints, allowedChannelsMsg, allowedChannelsResp, allowedChannelsGemini, allowedChannelsChat, allowedModels, modelAssignments, now, now)
		if err != nil {
			return nil, "", nil, fmt.Errorf("failed to insert API key: %w", err)
		}

		id, err = result.LastInsertId()
		if err != nil {
			return nil, "", nil, fmt.Errorf("failed to get last insert ID: %w", err)
		}
	}

	validatedKey := &ValidatedKey{
		ID:                    id,
		Name:                  req.Name,
		IsAdmin:               req.IsAdmin,
		RateLimitRPM:          req.RateLimitRPM,
		OwnerUserID:           ownerUserID,
		AllowedEndpoints:      req.AllowedEndpoints,
		AllowedChannelsMsg:    req.AllowedChannelsMsg,
		AllowedChannelsResp:   req.AllowedChannelsResp,
		AllowedChannelsGemini: req.AllowedChannelsGemini,
		AllowedChannelsChat:   req.AllowedChannelsChat,
		AllowedModels:         req.AllowedModels,
		ModelAssignments:      req.ModelAssignments,
	}

	return &CreateAPIKeyResponse{
		APIKey: APIKey{
			ID:                    id,
			Name:                  req.Name,
			KeyPrefix:             keyPrefixStr,
			Description:           req.Description,
			Status:                StatusActive,
			IsAdmin:               req.IsAdmin,
			RateLimitRPM:          req.RateLimitRPM,
			OwnerUserID:           ownerUserID,
			AllowedEndpoints:      req.AllowedEndpoints,
			AllowedChannelsMsg:    req.AllowedChannelsMsg,
			AllowedChannelsResp:   req.AllowedChannelsResp,
			AllowedChannelsGemini: req.AllowedChannelsGemini,
			AllowedChannelsChat:   req.AllowedChannelsChat,
			AllowedModels:         req.AllowedModels,
			ModelAssignments:      req.ModelAssignments,
			CreatedAt:             now,
			UpdatedAt:             now,
		},
		Key: key,
	}, keyHash, validatedKey, nil
}

func (m *Manager) cacheValidatedKey(keyHash string, validatedKey *ValidatedKey) {
	m.mu.Lock()
	m.cache[keyHash] = validatedKey
	m.mu.Unlock()
}

// CreateWithOwnerLimit atomically checks an owner's active/disabled key count and creates a key.
func (m *Manager) CreateWithOwnerLimit(req *CreateAPIKeyRequest, maxActiveOrDisabled int) (*CreateAPIKeyResponse, error) {
	if maxActiveOrDisabled <= 0 {
		return m.Create(req)
	}

	ownerUserID := strings.TrimSpace(req.OwnerUserID)
	if ownerUserID == "" {
		return m.Create(req)
	}

	ctx := context.Background()
	if m.dialect == database.DialectPostgreSQL {
		return m.createWithOwnerLimitPostgreSQL(ctx, req, ownerUserID, maxActiveOrDisabled)
	}
	return m.createWithOwnerLimitSQLite(ctx, req, ownerUserID, maxActiveOrDisabled)
}

func (m *Manager) createWithOwnerLimitPostgreSQL(ctx context.Context, req *CreateAPIKeyRequest, ownerUserID string, maxActiveOrDisabled int) (*CreateAPIKeyResponse, error) {
	tx, err := m.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to begin API key owner limit transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_ = tx.Rollback()
		}
	}()

	if _, err := tx.ExecContext(ctx, `SELECT pg_advisory_xact_lock(hashtext($1))`, ownerUserID); err != nil {
		return nil, fmt.Errorf("failed to lock API key owner quota: %w", err)
	}

	result, keyHash, validatedKey, err := m.createWithOwnerLimitInTransaction(ctx, tx, req, ownerUserID, maxActiveOrDisabled)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit API key owner limit transaction: %w", err)
	}
	committed = true
	m.cacheValidatedKey(keyHash, validatedKey)
	return result, nil
}

func (m *Manager) createWithOwnerLimitSQLite(ctx context.Context, req *CreateAPIKeyRequest, ownerUserID string, maxActiveOrDisabled int) (*CreateAPIKeyResponse, error) {
	conn, err := m.db.Conn(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to acquire API key owner limit connection: %w", err)
	}
	defer conn.Close()

	if _, err := conn.ExecContext(ctx, "BEGIN IMMEDIATE"); err != nil {
		return nil, fmt.Errorf("failed to begin API key owner limit transaction: %w", err)
	}
	committed := false
	defer func() {
		if !committed {
			_, _ = conn.ExecContext(ctx, "ROLLBACK")
		}
	}()

	result, keyHash, validatedKey, err := m.createWithOwnerLimitInTransaction(ctx, conn, req, ownerUserID, maxActiveOrDisabled)
	if err != nil {
		return nil, err
	}
	if _, err := conn.ExecContext(ctx, "COMMIT"); err != nil {
		return nil, fmt.Errorf("failed to commit API key owner limit transaction: %w", err)
	}
	committed = true
	m.cacheValidatedKey(keyHash, validatedKey)
	return result, nil
}

func (m *Manager) createWithOwnerLimitInTransaction(ctx context.Context, exec apiKeyExecutor, req *CreateAPIKeyRequest, ownerUserID string, maxActiveOrDisabled int) (*CreateAPIKeyResponse, string, *ValidatedKey, error) {
	count, err := m.countActiveOrDisabledByOwner(ctx, exec, ownerUserID)
	if err != nil {
		return nil, "", nil, err
	}
	if count >= maxActiveOrDisabled {
		return nil, "", nil, ErrOwnerKeyLimitExceeded
	}

	return m.createRecord(ctx, exec, req)
}

// GetByID retrieves an API key by ID
func (m *Manager) GetByID(id int64) (*APIKey, error) {
	var key APIKey
	var createdAt, updatedAt string
	var lastUsedAt sql.NullString
	var description sql.NullString
	var ownerUserID sql.NullString
	var allowedEndpoints, allowedChannelsMsg, allowedChannelsResp, allowedChannelsGemini, allowedChannelsChat, allowedModels, modelAssignments sql.NullString

	err := m.db.QueryRow(m.convertQuery(`
		SELECT id, name, key_prefix, description, status, is_admin, rate_limit_rpm, owner_user_id,
			   allowed_endpoints, allowed_channels_msg, allowed_channels_resp, allowed_channels_gemini, allowed_channels_chat, allowed_models, model_assignments,
			   created_at, updated_at, last_used_at
		FROM api_keys
		WHERE id = ?
	`), id).Scan(&key.ID, &key.Name, &key.KeyPrefix, &description, &key.Status, &key.IsAdmin, &key.RateLimitRPM, &ownerUserID,
		&allowedEndpoints, &allowedChannelsMsg, &allowedChannelsResp, &allowedChannelsGemini, &allowedChannelsChat, &allowedModels, &modelAssignments,
		&createdAt, &updatedAt, &lastUsedAt)

	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get API key: %w", err)
	}

	if description.Valid {
		key.Description = description.String
	}
	key.OwnerUserID = nullStringValue(ownerUserID)
	key.CreatedAt = parseTimeString(createdAt)
	key.UpdatedAt = parseTimeString(updatedAt)
	if lastUsedAt.Valid {
		t := parseTimeString(lastUsedAt.String)
		key.LastUsedAt = &t
	}

	// Parse permission fields
	key.AllowedEndpoints = unmarshalStringSlice(allowedEndpoints)
	key.AllowedChannelsMsg = m.unmarshalChannelIDs(allowedChannelsMsg, "messages")
	key.AllowedChannelsResp = m.unmarshalChannelIDs(allowedChannelsResp, "responses")
	key.AllowedChannelsGemini = m.unmarshalChannelIDs(allowedChannelsGemini, "gemini")
	key.AllowedChannelsChat = m.unmarshalChannelIDs(allowedChannelsChat, "chat")
	key.AllowedModels = unmarshalStringSlice(allowedModels)
	key.ModelAssignments = unmarshalModelAssignments(modelAssignments)

	return &key, nil
}

// GetByIDForOwner retrieves an API key by ID only if it belongs to ownerUserID.
func (m *Manager) GetByIDForOwner(id int64, ownerUserID string) (*APIKey, error) {
	key, err := m.GetByID(id)
	if err != nil || key == nil {
		return key, err
	}
	if key.OwnerUserID != ownerUserID {
		return nil, nil
	}
	return key, nil
}

// List retrieves all API keys with optional filtering
func (m *Manager) List(filter *APIKeyFilter) (*APIKeyListResponse, error) {
	if filter == nil {
		filter = &APIKeyFilter{}
	}
	if filter.Limit <= 0 {
		filter.Limit = 100
	}
	if filter.Limit > 1000 {
		filter.Limit = 1000
	}
	if filter.ViewerUserID != "" && filter.ViewerRole != "admin" {
		filter.OwnerUserID = filter.ViewerUserID
	}

	var conditions []string
	var args []interface{}

	if filter.Status != "" {
		conditions = append(conditions, "status = ?")
		args = append(args, filter.Status)
	}
	if filter.OwnerUserID != "" {
		conditions = append(conditions, "owner_user_id = ?")
		args = append(args, filter.OwnerUserID)
	}

	whereClause := ""
	if len(conditions) > 0 {
		whereClause = "WHERE " + strings.Join(conditions, " AND ")
	}

	// Get total count
	countQuery := m.convertQuery(fmt.Sprintf("SELECT COUNT(*) FROM api_keys %s", whereClause))
	var total int64
	if err := m.db.QueryRow(countQuery, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("failed to count API keys: %w", err)
	}

	// Get records
	query := m.convertQuery(fmt.Sprintf(`
		SELECT id, name, key_prefix, description, status, is_admin, rate_limit_rpm, owner_user_id,
			   allowed_endpoints, allowed_channels_msg, allowed_channels_resp, allowed_channels_gemini, allowed_channels_chat, allowed_models, model_assignments,
			   created_at, updated_at, last_used_at
		FROM api_keys
		%s
		ORDER BY created_at DESC
		LIMIT ? OFFSET ?
	`, whereClause))

	args = append(args, filter.Limit, filter.Offset)

	rows, err := m.db.Query(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query API keys: %w", err)
	}
	defer rows.Close()

	var keys []APIKey
	for rows.Next() {
		var key APIKey
		var createdAt, updatedAt string
		var lastUsedAt sql.NullString
		var description sql.NullString
		var ownerUserID sql.NullString
		var allowedEndpoints, allowedChannelsMsg, allowedChannelsResp, allowedChannelsGemini, allowedChannelsChat, allowedModels, modelAssignments sql.NullString

		err := rows.Scan(&key.ID, &key.Name, &key.KeyPrefix, &description, &key.Status, &key.IsAdmin, &key.RateLimitRPM, &ownerUserID,
			&allowedEndpoints, &allowedChannelsMsg, &allowedChannelsResp, &allowedChannelsGemini, &allowedChannelsChat, &allowedModels, &modelAssignments,
			&createdAt, &updatedAt, &lastUsedAt)
		if err != nil {
			return nil, fmt.Errorf("failed to scan API key: %w", err)
		}

		if description.Valid {
			key.Description = description.String
		}
		key.OwnerUserID = nullStringValue(ownerUserID)
		key.CreatedAt = parseTimeString(createdAt)
		key.UpdatedAt = parseTimeString(updatedAt)
		if lastUsedAt.Valid {
			t := parseTimeString(lastUsedAt.String)
			key.LastUsedAt = &t
		}

		// Parse permission fields
		key.AllowedEndpoints = unmarshalStringSlice(allowedEndpoints)
		key.AllowedChannelsMsg = m.unmarshalChannelIDs(allowedChannelsMsg, "messages")
		key.AllowedChannelsResp = m.unmarshalChannelIDs(allowedChannelsResp, "responses")
		key.AllowedChannelsGemini = m.unmarshalChannelIDs(allowedChannelsGemini, "gemini")
		key.AllowedChannelsChat = m.unmarshalChannelIDs(allowedChannelsChat, "chat")
		key.AllowedModels = unmarshalStringSlice(allowedModels)
		key.ModelAssignments = unmarshalModelAssignments(modelAssignments)

		keys = append(keys, key)
	}

	return &APIKeyListResponse{
		Keys:    keys,
		Total:   total,
		HasMore: int64(filter.Offset+len(keys)) < total,
	}, nil
}

// CountActiveOrDisabledByOwner counts keys that still consume a user's key quota.
func (m *Manager) CountActiveOrDisabledByOwner(ownerUserID string) (int, error) {
	return m.countActiveOrDisabledByOwner(context.Background(), m.db, ownerUserID)
}

func (m *Manager) countActiveOrDisabledByOwner(ctx context.Context, exec apiKeyExecutor, ownerUserID string) (int, error) {
	var count int
	err := exec.QueryRowContext(ctx, m.convertQuery(`
		SELECT COUNT(*)
		FROM api_keys
		WHERE owner_user_id = ? AND status IN (?, ?)
	`), ownerUserID, StatusActive, StatusDisabled).Scan(&count)
	if err != nil {
		return 0, fmt.Errorf("failed to count owner API keys: %w", err)
	}
	return count, nil
}

// Update updates an API key's name, description, rate limit, and permissions
func (m *Manager) Update(id int64, req *UpdateAPIKeyRequest) (*APIKey, error) {
	if req.OwnerUserID != nil {
		return nil, fmt.Errorf("API key owner cannot be changed")
	}
	if req.IsAdmin != nil && *req.IsAdmin {
		current, err := m.GetByID(id)
		if err != nil {
			return nil, err
		}
		if current == nil {
			return nil, fmt.Errorf("API key not found")
		}
		if err := m.validateOwnerForAdminKey(current.OwnerUserID, true); err != nil {
			return nil, err
		}
	}

	current, err := m.GetByID(id)
	if err != nil {
		return nil, err
	}
	if current == nil {
		return nil, fmt.Errorf("API key not found")
	}
	candidate := &ValidatedKey{OwnerUserID: current.OwnerUserID, AllowedEndpoints: current.AllowedEndpoints, AllowedModels: current.AllowedModels, AllowedChannelsMsg: current.AllowedChannelsMsg, AllowedChannelsResp: current.AllowedChannelsResp, AllowedChannelsGemini: current.AllowedChannelsGemini, AllowedChannelsChat: current.AllowedChannelsChat, ModelAssignments: current.ModelAssignments}
	if req.AllowedEndpoints != nil {
		candidate.AllowedEndpoints = *req.AllowedEndpoints
	}
	if req.AllowedModels != nil {
		candidate.AllowedModels = *req.AllowedModels
	}
	if req.AllowedChannelsMsg != nil {
		candidate.AllowedChannelsMsg = *req.AllowedChannelsMsg
	}
	if req.AllowedChannelsResp != nil {
		candidate.AllowedChannelsResp = *req.AllowedChannelsResp
	}
	if req.AllowedChannelsGemini != nil {
		candidate.AllowedChannelsGemini = *req.AllowedChannelsGemini
	}
	if req.AllowedChannelsChat != nil {
		candidate.AllowedChannelsChat = *req.AllowedChannelsChat
	}
	if req.ModelAssignments != nil {
		candidate.ModelAssignments = *req.ModelAssignments
	}
	if req.ModelAssignments != nil || req.AllowedEndpoints != nil || req.AllowedModels != nil || req.AllowedChannelsMsg != nil || req.AllowedChannelsResp != nil || req.AllowedChannelsGemini != nil || req.AllowedChannelsChat != nil {
		if err := m.validateModelAssignments(candidate); err != nil {
			return nil, err
		}
	}
	// Build update query dynamically
	var updates []string
	var args []interface{}
	permissionsChanged := false

	if req.Name != nil {
		updates = append(updates, "name = ?")
		args = append(args, *req.Name)
	}
	if req.Description != nil {
		updates = append(updates, "description = ?")
		args = append(args, *req.Description)
	}
	if req.RateLimitRPM != nil {
		updates = append(updates, "rate_limit_rpm = ?")
		args = append(args, *req.RateLimitRPM)
	}
	if req.IsAdmin != nil {
		updates = append(updates, "is_admin = ?")
		args = append(args, *req.IsAdmin)
	}

	if req.ModelAssignments != nil {
		updates = append(updates, "model_assignments = ?")
		args = append(args, marshalJSONNullable(*req.ModelAssignments))
		permissionsChanged = true
	}

	// Handle permission fields
	if req.AllowedEndpoints != nil {
		updates = append(updates, "allowed_endpoints = ?")
		args = append(args, marshalJSONNullable(*req.AllowedEndpoints))
		permissionsChanged = true
	}
	if req.AllowedChannelsMsg != nil {
		updates = append(updates, "allowed_channels_msg = ?")
		args = append(args, marshalJSONNullable(*req.AllowedChannelsMsg))
		permissionsChanged = true
	}
	if req.AllowedChannelsResp != nil {
		updates = append(updates, "allowed_channels_resp = ?")
		args = append(args, marshalJSONNullable(*req.AllowedChannelsResp))
		permissionsChanged = true
	}
	if req.AllowedChannelsGemini != nil {
		updates = append(updates, "allowed_channels_gemini = ?")
		args = append(args, marshalJSONNullable(*req.AllowedChannelsGemini))
		permissionsChanged = true
	}
	if req.AllowedChannelsChat != nil {
		updates = append(updates, "allowed_channels_chat = ?")
		args = append(args, marshalJSONNullable(*req.AllowedChannelsChat))
		permissionsChanged = true
	}
	if req.AllowedModels != nil {
		updates = append(updates, "allowed_models = ?")
		args = append(args, marshalJSONNullable(*req.AllowedModels))
		permissionsChanged = true
	}

	if len(updates) == 0 {
		return m.GetByID(id)
	}

	updates = append(updates, "updated_at = ?")
	args = append(args, time.Now())
	args = append(args, id)

	query := m.convertQuery(fmt.Sprintf("UPDATE api_keys SET %s WHERE id = ?", strings.Join(updates, ", ")))
	result, err := m.db.Exec(query, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to update API key: %w", err)
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return nil, fmt.Errorf("API key not found")
	}

	// Update cache if name, rate limit, or permissions changed
	if req.Name != nil || req.RateLimitRPM != nil || req.IsAdmin != nil || permissionsChanged {
		m.refreshCache()
	}

	return m.GetByID(id)
}

// Delete revokes an API key while retaining its row for auditability.
func (m *Manager) Delete(id int64) error {
	return m.SetStatus(id, StatusRevoked)
}

// Rotate replaces the secret for an existing API key while preserving its record and metadata.
// The full new key is returned once, matching Create's one-time secret behavior.
func (m *Manager) Rotate(id int64) (*CreateAPIKeyResponse, error) {
	newKey, err := generateKey()
	if err != nil {
		return nil, fmt.Errorf("failed to generate key: %w", err)
	}
	newKeyHash := hashKey(newKey)
	newKeyPrefix := getKeyPrefix(newKey)
	now := time.Now()

	rotated, err := m.GetByID(id)
	if err != nil {
		return nil, err
	}
	if rotated == nil {
		return nil, fmt.Errorf("API key not found")
	}

	tx, err := m.db.Begin()
	if err != nil {
		return nil, fmt.Errorf("failed to begin rotate transaction: %w", err)
	}
	defer tx.Rollback()

	var oldKeyHash, currentStatus string
	err = tx.QueryRow(m.convertQuery("SELECT key_hash, status FROM api_keys WHERE id = ?"), id).Scan(&oldKeyHash, &currentStatus)
	if err == sql.ErrNoRows {
		return nil, fmt.Errorf("API key not found")
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get API key: %w", err)
	}
	if currentStatus == StatusRevoked {
		return nil, fmt.Errorf("cannot rotate a revoked key")
	}

	result, err := tx.Exec(m.convertQuery(`
		UPDATE api_keys SET key_hash = ?, key_prefix = ?, updated_at = ? WHERE id = ?
	`), newKeyHash, newKeyPrefix, now, id)
	if err != nil {
		return nil, fmt.Errorf("failed to rotate API key: %w", err)
	}
	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return nil, fmt.Errorf("API key not found")
	}

	if err := tx.Commit(); err != nil {
		return nil, fmt.Errorf("failed to commit API key rotation: %w", err)
	}

	m.mu.Lock()
	delete(m.cache, oldKeyHash)
	if currentStatus == StatusActive {
		m.cache[newKeyHash] = &ValidatedKey{
			ID:                    rotated.ID,
			Name:                  rotated.Name,
			IsAdmin:               rotated.IsAdmin,
			RateLimitRPM:          rotated.RateLimitRPM,
			OwnerUserID:           rotated.OwnerUserID,
			AllowedEndpoints:      rotated.AllowedEndpoints,
			AllowedChannelsMsg:    rotated.AllowedChannelsMsg,
			AllowedChannelsResp:   rotated.AllowedChannelsResp,
			AllowedChannelsGemini: rotated.AllowedChannelsGemini,
			AllowedChannelsChat:   rotated.AllowedChannelsChat,
			AllowedModels:         rotated.AllowedModels,
			ModelAssignments:      rotated.ModelAssignments,
		}
	}
	m.mu.Unlock()

	rotated.KeyPrefix = newKeyPrefix
	rotated.UpdatedAt = now

	return &CreateAPIKeyResponse{
		APIKey: *rotated,
		Key:    newKey,
	}, nil
}

// SetStatus updates the status of an API key
func (m *Manager) SetStatus(id int64, status string) error {
	if status != StatusActive && status != StatusDisabled && status != StatusRevoked {
		return fmt.Errorf("invalid status: %s", status)
	}

	result, err := m.db.Exec(m.convertQuery(`
		UPDATE api_keys SET status = ?, updated_at = ? WHERE id = ?
	`), status, time.Now(), id)
	if err != nil {
		return fmt.Errorf("failed to update API key status: %w", err)
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return fmt.Errorf("API key not found")
	}

	// Refresh cache to reflect status change
	m.refreshCache()

	return nil
}

// Enable enables a disabled API key
func (m *Manager) Enable(id int64) error {
	// Check current status - can only enable disabled keys
	var currentStatus string
	err := m.db.QueryRow(m.convertQuery("SELECT status FROM api_keys WHERE id = ?"), id).Scan(&currentStatus)
	if err == sql.ErrNoRows {
		return fmt.Errorf("API key not found")
	}
	if err != nil {
		return fmt.Errorf("failed to get API key: %w", err)
	}

	if currentStatus == StatusRevoked {
		return fmt.Errorf("cannot enable a revoked key")
	}
	if currentStatus == StatusActive {
		return nil // Already active
	}

	return m.SetStatus(id, StatusActive)
}

// Disable disables an API key (can be re-enabled)
func (m *Manager) Disable(id int64) error {
	var currentStatus string
	err := m.db.QueryRow(m.convertQuery("SELECT status FROM api_keys WHERE id = ?"), id).Scan(&currentStatus)
	if err == sql.ErrNoRows {
		return fmt.Errorf("API key not found")
	}
	if err != nil {
		return fmt.Errorf("failed to get API key: %w", err)
	}

	if currentStatus == StatusRevoked {
		return fmt.Errorf("cannot disable a revoked key")
	}

	return m.SetStatus(id, StatusDisabled)
}

// Revoke permanently revokes an API key (cannot be re-enabled)
func (m *Manager) Revoke(id int64) error {
	return m.SetStatus(id, StatusRevoked)
}

// Validate validates an API key and returns the key metadata if valid
// Returns nil if the key is invalid or not found
func (m *Manager) Validate(key string) *ValidatedKey {
	if key == "" {
		return nil
	}

	keyHash := hashKey(key)

	// Check cache first
	m.mu.RLock()
	if vk, ok := m.cache[keyHash]; ok {
		m.mu.RUnlock()
		ownerRole, ok := m.validateOwner(vk.OwnerUserID, vk.IsAdmin)
		if !ok {
			return nil
		}
		vk = m.withOwnerPolicy(vk, ownerRole)
		if vk == nil {
			return nil
		}
		// Update last_used_at asynchronously
		go m.updateLastUsed(vk.ID)
		return vk
	}
	m.mu.RUnlock()

	// Not in cache, check database (might be a newly created key)
	var id int64
	var name, status string
	var isAdmin bool
	var rateLimitRPM int
	var ownerUserID sql.NullString
	var allowedEndpoints, allowedChannelsMsg, allowedChannelsResp, allowedChannelsGemini, allowedChannelsChat, allowedModels, modelAssignments sql.NullString

	err := m.db.QueryRow(m.convertQuery(`
		SELECT id, name, status, is_admin, rate_limit_rpm, owner_user_id,
			   allowed_endpoints, allowed_channels_msg, allowed_channels_resp, allowed_channels_gemini, allowed_channels_chat, allowed_models, model_assignments
		FROM api_keys
		WHERE key_hash = ?
	`), keyHash).Scan(&id, &name, &status, &isAdmin, &rateLimitRPM,
		&ownerUserID, &allowedEndpoints, &allowedChannelsMsg, &allowedChannelsResp, &allowedChannelsGemini, &allowedChannelsChat, &allowedModels, &modelAssignments)

	if err != nil || status != StatusActive {
		return nil
	}
	ownerID := nullStringValue(ownerUserID)
	ownerRole, ok := m.validateOwner(ownerID, isAdmin)
	if !ok {
		return nil
	}

	vk := &ValidatedKey{
		ID:                    id,
		Name:                  name,
		IsAdmin:               isAdmin,
		RateLimitRPM:          rateLimitRPM,
		OwnerUserID:           ownerID,
		AllowedEndpoints:      unmarshalStringSlice(allowedEndpoints),
		AllowedChannelsMsg:    m.unmarshalChannelIDs(allowedChannelsMsg, "messages"),
		AllowedChannelsResp:   m.unmarshalChannelIDs(allowedChannelsResp, "responses"),
		AllowedChannelsGemini: m.unmarshalChannelIDs(allowedChannelsGemini, "gemini"),
		AllowedChannelsChat:   m.unmarshalChannelIDs(allowedChannelsChat, "chat"),
		AllowedModels:         unmarshalStringSlice(allowedModels),
		ModelAssignments:      unmarshalModelAssignments(modelAssignments),
	}
	vk = m.withOwnerPolicy(vk, ownerRole)
	if vk == nil {
		return nil
	}

	// Add to cache
	m.mu.Lock()
	cached := *vk
	cached.OwnerRole = ""
	cached.OwnerAllowedEndpoints = nil
	cached.OwnerAllowedModels = nil
	m.cache[keyHash] = &cached
	m.mu.Unlock()

	// Update last_used_at asynchronously
	go m.updateLastUsed(id)

	return vk
}

// updateLastUsed updates the last_used_at timestamp for a key
// Uses retry logic to handle database busy errors
func (m *Manager) updateLastUsed(id int64) {
	maxRetries := 3
	for i := 0; i < maxRetries; i++ {
		_, err := m.db.Exec(m.convertQuery("UPDATE api_keys SET last_used_at = ? WHERE id = ?"), time.Now(), id)
		if err == nil {
			return
		}
		// If database is busy, wait a bit and retry
		if i < maxRetries-1 {
			time.Sleep(time.Duration(50*(i+1)) * time.Millisecond)
		}
	}
	// Silently ignore if all retries fail - this is a non-critical update
}

// parseTimeString parses a time string from SQLite
func parseTimeString(s string) time.Time {
	if s == "" {
		return time.Time{}
	}

	// Strip monotonic clock part if present
	if idx := strings.Index(s, " m="); idx != -1 {
		s = s[:idx]
	}

	formats := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05.999999999 +0800 CST",
		"2006-01-02T15:04:05.999999999-07:00",
		"2006-01-02T15:04:05-07:00",
		"2006-01-02T15:04:05Z",
		"2006-01-02 15:04:05",
	}

	for _, format := range formats {
		if t, err := time.Parse(format, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

// marshalJSONNullable marshals a slice to JSON for database storage
// Returns sql.NullString with Valid=false if slice is nil or empty
func marshalJSONNullable(v interface{}) sql.NullString {
	if v == nil {
		return sql.NullString{}
	}

	data, err := json.Marshal(v)
	if err != nil || string(data) == "null" || string(data) == "[]" {
		return sql.NullString{}
	}
	return sql.NullString{String: string(data), Valid: true}
}

func nullStringFromValue(value string) sql.NullString {
	if strings.TrimSpace(value) == "" {
		return sql.NullString{}
	}
	return sql.NullString{String: strings.TrimSpace(value), Valid: true}
}

func nullStringValue(value sql.NullString) string {
	if !value.Valid {
		return ""
	}
	return value.String
}

// validateOwner reports whether the key's owner may use it, and the owner's current role.
func (m *Manager) validateOwner(ownerUserID string, isAdmin bool) (role string, ok bool) {
	if strings.TrimSpace(ownerUserID) == "" {
		return "", true
	}
	m.mu.RLock()
	resolver := m.ownerStatusResolver
	m.mu.RUnlock()
	if resolver == nil {
		return "", true
	}
	active, role, err := resolver(ownerUserID)
	if err != nil || !active {
		return "", false
	}
	return role, !isAdmin || role == "admin"
}

// withOwnerPolicy returns a copy of vk carrying the owner's current role and limits.
func (m *Manager) withOwnerPolicy(vk *ValidatedKey, ownerRole string) *ValidatedKey {
	if vk == nil || strings.TrimSpace(vk.OwnerUserID) == "" {
		return vk
	}
	withPolicy := *vk
	withPolicy.OwnerRole = ownerRole
	m.mu.RLock()
	resolver := m.ownerPolicyResolver
	m.mu.RUnlock()
	if resolver == nil {
		return &withPolicy
	}

	allowedEndpoints, allowedModels, err := resolver(vk.OwnerUserID)
	if err != nil {
		return nil
	}
	withPolicy.OwnerAllowedEndpoints = append([]string(nil), allowedEndpoints...)
	withPolicy.OwnerAllowedModels = append([]string(nil), allowedModels...)
	return &withPolicy
}

func (m *Manager) validateOwnerForAdminKey(ownerUserID string, isAdmin bool) error {
	if !isAdmin || strings.TrimSpace(ownerUserID) == "" {
		return nil
	}
	m.mu.RLock()
	resolver := m.ownerStatusResolver
	m.mu.RUnlock()
	if resolver == nil {
		return nil
	}

	active, role, err := resolver(ownerUserID)
	if err != nil {
		return fmt.Errorf("failed to resolve API key owner: %w", err)
	}
	if !active {
		return fmt.Errorf("API key owner is disabled")
	}
	if role != "admin" {
		return fmt.Errorf("admin API keys may only be owned by admin users")
	}
	return nil
}

// unmarshalStringSlice unmarshals a JSON string slice from database
func unmarshalStringSlice(s sql.NullString) []string {
	if !s.Valid || s.String == "" || s.String == "null" || s.String == "[]" {
		return nil
	}
	var result []string
	if err := json.Unmarshal([]byte(s.String), &result); err != nil {
		return nil
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// unmarshalIntSlice unmarshals a JSON int slice from database
func unmarshalIntSlice(s sql.NullString) []int {
	if !s.Valid || s.String == "" || s.String == "null" || s.String == "[]" {
		return nil
	}
	var result []int
	if err := json.Unmarshal([]byte(s.String), &result); err != nil {
		return nil
	}
	if len(result) == 0 {
		return nil
	}
	return result
}

// SetChannelIDResolver sets the resolver function for migrating channel indices to IDs.
// This should be called after ConfigManager is initialized.
// IMPORTANT: This triggers a cache refresh to re-migrate any legacy int-based permissions
// that may have been cached with sentinels before the resolver was available.
func (m *Manager) SetChannelIDResolver(resolver ChannelIDResolver) {
	m.mu.Lock()
	m.channelIDResolver = resolver
	m.mu.Unlock()

	// Refresh cache to re-process any legacy data with the new resolver
	if err := m.refreshCache(); err != nil {
		log.Printf("Warning: failed to refresh API key cache after setting resolver: %v", err)
	}
}

// InvalidChannelSentinel is the prefix used for fail-closed channel IDs.
// Channel IDs starting with this prefix are reserved and will never match real channels.
const InvalidChannelSentinel = "__invalid_"

// unmarshalChannelIDs performs tolerant decoding of channel permissions from database.
// It tries to parse as []string first, then falls back to []int with migration.
// endpointType: "messages", "responses", or "gemini" (used for migration resolution)
// Returns []string of channel IDs. Uses "__invalid_idx_N__" sentinel for unmappable indices (fail-closed).
// IMPORTANT: Never returns nil when a restriction payload exists but can't be interpreted - returns deny-all marker instead.
func (m *Manager) unmarshalChannelIDs(s sql.NullString, endpointType string) []string {
	if !s.Valid || s.String == "" || s.String == "null" || s.String == "[]" {
		return nil
	}

	// Try parsing as []string first (new format)
	var stringResult []string
	if err := json.Unmarshal([]byte(s.String), &stringResult); err == nil && len(stringResult) > 0 {
		// Successfully parsed as []string - treat as channel IDs
		// Do NOT try to detect "numeric strings" - channel IDs can be any string including numeric ones
		return stringResult
	}

	// Try parsing as []int (legacy format) and migrate
	var intResult []int
	if err := json.Unmarshal([]byte(s.String), &intResult); err == nil && len(intResult) > 0 {
		return m.migrateChannelIndices(intResult, endpointType)
	}

	// FAIL-CLOSED: If we can't parse but data exists, return a deny-all sentinel
	// This prevents malformed data from becoming "unrestricted"
	log.Printf("Warning: failed to parse channel permissions (fail-closed): %s", s.String)
	return []string{InvalidChannelSentinel + "parse_error__"}
}

// migrateChannelIndices converts legacy channel indices to stable channel IDs.
// Uses InvalidChannelSentinel for indices that can't be resolved (fail-closed).
func (m *Manager) migrateChannelIndices(indices []int, endpointType string) []string {
	if len(indices) == 0 {
		return nil
	}

	result := make([]string, 0, len(indices))
	for _, idx := range indices {
		var channelID string
		if m.channelIDResolver != nil {
			channelID = m.channelIDResolver(endpointType, idx)
		}
		if channelID == "" {
			// Fail-closed: use sentinel that will never match a real channel
			channelID = fmt.Sprintf("%sidx_%d__", InvalidChannelSentinel, idx)
			log.Printf("Warning: cannot resolve channel index %d for %s, using sentinel (access will be denied)", idx, endpointType)
		}
		result = append(result, channelID)
	}
	return result
}

// ListIDsByOwnerUserIDs returns all API key IDs (including revoked/disabled historical keys)
// owned by any of the given user IDs, paginating beyond 1,000 rows.
func (m *Manager) ListIDsByOwnerUserIDs(ctx context.Context, ownerUserIDs []string) ([]int64, error) {
	if m == nil || m.db == nil || len(ownerUserIDs) == 0 {
		return nil, nil
	}
	if ctx == nil {
		ctx = context.Background()
	}

	owners := make([]string, 0, len(ownerUserIDs))
	seenOwners := make(map[string]struct{}, len(ownerUserIDs))
	for _, raw := range ownerUserIDs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if _, exists := seenOwners[trimmed]; exists {
			continue
		}
		seenOwners[trimmed] = struct{}{}
		owners = append(owners, trimmed)
	}
	if len(owners) == 0 {
		return nil, nil
	}

	const pageSize = 1000
	var ids []int64
	var lastID int64
	hasLastID := false

	placeholders := make([]string, len(owners))
	baseArgs := make([]interface{}, len(owners))
	for i, owner := range owners {
		placeholders[i] = "?"
		baseArgs[i] = owner
	}
	inClause := strings.Join(placeholders, ", ")

	for {
		args := make([]interface{}, 0, len(baseArgs)+2)
		args = append(args, baseArgs...)
		query := fmt.Sprintf(`SELECT id FROM api_keys WHERE owner_user_id IN (%s)`, inClause)
		if hasLastID {
			query += ` AND id > ?`
			args = append(args, lastID)
		}
		query += ` ORDER BY id ASC LIMIT ?`
		args = append(args, pageSize)

		rows, err := m.db.QueryContext(ctx, m.convertQuery(query), args...)
		if err != nil {
			return nil, fmt.Errorf("failed to list API key IDs by owner: %w", err)
		}

		pageCount := 0
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, fmt.Errorf("failed to scan API key ID: %w", err)
			}
			ids = append(ids, id)
			lastID = id
			hasLastID = true
			pageCount++
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, fmt.Errorf("failed to iterate API key IDs: %w", err)
		}
		if err := rows.Close(); err != nil {
			return nil, fmt.Errorf("failed to close API key IDs rows: %w", err)
		}

		if pageCount < pageSize {
			break
		}
	}

	return ids, nil
}
