package requestlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
	_ "github.com/lib/pq"
)

const (
	ArchiveErrUnreachable      = "archive_unreachable"
	ArchiveErrSchemaInvalid    = "archive_schema_invalid"
	ArchiveErrSelfTarget       = "archive_self_target"
	ArchiveErrTimeout          = "archive_timeout"
	ArchiveErrIntegrity        = "archive_integrity_error"
	ArchiveErrInventoryFailed  = "inventory_lookup_failed"
	ArchiveErrInventoryTimeout = "inventory_lookup_timeout"
)

const (
	archivePingTimeout     = 5 * time.Second
	archiveReadTimeout     = 10 * time.Second
	archiveBatchTimeout    = 30 * time.Second
	archiveRevalidateAfter = 5 * time.Second
)

var (
	// ErrArchiveUnavailable indicates Archive PostgreSQL is unconfigured, unready, or unreachable.
	ErrArchiveUnavailable = errors.New("archive_unavailable")
	// ErrArchiveIntegrity indicates Primary marks a request archived but the row is missing in Archive PG.
	ErrArchiveIntegrity = errors.New("archive_integrity_error")
)

// ArchiveSchemaDDL is the operator provisioning DDL for the dedicated Archive PostgreSQL database.
const ArchiveSchemaDDL = `
CREATE SCHEMA IF NOT EXISTS cc_archive;

CREATE TABLE IF NOT EXISTS cc_archive.request_debug_logs (
    request_id TEXT PRIMARY KEY,
    request_method TEXT NOT NULL,
    request_path TEXT NOT NULL,
    request_headers BYTEA,
    request_removed_headers BYTEA,
    request_modified_headers BYTEA,
    request_body BYTEA,
    request_body_size INTEGER,
    response_status INTEGER,
    response_headers BYTEA,
    response_body BYTEA,
    response_body_size INTEGER,
    created_at TIMESTAMPTZ,
    capture_seq BIGINT NOT NULL,
    local_purge_seq BIGINT NOT NULL DEFAULT 0
);

CREATE INDEX IF NOT EXISTS idx_cc_archive_debug_logs_created
    ON cc_archive.request_debug_logs(created_at);
`

const archiveUpsertSQL = `
INSERT INTO cc_archive.request_debug_logs (
	request_id, request_method, request_path,
	request_headers, request_removed_headers, request_modified_headers,
	request_body, request_body_size,
	response_status, response_headers, response_body, response_body_size,
	created_at, capture_seq, local_purge_seq
) VALUES (
	$1, $2, $3,
	$4, $5, $6,
	$7, $8,
	$9, $10, $11, $12,
	$13, $14, $15
)
ON CONFLICT (request_id) DO UPDATE SET
	request_method = EXCLUDED.request_method,
	request_path = EXCLUDED.request_path,
	request_headers = EXCLUDED.request_headers,
	request_removed_headers = EXCLUDED.request_removed_headers,
	request_modified_headers = EXCLUDED.request_modified_headers,
	request_body = EXCLUDED.request_body,
	request_body_size = EXCLUDED.request_body_size,
	response_status = EXCLUDED.response_status,
	response_headers = EXCLUDED.response_headers,
	response_body = EXCLUDED.response_body,
	response_body_size = EXCLUDED.response_body_size,
	created_at = EXCLUDED.created_at,
	capture_seq = EXCLUDED.capture_seq,
	local_purge_seq = EXCLUDED.local_purge_seq
WHERE
	(EXCLUDED.capture_seq = cc_archive.request_debug_logs.capture_seq
		AND EXCLUDED.local_purge_seq < cc_archive.request_debug_logs.local_purge_seq)
	OR
	(EXCLUDED.capture_seq > cc_archive.request_debug_logs.capture_seq
		AND (EXCLUDED.local_purge_seq = 0 OR cc_archive.request_debug_logs.local_purge_seq > 0))
	OR
	(EXCLUDED.local_purge_seq = 0
		AND cc_archive.request_debug_logs.local_purge_seq > 0)
`

type archiveColumnSpec struct {
	name     string
	dataType string
	notNull  bool
}

var expectedArchiveColumns = []archiveColumnSpec{
	{name: "request_id", dataType: "text", notNull: true},
	{name: "request_method", dataType: "text", notNull: true},
	{name: "request_path", dataType: "text", notNull: true},
	{name: "request_headers", dataType: "bytea", notNull: false},
	{name: "request_removed_headers", dataType: "bytea", notNull: false},
	{name: "request_modified_headers", dataType: "bytea", notNull: false},
	{name: "request_body", dataType: "bytea", notNull: false},
	{name: "request_body_size", dataType: "integer", notNull: false},
	{name: "response_status", dataType: "integer", notNull: false},
	{name: "response_headers", dataType: "bytea", notNull: false},
	{name: "response_body", dataType: "bytea", notNull: false},
	{name: "response_body_size", dataType: "integer", notNull: false},
	{name: "created_at", dataType: "timestamp with time zone", notNull: false},
	{name: "capture_seq", dataType: "bigint", notNull: true},
	{name: "local_purge_seq", dataType: "bigint", notNull: true},
}

// ArchiveSelector defines the user IDs and explicit API key IDs targeted for archiving.
type ArchiveSelector struct {
	UserIDs   []string
	APIKeyIDs []int64
}

// ArchiveConfig configures the isolated Archive PostgreSQL pool and background worker.
type ArchiveConfig struct {
	DatabaseURL         string
	Interval            time.Duration
	BatchSize           int
	MaxBatchesPerPass   int
	PassByteBudgetBytes int64
	SelectorProvider    func() ArchiveSelector
	UserKeyResolver     func(ctx context.Context, userIDs []string) ([]int64, error)
	DialPool            func(dsn string) (*sql.DB, error)
}

// ArchiveWorkerStatus exposes safe read-only archive status without credentials or driver text.
type ArchiveWorkerStatus struct {
	ArchiveConfigured        bool       `json:"archiveConfigured"`
	ArchiveConnected         bool       `json:"archiveConnected"`
	ArchiveSchemaReady       bool       `json:"archiveSchemaReady"`
	ArchiveLastSuccessAt     *time.Time `json:"archiveLastSuccessAt"`
	ArchiveLastErrorCategory string     `json:"archiveLastErrorCategory"`
	ArchivePendingCount      *int64     `json:"archivePendingCount"`
	ArchiveOldestPendingAt   *time.Time `json:"archiveOldestPendingAt"`
	ArchiveInventoryError    string     `json:"archiveInventoryError,omitempty"`
}

type archiveCategorizedError struct {
	category string
	cause    error
}

func (e *archiveCategorizedError) Error() string {
	return e.category
}

func (e *archiveCategorizedError) Unwrap() error {
	return e.cause
}

type nullableBytes struct {
	Data  []byte
	Valid bool
}

func (nb *nullableBytes) Scan(value interface{}) error {
	if value == nil {
		nb.Data = nil
		nb.Valid = false
		return nil
	}
	switch v := value.(type) {
	case []byte:
		if len(v) == 0 {
			nb.Data = []byte{}
		} else {
			nb.Data = make([]byte, len(v))
			copy(nb.Data, v)
		}
		nb.Valid = true
		return nil
	case string:
		nb.Data = []byte(v)
		nb.Valid = true
		return nil
	default:
		return fmt.Errorf("cannot scan %T into nullableBytes", value)
	}
}

type archiveDebugRow struct {
	requestID          string
	requestMethod      string
	requestPath        string
	requestHeaders     nullableBytes
	requestRemoved     nullableBytes
	requestModified    nullableBytes
	requestBody        nullableBytes
	requestBodySize    sql.NullInt64
	responseStatus     sql.NullInt64
	responseHeaders    nullableBytes
	responseBody       nullableBytes
	responseBodySize   sql.NullInt64
	createdAt          nullableTimestamp
	captureSeq         int64
	localPurgeSeq      int64
}

type archiveState struct {
	mu                 sync.Mutex
	passMu             sync.Mutex
	cfg                ArchiveConfig
	configured         bool
	db                 *sql.DB
	ownsDB             bool
	validator          func(ctx context.Context, db *sql.DB) error
	upsertQuery        string
	readQuery          string
	connected          bool
	schemaReady        bool
	lastSuccessAt      *time.Time
	lastErrorCategory  string
	lastValidatedAt    time.Time
	primarySchemaReady bool
	workerCancel       context.CancelFunc
	workerWg           sync.WaitGroup
}

func (m *Manager) ensureArchiveState() *archiveState {
	if m.archive == nil {
		m.archive = &archiveState{
			validator:   validateArchiveDatabase,
			upsertQuery: archiveUpsertSQL,
			readQuery: `
				SELECT request_id, request_method, request_path,
				       request_headers, request_removed_headers, request_modified_headers,
				       request_body, request_body_size,
				       response_status, response_headers, response_body, response_body_size,
				       created_at
				FROM cc_archive.request_debug_logs
				WHERE request_id = $1
			`,
		}
	}
	return m.archive
}

// ConfigureArchive initializes the isolated Archive PostgreSQL pool non-fatally.
// Startup succeeds even if Archive PostgreSQL is currently unreachable or not yet provisioned.
func (m *Manager) ConfigureArchive(cfg ArchiveConfig) {
	state := m.ensureArchiveState()
	normalized := normalizeArchiveConfig(cfg)

	var oldDB *sql.DB
	var oldOwns bool

	state.mu.Lock()
	oldDB = state.db
	oldOwns = state.ownsDB
	state.cfg = normalized
	state.configured = normalized.DatabaseURL != ""
	state.db = nil
	state.ownsDB = false
	state.connected = false
	state.schemaReady = false
	state.lastErrorCategory = ""
	state.lastValidatedAt = time.Time{}

	if !state.configured {
		state.mu.Unlock()
		if oldDB != nil && oldOwns {
			_ = oldDB.Close()
		}
		return
	}

	dial := normalized.DialPool
	if dial == nil {
		dial = openArchivePool
	}
	db, err := dial(normalized.DatabaseURL)
	if err != nil {
		state.lastErrorCategory = ArchiveErrUnreachable
		state.mu.Unlock()
		log.Printf("⚠️ Archive PostgreSQL pool initialization failed (%s): category=%s",
			database.MaskConnString(normalized.DatabaseURL), ArchiveErrUnreachable)
		if oldDB != nil && oldOwns {
			_ = oldDB.Close()
		}
		return
	}

	state.db = db
	state.ownsDB = true
	state.mu.Unlock()

	if oldDB != nil && oldOwns {
		_ = oldDB.Close()
	}

	log.Printf("🗄️ Archive PostgreSQL pool configured: %s", database.MaskConnString(normalized.DatabaseURL))
}

func normalizeArchiveConfig(cfg ArchiveConfig) ArchiveConfig {
	cfg.DatabaseURL = strings.TrimSpace(cfg.DatabaseURL)
	if cfg.Interval <= 0 {
		cfg.Interval = 300 * time.Second
	}
	if cfg.BatchSize < 1 {
		cfg.BatchSize = 200
	} else if cfg.BatchSize > 1000 {
		cfg.BatchSize = 1000
	}
	if cfg.MaxBatchesPerPass <= 0 {
		cfg.MaxBatchesPerPass = 20
	}
	if cfg.PassByteBudgetBytes <= 0 {
		cfg.PassByteBudgetBytes = 128 * 1024 * 1024
	}
	return cfg
}

func openArchivePool(archiveURL string) (*sql.DB, error) {
	db, err := sql.Open("postgres", archiveURL)
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(4)
	db.SetMaxIdleConns(2)
	db.SetConnMaxLifetime(5 * time.Minute)
	db.SetConnMaxIdleTime(1 * time.Minute)
	return db, nil
}

// StartArchiveWorker starts the background archive transfer loop using the provided parent context.
func (m *Manager) StartArchiveWorker(ctx context.Context) {
	state := m.ensureArchiveState()
	state.mu.Lock()
	if !state.configured || state.workerCancel != nil {
		state.mu.Unlock()
		return
	}
	if ctx == nil {
		ctx = context.Background()
	}
	workerCtx, cancel := context.WithCancel(ctx)
	interval := state.cfg.Interval
	state.workerCancel = cancel
	state.workerWg.Add(1)
	state.mu.Unlock()

	go func() {
		defer state.workerWg.Done()

		// Validate/probe immediately on startup (non-fatal) so status is populated promptly.
		if err := m.RunArchivePass(workerCtx); err != nil && workerCtx.Err() == nil {
			log.Printf("⚠️ Initial archive pass error (category=%s)", categorizeArchiveError(err))
		}

		ticker := time.NewTicker(interval)
		defer ticker.Stop()

		for {
			select {
			case <-workerCtx.Done():
				return
			case <-ticker.C:
				if err := m.RunArchivePass(workerCtx); err != nil && workerCtx.Err() == nil {
					log.Printf("⚠️ Archive pass error (category=%s)", categorizeArchiveError(err))
				}
			}
		}
	}()
}

// CloseArchive cancels the archive worker, waits for it to exit within ctx, and closes the Archive pool.
func (m *Manager) CloseArchive(ctx context.Context) {
	if m == nil || m.archive == nil {
		return
	}
	if ctx == nil {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
	}

	state := m.archive
	state.mu.Lock()
	cancelWorker := state.workerCancel
	state.workerCancel = nil
	state.mu.Unlock()

	if cancelWorker != nil {
		cancelWorker()
	}

	done := make(chan struct{})
	go func() {
		state.workerWg.Wait()
		close(done)
	}()

	select {
	case <-done:
	case <-ctx.Done():
		log.Printf("⚠️ Timed out waiting for archive worker exit during shutdown")
	}

	state.mu.Lock()
	db := state.db
	owns := state.ownsDB
	state.db = nil
	state.ownsDB = false
	state.connected = false
	state.schemaReady = false
	state.mu.Unlock()

	if db != nil && owns {
		if err := db.Close(); err != nil {
			log.Printf("⚠️ Error closing archive database pool: %v", err)
		}
	}
}

// GetArchiveWorkerStatus returns safe read-only worker status and Primary pending inventory.
func (m *Manager) GetArchiveWorkerStatus(ctx context.Context) ArchiveWorkerStatus {
	if ctx == nil {
		ctx = context.Background()
	}
	if m == nil || m.archive == nil {
		return ArchiveWorkerStatus{}
	}

	state := m.archive
	state.mu.Lock()
	status := ArchiveWorkerStatus{
		ArchiveConfigured:        state.configured,
		ArchiveConnected:         state.connected,
		ArchiveSchemaReady:       state.schemaReady,
		ArchiveLastErrorCategory: state.lastErrorCategory,
	}
	if state.lastSuccessAt != nil {
		ts := *state.lastSuccessAt
		status.ArchiveLastSuccessAt = &ts
	}
	cfg := state.cfg
	state.mu.Unlock()

	keyIDs, err := m.resolveArchiveTargetKeyIDs(ctx, cfg)
	if err != nil {
		status.ArchivePendingCount = nil
		status.ArchiveOldestPendingAt = nil
		status.ArchiveInventoryError = categorizeInventoryError(err)
		return status
	}
	if len(keyIDs) == 0 {
		zero := int64(0)
		status.ArchivePendingCount = &zero
		return status
	}

	pendingCount, oldestAt, err := m.queryPrimaryArchiveInventory(ctx, keyIDs)
	if err != nil {
		status.ArchivePendingCount = nil
		status.ArchiveOldestPendingAt = nil
		status.ArchiveInventoryError = categorizeInventoryError(err)
		return status
	}

	status.ArchivePendingCount = &pendingCount
	status.ArchiveOldestPendingAt = oldestAt
	return status
}

func categorizeInventoryError(err error) string {
	if err == nil {
		return ""
	}
	if categorizeTimeoutOrUnreachable(err) == ArchiveErrTimeout {
		return ArchiveErrInventoryTimeout
	}
	return ArchiveErrInventoryFailed
}

func (m *Manager) queryPrimaryArchiveInventory(ctx context.Context, keyIDs []int64) (int64, *time.Time, error) {
	if len(keyIDs) == 0 || m.db == nil {
		return 0, nil, nil
	}

	readCtx, cancel := context.WithTimeout(ctx, archiveReadTimeout)
	defer cancel()

	placeholders := make([]string, len(keyIDs))
	args := make([]interface{}, len(keyIDs))
	for i, id := range keyIDs {
		placeholders[i] = "?"
		args[i] = id
	}

	query := m.convertQuery(fmt.Sprintf(`
		SELECT COUNT(*), MIN(d.created_at)
		FROM request_debug_logs d
		JOIN request_logs r ON r.id = d.request_id
		WHERE r.api_key_id IN (%s)
	`, strings.Join(placeholders, ", ")))

	var count int64
	var oldest nullableTimestamp
	if err := m.db.QueryRowContext(readCtx, query, args...).Scan(&count, &oldest); err != nil {
		return 0, nil, err
	}
	var oldestPtr *time.Time
	if oldest.Valid {
		ts := oldest.Time.UTC()
		oldestPtr = &ts
	}
	return count, oldestPtr, nil
}

// RunArchivePass executes one bounded archive transfer pass from Primary to Archive PostgreSQL.
// All database queries and network writes happen completely outside Manager.mu.
func (m *Manager) RunArchivePass(ctx context.Context) error {
	if ctx == nil {
		ctx = context.Background()
	}
	state := m.ensureArchiveState()
	state.passMu.Lock()
	defer state.passMu.Unlock()

	state.mu.Lock()
	configured := state.configured
	archiveDB := state.db
	cfg := state.cfg
	validator := state.validator
	upsertSQL := state.upsertQuery
	state.mu.Unlock()

	if !configured || archiveDB == nil {
		return nil
	}

	// Empty ArchiveUserIDs + ArchiveAPIKeyIDs is an immediate no-op (still validate connection on initial/periodic check? No: validate only when configured & active, or wait — Step 2 of rollout sets ARCHIVE_DATABASE_URL BEFORE selecting target user and checks archiveConnected && archiveSchemaReady!).
	if err := m.ensureArchiveValidated(ctx, state, archiveDB, validator); err != nil {
		return err
	}

	keyIDs, err := m.resolveArchiveTargetKeyIDs(ctx, cfg)
	if err != nil {
		category := categorizeArchiveError(err)
		state.mu.Lock()
		state.lastErrorCategory = category
		state.mu.Unlock()
		return err
	}
	if len(keyIDs) == 0 {
		// Selectors empty (or selected users own zero keys): nothing to transfer.
		return nil
	}

	if err := m.ensurePrimaryArchiveColumns(ctx, state); err != nil {
		state.mu.Lock()
		state.lastErrorCategory = categorizeArchiveError(err)
		state.mu.Unlock()
		return err
	}

	var passBytesUsed int64
	for batchNum := 0; batchNum < cfg.MaxBatchesPerPass; batchNum++ {
		if err := ctx.Err(); err != nil {
			return err
		}

		rows, budgetExhausted, err := m.selectPrimaryArchiveBatch(ctx, keyIDs, cfg.BatchSize, cfg.PassByteBudgetBytes, &passBytesUsed)
		if err != nil {
			state.mu.Lock()
			state.lastErrorCategory = categorizeArchiveError(err)
			state.mu.Unlock()
			return err
		}
		if len(rows) == 0 {
			break
		}

		if err := m.writeArchiveBatch(ctx, archiveDB, upsertSQL, rows); err != nil {
			category := categorizeArchiveError(err)
			state.mu.Lock()
			state.lastErrorCategory = category
			if category == ArchiveErrUnreachable || category == ArchiveErrTimeout || category == ArchiveErrSchemaInvalid || category == ArchiveErrSelfTarget {
				state.schemaReady = false
				if category == ArchiveErrUnreachable || category == ArchiveErrTimeout {
					state.connected = false
				}
			}
			state.mu.Unlock()
			return err
		}

		if err := m.finalizePrimaryArchiveBatch(ctx, rows); err != nil {
			state.mu.Lock()
			state.lastErrorCategory = categorizeArchiveError(err)
			state.mu.Unlock()
			return err
		}

		if budgetExhausted || len(rows) < cfg.BatchSize {
			break
		}
	}

	now := time.Now().UTC()
	state.mu.Lock()
	state.connected = true
	state.schemaReady = true
	state.lastSuccessAt = &now
	state.lastErrorCategory = ""
	state.mu.Unlock()
	return nil
}

func (m *Manager) ensureArchiveValidated(
	ctx context.Context,
	state *archiveState,
	archiveDB *sql.DB,
	validator func(ctx context.Context, db *sql.DB) error,
) error {
	if archiveDB == nil {
		return &archiveCategorizedError{category: ArchiveErrUnreachable, cause: ErrArchiveUnavailable}
	}
	if validator == nil {
		validator = validateArchiveDatabase
	}

	err := validator(ctx, archiveDB)
	now := time.Now().UTC()

	state.mu.Lock()
	state.lastValidatedAt = now
	if err != nil {
		category := categorizeArchiveError(err)
		state.schemaReady = false
		if category == ArchiveErrUnreachable || category == ArchiveErrTimeout {
			state.connected = false
		} else {
			// Connected to PostgreSQL, but schema/self-target check failed.
			state.connected = true
		}
		state.lastErrorCategory = category
		state.mu.Unlock()
		return err
	}
	state.connected = true
	state.schemaReady = true
	if state.lastErrorCategory == ArchiveErrUnreachable ||
		state.lastErrorCategory == ArchiveErrSchemaInvalid ||
		state.lastErrorCategory == ArchiveErrSelfTarget ||
		state.lastErrorCategory == ArchiveErrTimeout {
		state.lastErrorCategory = ""
	}
	state.mu.Unlock()
	return nil
}

func (m *Manager) ensurePrimaryArchiveColumns(ctx context.Context, state *archiveState) error {
	state.mu.Lock()
	ready := state.primarySchemaReady
	state.mu.Unlock()
	if ready {
		return nil
	}

	if ctx == nil {
		ctx = context.Background()
	}
	readCtx, cancel := context.WithTimeout(ctx, archiveReadTimeout)
	defer cancel()

	required := []struct {
		table  string
		column string
	}{
		{"request_logs", "has_archived_debug"},
		{"request_logs", "debug_capture_seq"},
		{"request_debug_logs", "capture_seq"},
		{"request_debug_logs", "local_purge_seq"},
	}
	for _, col := range required {
		exists, err := m.columnExistsContext(readCtx, col.table, col.column)
		if err != nil {
			cat := ArchiveErrSchemaInvalid
			if categorizeTimeoutOrUnreachable(err) == ArchiveErrTimeout {
				cat = ArchiveErrTimeout
			}
			return &archiveCategorizedError{category: cat, cause: fmt.Errorf("check primary %s.%s: %w", col.table, col.column, err)}
		}
		if !exists {
			return &archiveCategorizedError{category: ArchiveErrSchemaInvalid, cause: fmt.Errorf("primary column %s.%s is missing", col.table, col.column)}
		}
	}

	state.mu.Lock()
	state.primarySchemaReady = true
	state.mu.Unlock()
	return nil
}

func (m *Manager) resolveArchiveTargetKeyIDs(ctx context.Context, cfg ArchiveConfig) ([]int64, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	var sel ArchiveSelector
	if cfg.SelectorProvider != nil {
		sel = cfg.SelectorProvider()
	}
	if len(sel.UserIDs) == 0 && len(sel.APIKeyIDs) == 0 {
		return nil, nil
	}

	keySet := make(map[int64]struct{}, len(sel.APIKeyIDs))
	if len(sel.UserIDs) > 0 {
		readCtx, cancel := context.WithTimeout(ctx, archiveReadTimeout)
		defer cancel()

		var userKeyIDs []int64
		var err error
		if cfg.UserKeyResolver != nil {
			userKeyIDs, err = cfg.UserKeyResolver(readCtx, sel.UserIDs)
		} else {
			userKeyIDs, err = m.resolveUserKeyIDsFromPrimaryDB(readCtx, sel.UserIDs)
		}
		if err != nil {
			return nil, err
		}
		for _, id := range userKeyIDs {
			if id >= 0 {
				keySet[id] = struct{}{}
			}
		}
	}

	for _, id := range sel.APIKeyIDs {
		if id >= 0 {
			keySet[id] = struct{}{}
		}
	}

	if len(keySet) == 0 {
		return nil, nil
	}

	result := make([]int64, 0, len(keySet))
	for id := range keySet {
		result = append(result, id)
	}
	sort.Slice(result, func(i, j int) bool { return result[i] < result[j] })
	return result, nil
}

func (m *Manager) resolveUserKeyIDsFromPrimaryDB(ctx context.Context, userIDs []string) ([]int64, error) {
	if m.db == nil || len(userIDs) == 0 {
		return nil, nil
	}

	owners := make([]string, 0, len(userIDs))
	seen := make(map[string]struct{}, len(userIDs))
	for _, raw := range userIDs {
		trimmed := strings.TrimSpace(raw)
		if trimmed == "" {
			continue
		}
		if _, exists := seen[trimmed]; exists {
			continue
		}
		seen[trimmed] = struct{}{}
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

	readCtx, cancel := context.WithTimeout(ctx, archiveReadTimeout)
	defer cancel()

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

		rows, err := m.db.QueryContext(readCtx, m.convertQuery(query), args...)
		if err != nil {
			return nil, err
		}

		pageCount := 0
		for rows.Next() {
			var id int64
			if err := rows.Scan(&id); err != nil {
				_ = rows.Close()
				return nil, err
			}
			ids = append(ids, id)
			lastID = id
			hasLastID = true
			pageCount++
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return nil, err
		}
		if err := rows.Close(); err != nil {
			return nil, err
		}

		if pageCount < pageSize {
			break
		}
	}

	return ids, nil
}

func (m *Manager) selectPrimaryArchiveBatch(
	ctx context.Context,
	keyIDs []int64,
	batchSize int,
	byteBudget int64,
	passBytesUsed *int64,
) ([]archiveDebugRow, bool, error) {
	readCtx, cancel := context.WithTimeout(ctx, archiveReadTimeout)
	defer cancel()

	placeholders := make([]string, len(keyIDs))
	args := make([]interface{}, 0, len(keyIDs)+1)
	for i, id := range keyIDs {
		placeholders[i] = "?"
		args = append(args, id)
	}
	args = append(args, batchSize)

	query := m.convertQuery(fmt.Sprintf(`
		SELECT d.request_id, d.request_method, d.request_path,
		       d.request_headers, d.request_removed_headers, d.request_modified_headers,
		       d.request_body, d.request_body_size,
		       d.response_status, d.response_headers, d.response_body, d.response_body_size,
		       d.created_at, d.capture_seq, d.local_purge_seq
		FROM request_debug_logs d
		JOIN request_logs r ON r.id = d.request_id
		WHERE r.api_key_id IN (%s)
		ORDER BY d.created_at ASC, d.request_id ASC
		LIMIT ?
	`, strings.Join(placeholders, ", ")))

	rows, err := m.db.QueryContext(readCtx, query, args...)
	if err != nil {
		return nil, false, fmt.Errorf("select archive batch: %w", err)
	}
	defer rows.Close()

	var batch []archiveDebugRow
	budgetExhausted := false

	for rows.Next() {
		var row archiveDebugRow
		if err := rows.Scan(
			&row.requestID,
			&row.requestMethod,
			&row.requestPath,
			&row.requestHeaders,
			&row.requestRemoved,
			&row.requestModified,
			&row.requestBody,
			&row.requestBodySize,
			&row.responseStatus,
			&row.responseHeaders,
			&row.responseBody,
			&row.responseBodySize,
			&row.createdAt,
			&row.captureSeq,
			&row.localPurgeSeq,
		); err != nil {
			return nil, false, fmt.Errorf("scan archive batch row: %w", err)
		}

		rowBytes := estimateArchiveRowBytes(&row)
		if byteBudget > 0 {
			if *passBytesUsed > 0 && *passBytesUsed+rowBytes > byteBudget {
				budgetExhausted = true
				break
			}
			if *passBytesUsed == 0 && len(batch) == 0 && rowBytes > byteBudget {
				// Allow a single oversized first row to make progress, then immediately stop the pass.
				*passBytesUsed += rowBytes
				batch = append(batch, row)
				budgetExhausted = true
				break
			}
		}

		*passBytesUsed += rowBytes
		batch = append(batch, row)
	}

	if err := rows.Err(); err != nil {
		return nil, false, fmt.Errorf("iterate archive batch rows: %w", err)
	}

	return batch, budgetExhausted, nil
}

func estimateArchiveRowBytes(row *archiveDebugRow) int64 {
	if row == nil {
		return 0
	}
	return 64 +
		int64(len(row.requestID)) +
		int64(len(row.requestMethod)) +
		int64(len(row.requestPath)) +
		int64(len(row.requestHeaders.Data)) +
		int64(len(row.requestRemoved.Data)) +
		int64(len(row.requestModified.Data)) +
		int64(len(row.requestBody.Data)) +
		int64(len(row.responseHeaders.Data)) +
		int64(len(row.responseBody.Data))
}

func (m *Manager) writeArchiveBatch(ctx context.Context, archiveDB *sql.DB, upsertSQL string, rows []archiveDebugRow) error {
	writeCtx, cancel := context.WithTimeout(ctx, archiveBatchTimeout)
	defer cancel()

	tx, err := archiveDB.BeginTx(writeCtx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()

	stmt, err := tx.PrepareContext(writeCtx, upsertSQL)
	if err != nil {
		return err
	}

	for _, row := range rows {
		var reqBodySize interface{}
		if row.requestBodySize.Valid {
			reqBodySize = row.requestBodySize.Int64
		}
		var respStatus interface{}
		if row.responseStatus.Valid {
			respStatus = row.responseStatus.Int64
		}
		var respBodySize interface{}
		if row.responseBodySize.Valid {
			respBodySize = row.responseBodySize.Int64
		}
		var createdAt interface{}
		if row.createdAt.Valid {
			createdAt = row.createdAt.Time
		}

		if _, err := stmt.ExecContext(
			writeCtx,
			row.requestID,
			row.requestMethod,
			row.requestPath,
			nullableBytesArg(row.requestHeaders),
			nullableBytesArg(row.requestRemoved),
			nullableBytesArg(row.requestModified),
			nullableBytesArg(row.requestBody),
			reqBodySize,
			respStatus,
			nullableBytesArg(row.responseHeaders),
			nullableBytesArg(row.responseBody),
			respBodySize,
			createdAt,
			row.captureSeq,
			row.localPurgeSeq,
		); err != nil {
			_ = stmt.Close()
			return err
		}
	}

	if err := stmt.Close(); err != nil {
		return err
	}
	return tx.Commit()
}

func nullableBytesArg(b nullableBytes) interface{} {
	if !b.Valid {
		return nil
	}
	if b.Data == nil {
		return []byte{}
	}
	return b.Data
}

func (m *Manager) finalizePrimaryArchiveBatch(ctx context.Context, rows []archiveDebugRow) error {
	writeCtx, cancel := context.WithTimeout(ctx, archiveBatchTimeout)
	defer cancel()

	tx, err := m.db.BeginTx(writeCtx, nil)
	if err != nil {
		return fmt.Errorf("begin primary archive finalization tx: %w", err)
	}
	defer tx.Rollback()

	markQuery := m.convertQuery(`UPDATE request_logs SET has_archived_debug = TRUE WHERE id = ? AND has_archived_debug = FALSE`)
	deleteQuery := m.convertQuery(`DELETE FROM request_debug_logs WHERE request_id = ? AND capture_seq = ? AND local_purge_seq = ?`)

	markStmt, err := tx.PrepareContext(writeCtx, markQuery)
	if err != nil {
		return fmt.Errorf("prepare primary archive mark stmt: %w", err)
	}
	deleteStmt, err := tx.PrepareContext(writeCtx, deleteQuery)
	if err != nil {
		_ = markStmt.Close()
		return fmt.Errorf("prepare primary archive delete stmt: %w", err)
	}

	for _, row := range rows {
		if _, err := markStmt.ExecContext(writeCtx, row.requestID); err != nil {
			_ = markStmt.Close()
			_ = deleteStmt.Close()
			return fmt.Errorf("mark request_logs.has_archived_debug for %s: %w", row.requestID, err)
		}
		if _, err := deleteStmt.ExecContext(writeCtx, row.requestID, row.captureSeq, row.localPurgeSeq); err != nil {
			_ = markStmt.Close()
			_ = deleteStmt.Close()
			return fmt.Errorf("delete finalized debug row %s: %w", row.requestID, err)
		}
	}

	if err := markStmt.Close(); err != nil {
		_ = deleteStmt.Close()
		return err
	}
	if err := deleteStmt.Close(); err != nil {
		return err
	}

	return tx.Commit()
}

func (m *Manager) getArchivedDebugLog(ctx context.Context, requestID string) (*DebugLogEntry, error) {
	state := m.ensureArchiveState()
	state.mu.Lock()
	configured := state.configured
	archiveDB := state.db
	schemaReady := state.schemaReady
	lastValidatedAt := state.lastValidatedAt
	validator := state.validator
	readQuery := state.readQuery
	state.mu.Unlock()

	if !configured || archiveDB == nil {
		return nil, ErrArchiveUnavailable
	}

	if !schemaReady {
		if time.Since(lastValidatedAt) >= archiveRevalidateAfter {
			if err := m.ensureArchiveValidated(ctx, state, archiveDB, validator); err != nil {
				return nil, ErrArchiveUnavailable
			}
		} else {
			return nil, ErrArchiveUnavailable
		}
	}

	readCtx, cancel := context.WithTimeout(ctx, archiveReadTimeout)
	defer cancel()

	var entry DebugLogEntry
	var reqHeadersBlob, reqRemovedHeadersBlob, reqModifiedHeadersBlob, reqBodyBlob, respHeadersBlob, respBodyBlob []byte
	var reqBodySize, respStatus, respBodySize sql.NullInt64
	var createdAt nullableTimestamp

	err := archiveDB.QueryRowContext(readCtx, readQuery, requestID).Scan(
		&entry.RequestID,
		&entry.RequestMethod,
		&entry.RequestPath,
		&reqHeadersBlob,
		&reqRemovedHeadersBlob,
		&reqModifiedHeadersBlob,
		&reqBodyBlob,
		&reqBodySize,
		&respStatus,
		&respHeadersBlob,
		&respBodyBlob,
		&respBodySize,
		&createdAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		log.Printf("⚠️ Archive integrity warning: request_id=%s has has_archived_debug=TRUE on Primary but is missing from Archive", requestID)
		return nil, ErrArchiveIntegrity
	}
	if err != nil {
		category := categorizeArchiveError(err)
		state.mu.Lock()
		state.lastErrorCategory = category
		switch category {
		case ArchiveErrUnreachable, ArchiveErrTimeout:
			state.connected = false
			state.schemaReady = false
		case ArchiveErrSchemaInvalid, ArchiveErrSelfTarget:
			state.schemaReady = false
		}
		state.mu.Unlock()
		return nil, ErrArchiveUnavailable
	}

	if reqBodySize.Valid {
		entry.RequestBodySize = int(reqBodySize.Int64)
	}
	if respStatus.Valid {
		entry.ResponseStatus = int(respStatus.Int64)
	}
	if respBodySize.Valid {
		entry.ResponseBodySize = int(respBodySize.Int64)
	}
	if createdAt.Valid {
		entry.CreatedAt = createdAt.Time
	}

	decompressDebugLogEntry(&entry, reqHeadersBlob, reqRemovedHeadersBlob, reqModifiedHeadersBlob, reqBodyBlob, respHeadersBlob, respBodyBlob)
	return &entry, nil
}

// validateArchiveDatabase runs lightweight fail-closed PostgreSQL validation against the Archive DB.
func validateArchiveDatabase(ctx context.Context, db *sql.DB) error {
	if db == nil {
		return &archiveCategorizedError{category: ArchiveErrUnreachable, cause: ErrArchiveUnavailable}
	}

	pingCtx, cancelPing := context.WithTimeout(ctx, archivePingTimeout)
	defer cancelPing()
	if err := db.PingContext(pingCtx); err != nil {
		return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
	}

	valCtx, cancelVal := context.WithTimeout(ctx, archiveReadTimeout)
	defer cancelVal()

	// 1. Confirm PostgreSQL dialect.
	var pgVersion string
	if err := db.QueryRowContext(valCtx, `SELECT pg_catalog.version()`).Scan(&pgVersion); err != nil {
		return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
	}

	// 2. Self-archive guard part A: public.request_logs must NOT exist (using pg_catalog, never information_schema).
	var hasPublicRequestLogs bool
	err := db.QueryRowContext(valCtx, `
		SELECT EXISTS (
			SELECT 1
			FROM pg_catalog.pg_class c
			JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
			WHERE n.nspname = 'public' AND c.relname = 'request_logs'
		)
	`).Scan(&hasPublicRequestLogs)
	if err != nil {
		return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
	}
	if hasPublicRequestLogs {
		return &archiveCategorizedError{category: ArchiveErrSelfTarget, cause: errors.New("public.request_logs exists in archive database")}
	}

	// 3. Verify cc_archive.request_debug_logs exists as an ordinary/partitioned table.
	var tableOID int64
	err = db.QueryRowContext(valCtx, `
		SELECT c.oid
		FROM pg_catalog.pg_class c
		JOIN pg_catalog.pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'cc_archive'
		  AND c.relname = 'request_debug_logs'
		  AND c.relkind IN ('r', 'p')
	`).Scan(&tableOID)
	if errors.Is(err, sql.ErrNoRows) {
		return &archiveCategorizedError{category: ArchiveErrSchemaInvalid, cause: errors.New("cc_archive.request_debug_logs table missing")}
	}
	if err != nil {
		return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
	}

	// 4. Self-archive guard part B: confirm zero foreign keys on cc_archive.request_debug_logs.
	var hasFK bool
	err = db.QueryRowContext(valCtx, `
		SELECT EXISTS (
			SELECT 1
			FROM pg_catalog.pg_constraint
			WHERE conrelid = $1 AND contype = 'f'
		)
	`, tableOID).Scan(&hasFK)
	if err != nil {
		return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
	}
	if hasFK {
		return &archiveCategorizedError{category: ArchiveErrSelfTarget, cause: errors.New("cc_archive.request_debug_logs must not have foreign keys")}
	}

	// 5. Verify PRIMARY KEY (request_id).
	pkRows, err := db.QueryContext(valCtx, `
		SELECT string_agg(a.attname, ',' ORDER BY k.ord)
		FROM pg_catalog.pg_constraint con
		CROSS JOIN LATERAL unnest(con.conkey) WITH ORDINALITY AS k(attnum, ord)
		JOIN pg_catalog.pg_attribute a ON a.attrelid = con.conrelid AND a.attnum = k.attnum
		WHERE con.conrelid = $1 AND con.contype = 'p'
		GROUP BY con.oid
	`, tableOID)
	if err != nil {
		return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
	}
	var pkCols []string
	for pkRows.Next() {
		var cols string
		if err := pkRows.Scan(&cols); err != nil {
			_ = pkRows.Close()
			return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
		}
		pkCols = append(pkCols, cols)
	}
	if err := pkRows.Err(); err != nil {
		_ = pkRows.Close()
		return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
	}
	_ = pkRows.Close()
	if len(pkCols) != 1 || pkCols[0] != "request_id" {
		return &archiveCategorizedError{category: ArchiveErrSchemaInvalid, cause: fmt.Errorf("invalid primary key: %v", pkCols)}
	}

	// 6. Verify required columns, types, and nullability via pg_catalog.pg_attribute.
	colRows, err := db.QueryContext(valCtx, `
		SELECT a.attname, pg_catalog.format_type(a.atttypid, a.atttypmod), a.attnotnull
		FROM pg_catalog.pg_attribute a
		WHERE a.attrelid = $1 AND a.attnum > 0 AND NOT a.attisdropped
	`, tableOID)
	if err != nil {
		return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
	}
	actualCols := make(map[string]archiveColumnSpec)
	for colRows.Next() {
		var spec archiveColumnSpec
		if err := colRows.Scan(&spec.name, &spec.dataType, &spec.notNull); err != nil {
			_ = colRows.Close()
			return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
		}
		actualCols[spec.name] = spec
	}
	if err := colRows.Err(); err != nil {
		_ = colRows.Close()
		return &archiveCategorizedError{category: categorizeTimeoutOrUnreachable(err), cause: err}
	}
	_ = colRows.Close()

	for _, expected := range expectedArchiveColumns {
		actual, ok := actualCols[expected.name]
		if !ok {
			return &archiveCategorizedError{category: ArchiveErrSchemaInvalid, cause: fmt.Errorf("missing column %s", expected.name)}
		}
		if actual.dataType != expected.dataType || actual.notNull != expected.notNull {
			return &archiveCategorizedError{
				category: ArchiveErrSchemaInvalid,
				cause:    fmt.Errorf("column %s mismatch: got (%s, notnull=%v), want (%s, notnull=%v)", expected.name, actual.dataType, actual.notNull, expected.dataType, expected.notNull),
			}
		}
	}

	return nil
}

func categorizeTimeoutOrUnreachable(err error) string {
	if err == nil {
		return ""
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return ArchiveErrTimeout
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return ArchiveErrTimeout
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "timeout") || strings.Contains(msg, "deadline exceeded") || strings.Contains(msg, "canceling statement") {
		return ArchiveErrTimeout
	}
	return ArchiveErrUnreachable
}

func categorizeArchiveError(err error) string {
	if err == nil {
		return ""
	}
	var catErr *archiveCategorizedError
	if errors.As(err, &catErr) {
		return catErr.category
	}
	if errors.Is(err, ErrArchiveIntegrity) {
		return ArchiveErrIntegrity
	}
	if cat := categorizeTimeoutOrUnreachable(err); cat == ArchiveErrTimeout {
		return ArchiveErrTimeout
	}
	msg := strings.ToLower(err.Error())
	if strings.Contains(msg, "does not exist") || strings.Contains(msg, "undefined_table") || strings.Contains(msg, "undefined_column") {
		return ArchiveErrSchemaInvalid
	}
	return ArchiveErrUnreachable
}
