package requestlog

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"math"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
	_ "modernc.org/sqlite"
)

// ChannelUIDResolver resolves channel context to a stable channel UID.
// endpoint uses API path form (e.g. "/v1/messages", "/v1/responses", "/v1/gemini").
// channelName may be empty if upstream is not selected yet.
type ChannelUIDResolver func(endpoint string, channelIndex int, channelName string) string

// ChannelDomainResolver resolves channel context to a displayable upstream domain.
// endpoint uses API path form (e.g. "/v1/messages", "/v1/responses", "/v1/gemini").
type ChannelDomainResolver func(endpoint string, channelIndex int, channelUID string, channelName string) string

// Manager manages request log storage using SQLite
type Manager struct {
	db                  *sql.DB
	mu                  sync.RWMutex
	dbPath              string
	broadcaster         *Broadcaster
	dialect             database.Dialect // sqlite or postgresql
	connStr             string           // PostgreSQL connection string (for LISTEN)
	listenerCtx         context.Context
	listenerStop        context.CancelFunc
	uidResolver         ChannelUIDResolver
	domainResolver      ChannelDomainResolver
	creditDebitRecorder func(requestLogID string)
	archive             *archiveState
}

// NewManager creates a new request log manager with SQLite storage
func NewManager(dbPath string) (*Manager, error) {
	if dbPath == "" {
		dbPath = ".config/request_logs.db"
	}

	// Add connection parameters for busy timeout and other settings
	// _busy_timeout=5000 - wait up to 5 seconds when database is locked
	// _txlock=immediate - acquire write lock immediately in transactions
	connStr := dbPath + "?_busy_timeout=5000&_txlock=immediate"
	db, err := sql.Open("sqlite", connStr)
	if err != nil {
		return nil, fmt.Errorf("failed to open database: %w", err)
	}

	// Limit to single connection to avoid lock contention
	// SQLite doesn't benefit from multiple write connections
	db.SetMaxOpenConns(1)

	// Enable WAL mode for better concurrent read/write performance
	if _, err := db.Exec("PRAGMA journal_mode=WAL"); err != nil {
		log.Printf("⚠️ Failed to enable WAL mode: %v", err)
	}

	// Set busy timeout to wait up to 5 seconds when database is locked (backup for connection string)
	if _, err := db.Exec("PRAGMA busy_timeout=5000"); err != nil {
		log.Printf("⚠️ Failed to set busy timeout: %v", err)
	}

	// Enable foreign keys
	if _, err := db.Exec("PRAGMA foreign_keys=ON"); err != nil {
		log.Printf("⚠️ Failed to enable foreign keys: %v", err)
	}

	m := &Manager{
		db:          db,
		dbPath:      dbPath,
		broadcaster: NewBroadcaster(),
		dialect:     database.DialectSQLite,
	}

	if err := m.initSchema(); err != nil {
		db.Close()
		return nil, fmt.Errorf("failed to initialize schema: %w", err)
	}

	log.Printf("📊 Request log manager initialized: %s", dbPath)
	return m, nil
}

// convertQuery converts ? placeholders to $1, $2, etc. for PostgreSQL
func (m *Manager) convertQuery(query string) string {
	if m.dialect != database.DialectPostgreSQL {
		return query
	}
	return database.ConvertPlaceholders(query, m.dialect)
}

// isPostgres returns true if using PostgreSQL
func (m *Manager) isPostgres() bool {
	return m.dialect == database.DialectPostgreSQL
}

func appendAPIKeyScope(conditions []string, args []interface{}, filter *RequestLogFilter, column string) ([]string, []interface{}) {
	if filter == nil {
		return conditions, args
	}

	if filter.RedactChannel {
		// Checks are paid for by the user whose request needed them, but only administrators see them.
		clientColumn := strings.Replace(column, "api_key_id", "client_id", 1)
		conditions = append(conditions, fmt.Sprintf("COALESCE(%s, '') <> ?", clientColumn))
		args = append(args, DegradeCheckClient)
	}

	hasIDScope := filter.APIKeyIDs != nil
	if !hasIDScope && !filter.IncludeMaster {
		return conditions, args
	}
	if len(filter.APIKeyIDs) == 0 && !filter.IncludeMaster {
		return append(conditions, "1 = 0"), args
	}

	var parts []string
	if len(filter.APIKeyIDs) > 0 {
		placeholders := make([]string, len(filter.APIKeyIDs))
		for i, id := range filter.APIKeyIDs {
			placeholders[i] = "?"
			args = append(args, id)
		}
		parts = append(parts, fmt.Sprintf("%s IN (%s)", column, strings.Join(placeholders, ", ")))
	}
	if filter.IncludeMaster {
		parts = append(parts, fmt.Sprintf("%s = 0", column), fmt.Sprintf("%s IS NULL", column))
	}

	return append(conditions, "("+strings.Join(parts, " OR ")+")"), args
}

func redactLogForScope(record *RequestLog, filter *RequestLogFilter) {
	if record == nil || filter == nil || !filter.RedactChannel {
		return
	}
	redactRequestLogTextFields(record)
	record.ChannelID = 0
	record.ChannelUID = ""
	record.SubscriptionAccountKey = ""
	record.ChannelName = ""
	record.Domain = ""
	record.DegradeCheck = ""
	record.UpstreamAccount = ""
	record.UpstreamSession = ""
	record.ProviderName = GenericProviderLabel(record.Type, record.Endpoint)
	// The model the upstream answered with, which is the model cc-bridge actually routed to
	// once a channel's model mapping or a composite target override has been applied. It names
	// an upstream's model lineup to someone who is not allowed to see the upstream at all, so it
	// is hidden unless the admin explicitly enables returned-model visibility.
	if !filter.ShowResponseModel {
		record.ResponseModel = ""
	}
	// And the flag that says the cost was priced by that model: it does not name it, but it
	// still discloses that the request was routed somewhere other than where it was addressed,
	// which is the same fact in coarser form.
	record.PricedByTargetModel = false
}

func redactRequestLogTextFields(record *RequestLog) {
	redactErrorDetails(record.HTTPStatus, &record.Error, &record.UpstreamError, &record.FailoverInfo)
}

func redactErrorDetails(httpStatus int, errorText, upstreamError, failoverInfo *string) {
	if *errorText == "" && *upstreamError == "" && *failoverInfo == "" {
		return
	}
	if *errorText == DegradeStopMessage {
		*upstreamError, *failoverInfo = "", ""
		return
	}
	if httpStatus >= 400 {
		*errorText = fmt.Sprintf("upstream_%d", httpStatus)
	} else {
		*errorText = "upstream_error"
	}
	*upstreamError = ""
	*failoverInfo = ""
}

func requestLogSensitiveTextReplacements(record *RequestLog) map[string]string {
	replacements := make(map[string]string)
	addRequestLogSensitiveTextReplacement(replacements, record.ProviderName, "API provider")
	addRequestLogSensitiveTextReplacement(replacements, record.ChannelName, "API provider")
	addRequestLogSensitiveTextReplacement(replacements, record.ChannelUID, "API provider")
	addRequestLogSensitiveTextReplacement(replacements, record.SubscriptionAccountKey, "API provider")
	addRequestLogSensitiveTextReplacement(replacements, record.Domain, "upstream")
	return replacements
}

func addRequestLogSensitiveTextReplacement(replacements map[string]string, value string, replacement string) {
	value = strings.TrimSpace(value)
	if value == "" {
		return
	}
	replacements[value] = replacement
}

func replaceSensitiveTextValues(text string, replacements map[string]string) string {
	if text == "" || len(replacements) == 0 {
		return text
	}
	result := text
	for sensitive, replacement := range replacements {
		result = strings.ReplaceAll(result, sensitive, replacement)
	}
	return result
}

func RedactDebugBodyForRecord(body string, record *RequestLog) string {
	if record == nil {
		return body
	}
	return replaceSensitiveTextValues(body, requestLogSensitiveTextReplacements(record))
}

func GenericProviderLabel(serviceType, endpoint string) string {
	switch strings.ToLower(strings.TrimSpace(endpoint)) {
	case "/v1/messages":
		return "Messages API"
	case "/v1/responses":
		return "Responses API"
	case "/v1/gemini", "/v1beta/models", "/v1alpha/models":
		return "Gemini API"
	}

	switch strings.ToLower(strings.TrimSpace(serviceType)) {
	case "claude":
		return "Claude API"
	case "openai", "responses":
		return "OpenAI-compatible API"
	case "gemini":
		return "Gemini API"
	case "chat":
		return "Chat API"
	default:
		return "API provider"
	}
}

func mergeProviderStats(dst map[string]ProviderStats, key string, src ProviderStats) {
	current := dst[key]
	combinedCount := current.Count + src.Count
	current.Success += src.Success
	current.Failure += src.Failure
	current.InputTokens += src.InputTokens
	current.OutputTokens += src.OutputTokens
	current.CacheCreationInputTokens += src.CacheCreationInputTokens
	current.CacheReadInputTokens += src.CacheReadInputTokens
	current.Cost += src.Cost
	if combinedCount > 0 {
		current.AvgLatencyMs = weightedAverage(current.AvgLatencyMs, current.Count, src.AvgLatencyMs, src.Count)
	}
	if current.AvgTPSSampleCount+src.AvgTPSSampleCount > 0 {
		current.AvgTPS = weightedAverage(current.AvgTPS, current.AvgTPSSampleCount, src.AvgTPS, src.AvgTPSSampleCount)
	}
	current.AvgTPSSampleCount += src.AvgTPSSampleCount
	current.Count = combinedCount
	dst[key] = current
}

func weightedAverage(a float64, aCount int64, b float64, bCount int64) float64 {
	total := aCount + bCount
	if total == 0 {
		return 0
	}
	return (a*float64(aCount) + b*float64(bCount)) / float64(total)
}

// initSchema creates the necessary tables and indexes
func (m *Manager) initSchema() error {
	// Create user_aliases table for storing user ID to alias mappings
	aliasSchema := `
	CREATE TABLE IF NOT EXISTS user_aliases (
		user_id TEXT PRIMARY KEY,
		alias TEXT NOT NULL UNIQUE,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	CREATE INDEX IF NOT EXISTS idx_user_aliases_alias ON user_aliases(alias);
	`
	if _, err := m.db.Exec(aliasSchema); err != nil {
		return fmt.Errorf("failed to create user_aliases table: %w", err)
	}

	// Create table without status index first (for backward compatibility)
	// Note: For existing databases with user_id column, migration will rename it to client_id
	schema := `
	CREATE TABLE IF NOT EXISTS request_logs (
		id TEXT PRIMARY KEY,
		status TEXT DEFAULT 'completed',
		initial_time DATETIME NOT NULL,
		first_token_time DATETIME,
		first_token_duration_ms INTEGER DEFAULT 0,
		complete_time DATETIME,
		duration_ms INTEGER DEFAULT 0,
		provider TEXT NOT NULL,
		model TEXT NOT NULL,
		original_x_initiator TEXT,
		effective_x_initiator TEXT,
		input_tokens INTEGER DEFAULT 0,
		output_tokens INTEGER DEFAULT 0,
		cache_creation_input_tokens INTEGER DEFAULT 0,
		cache_read_input_tokens INTEGER DEFAULT 0,
		total_tokens INTEGER DEFAULT 0,
		price REAL DEFAULT 0,
		http_status INTEGER DEFAULT 0,
		stream BOOLEAN NOT NULL,
		transport TEXT,
		channel_id INTEGER,
		channel_name TEXT,
		endpoint TEXT,
		client_id TEXT,
		error TEXT,
		upstream_error TEXT,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);

	CREATE INDEX IF NOT EXISTS idx_request_logs_initial_time ON request_logs(initial_time);
	CREATE INDEX IF NOT EXISTS idx_request_logs_provider ON request_logs(provider);
	CREATE INDEX IF NOT EXISTS idx_request_logs_model ON request_logs(model);
	CREATE INDEX IF NOT EXISTS idx_request_logs_http_status ON request_logs(http_status);
	CREATE INDEX IF NOT EXISTS idx_request_logs_endpoint ON request_logs(endpoint);
	`

	_, err := m.db.Exec(schema)
	if err != nil {
		return err
	}

	// Migration: Add status column if it doesn't exist (for existing databases)
	var count int
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='status'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check status column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN status TEXT DEFAULT 'completed'`)
		if err != nil {
			log.Printf("⚠️ Failed to add status column: %v", err)
		} else {
			log.Printf("✅ Added status column to request_logs table")
		}
	}

	// Create status index after ensuring column exists
	_, err = m.db.Exec(`CREATE INDEX IF NOT EXISTS idx_request_logs_status ON request_logs(status)`)
	if err != nil {
		log.Printf("⚠️ Failed to create status index: %v", err)
	}

	// Migration: Add first_token_time column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='first_token_time'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check first_token_time column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN first_token_time DATETIME`)
		if err != nil {
			log.Printf("⚠️ Failed to add first_token_time column: %v", err)
		} else {
			log.Printf("✅ Added first_token_time column to request_logs table")
		}
	}

	// Migration: Add first_token_duration_ms column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='first_token_duration_ms'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check first_token_duration_ms column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN first_token_duration_ms INTEGER DEFAULT 0`)
		if err != nil {
			log.Printf("⚠️ Failed to add first_token_duration_ms column: %v", err)
		} else {
			log.Printf("✅ Added first_token_duration_ms column to request_logs table")
		}
	}

	// Migration: Add transport column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='transport'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check transport column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN transport TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add transport column: %v", err)
		} else {
			log.Printf("✅ Added transport column to request_logs table")
		}
	}

	// Migration: Add provider_name column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='provider_name'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check provider_name column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN provider_name TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add provider_name column: %v", err)
		} else {
			log.Printf("✅ Added provider_name column to request_logs table")
		}
	}

	// Migration: Add upstream_error column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='upstream_error'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check upstream_error column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN upstream_error TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add upstream_error column: %v", err)
		} else {
			log.Printf("✅ Added upstream_error column to request_logs table")
		}
	}

	// Migration: Add failover_info column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='failover_info'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check failover_info column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN failover_info TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add failover_info column: %v", err)
		} else {
			log.Printf("✅ Added failover_info column to request_logs table")
		}
	}

	// Migration: Add cost breakdown columns if they don't exist
	costColumns := []string{"input_cost", "output_cost", "cache_creation_cost", "cache_read_cost"}
	for _, col := range costColumns {
		err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name=?`, col).Scan(&count)
		if err != nil {
			log.Printf("⚠️ Failed to check %s column: %v", col, err)
		} else if count == 0 {
			_, err = m.db.Exec(fmt.Sprintf(`ALTER TABLE request_logs ADD COLUMN %s REAL DEFAULT 0`, col))
			if err != nil {
				log.Printf("⚠️ Failed to add %s column: %v", col, err)
			} else {
				log.Printf("✅ Added %s column to request_logs table", col)
			}
		}
	}

	// Migration: Add response_model column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='response_model'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check response_model column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN response_model TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add response_model column: %v", err)
		} else {
			log.Printf("✅ Added response_model column to request_logs table")
		}
	}

	// Migration: Add reasoning_effort column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='reasoning_effort'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check reasoning_effort column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN reasoning_effort TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add reasoning_effort column: %v", err)
		} else {
			log.Printf("✅ Added reasoning_effort column to request_logs table")
		}
	}

	// Migration: Add service_tier column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='service_tier'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check service_tier column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN service_tier TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add service_tier column: %v", err)
		} else {
			log.Printf("✅ Added service_tier column to request_logs table")
		}
	}

	// Migration: Add service_tier_overridden column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='service_tier_overridden'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check service_tier_overridden column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN service_tier_overridden BOOLEAN DEFAULT 0`)
		if err != nil {
			log.Printf("⚠️ Failed to add service_tier_overridden column: %v", err)
		} else {
			log.Printf("✅ Added service_tier_overridden column to request_logs table")
		}
	}

	// Migration: Add original_x_initiator column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='original_x_initiator'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check original_x_initiator column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN original_x_initiator TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add original_x_initiator column: %v", err)
		} else {
			log.Printf("✅ Added original_x_initiator column to request_logs table")
		}
	}

	// Migration: Add effective_x_initiator column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='effective_x_initiator'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check effective_x_initiator column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN effective_x_initiator TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add effective_x_initiator column: %v", err)
		} else {
			log.Printf("✅ Added effective_x_initiator column to request_logs table")
		}
	}

	// Migration: Add priced_by_target_model column if it doesn't exist
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='priced_by_target_model'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check priced_by_target_model column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN priced_by_target_model BOOLEAN DEFAULT 0`)
		if err != nil {
			log.Printf("⚠️ Failed to add priced_by_target_model column: %v", err)
		} else {
			log.Printf("✅ Added priced_by_target_model column to request_logs table")
		}
	}

	// Migration: Add session_id column if it doesn't exist (for Claude Code conversation tracking)
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='session_id'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check session_id column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN session_id TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add session_id column: %v", err)
		} else {
			log.Printf("✅ Added session_id column to request_logs table")
		}
	}

	// Create index for session_id to improve query performance
	_, err = m.db.Exec(`CREATE INDEX IF NOT EXISTS idx_request_logs_session_id ON request_logs(session_id)`)
	if err != nil {
		log.Printf("⚠️ Failed to create session_id index: %v", err)
	}

	// Migration: Add api_key_id column if it doesn't exist (for API key tracking)
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='api_key_id'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check api_key_id column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN api_key_id INTEGER`)
		if err != nil {
			log.Printf("⚠️ Failed to add api_key_id column: %v", err)
		} else {
			log.Printf("✅ Added api_key_id column to request_logs table")
		}
	}

	// Create index for api_key_id to improve query performance
	_, err = m.db.Exec(`CREATE INDEX IF NOT EXISTS idx_request_logs_api_key_id ON request_logs(api_key_id)`)
	if err != nil {
		log.Printf("⚠️ Failed to create api_key_id index: %v", err)
	}

	// Migration: Add channel_uid column if it doesn't exist (stable channel linkage)
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='channel_uid'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check channel_uid column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_logs ADD COLUMN channel_uid TEXT`)
		if err != nil {
			log.Printf("⚠️ Failed to add channel_uid column: %v", err)
		} else {
			log.Printf("✅ Added channel_uid column to request_logs table")
		}
	}
	// Ensure index exists (no-op if column missing)
	if _, err := m.db.Exec(`CREATE INDEX IF NOT EXISTS idx_request_logs_channel_uid ON request_logs(channel_uid)`); err != nil {
		log.Printf("⚠️ Failed to create channel_uid index: %v", err)
	}

	// Migration: Add domain column for forward-proxy intercepted request domain
	{
		_, err := m.db.Exec(`ALTER TABLE request_logs ADD COLUMN IF NOT EXISTS domain TEXT`)
		if err != nil {
			// SQLite doesn't support IF NOT EXISTS for ALTER TABLE; try without it
			_, err2 := m.db.Exec(`ALTER TABLE request_logs ADD COLUMN domain TEXT`)
			if err2 != nil && !strings.Contains(strings.ToLower(err2.Error()), "duplicate column") {
				log.Printf("⚠️ Failed to add domain column: %v", err2)
			} else if err2 == nil {
				log.Printf("✅ Added domain column to request_logs table")
			}
		} else {
			log.Printf("✅ Added domain column to request_logs table")
		}
	}

	// Best-effort backfill for historical rows (only when channels table exists).
	var channelsTableExists int
	if err := m.db.QueryRow(`SELECT COUNT(*) FROM sqlite_master WHERE type='table' AND name='channels'`).Scan(&channelsTableExists); err == nil && channelsTableExists > 0 {
		backfillQuery := `
			UPDATE request_logs
			SET channel_uid = (
				SELECT c.channel_id
				FROM channels c
				WHERE c.channel_type = CASE
					WHEN request_logs.endpoint = '/v1/responses' THEN 'responses'
					WHEN request_logs.endpoint = '/v1/gemini' THEN 'gemini'
					ELSE 'messages'
				END
				AND LOWER(c.name) = LOWER(request_logs.channel_name)
				LIMIT 1
			)
			WHERE (channel_uid IS NULL OR TRIM(channel_uid) = '')
			  AND channel_name IS NOT NULL
			  AND TRIM(channel_name) != ''
			  AND (
				  SELECT COUNT(*)
				  FROM channels c2
				  WHERE c2.channel_type = CASE
					  WHEN request_logs.endpoint = '/v1/responses' THEN 'responses'
					  WHEN request_logs.endpoint = '/v1/gemini' THEN 'gemini'
					  ELSE 'messages'
				  END
				  AND LOWER(c2.name) = LOWER(request_logs.channel_name)
			  ) = 1
		`
		if result, err := m.db.Exec(backfillQuery); err == nil {
			if affected, _ := result.RowsAffected(); affected > 0 {
				log.Printf("✅ Backfilled channel_uid for %d historical request logs", affected)
			}
		} else {
			log.Printf("⚠️ Failed to backfill channel_uid in request_logs: %v", err)
		}
	}

	// Migration: Rename user_id to client_id (user_id was actually client/machine identifier)
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='user_id'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check user_id column: %v", err)
	} else if count > 0 {
		// Column exists, rename it
		_, err = m.db.Exec(`ALTER TABLE request_logs RENAME COLUMN user_id TO client_id`)
		if err != nil {
			log.Printf("⚠️ Failed to rename user_id to client_id: %v", err)
			// If rename fails, return error to prevent further issues
			return fmt.Errorf("failed to rename user_id to client_id: %w", err)
		}
		log.Printf("✅ Renamed user_id column to client_id in request_logs table")
		// Drop old index and create new one
		m.db.Exec(`DROP INDEX IF EXISTS idx_request_logs_user_id`)
	}

	// Ensure client_id column exists (check after potential migration)
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_logs') WHERE name='client_id'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check client_id column: %v", err)
	} else if count > 0 {
		// Column exists, ensure index exists
		_, err = m.db.Exec(`CREATE INDEX IF NOT EXISTS idx_request_logs_client_id ON request_logs(client_id)`)
		if err != nil {
			log.Printf("⚠️ Failed to create client_id index: %v", err)
		}
	}

	// Migration: Update old error records with timeout error message to use timeout status
	// This fixes records created before the StatusTimeout constant was added
	result, err := m.db.Exec(m.convertQuery(`UPDATE request_logs SET status = ? WHERE status = ? AND (error = 'request timed out' OR error = 'timeout')`), StatusTimeout, StatusError)
	if err != nil {
		log.Printf("⚠️ Failed to migrate timeout records: %v", err)
	} else if rowsAffected, _ := result.RowsAffected(); rowsAffected > 0 {
		log.Printf("✅ Migrated %d old timeout records to new status", rowsAffected)
	}

	// Create channel_quota table for persisting Codex quota data
	quotaSchema := `
	CREATE TABLE IF NOT EXISTS channel_quota (
		channel_id INTEGER PRIMARY KEY,
		channel_stable_id TEXT,
		channel_name TEXT NOT NULL,
		plan_type TEXT,
		primary_used_percent INTEGER DEFAULT 0,
		primary_window_minutes INTEGER DEFAULT 0,
		primary_reset_at DATETIME,
		secondary_used_percent INTEGER DEFAULT 0,
		secondary_window_minutes INTEGER DEFAULT 0,
		secondary_reset_at DATETIME,
		credits_has_credits BOOLEAN DEFAULT 0,
		credits_unlimited BOOLEAN DEFAULT 0,
		credits_balance TEXT,
		is_exceeded BOOLEAN DEFAULT 0,
		exceeded_at DATETIME,
		recover_at DATETIME,
		exceeded_reason TEXT,
		codex_quota_snapshot TEXT,
		updated_at DATETIME DEFAULT CURRENT_TIMESTAMP
	);
	`
	if _, err := m.db.Exec(quotaSchema); err != nil {
		log.Printf("⚠️ Failed to create channel_quota table: %v", err)
	}
	if err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('channel_quota') WHERE name='channel_stable_id'`).Scan(&count); err != nil {
		log.Printf("⚠️ Failed to check channel_stable_id column: %v", err)
	} else if count == 0 {
		if _, err = m.db.Exec(`ALTER TABLE channel_quota ADD COLUMN channel_stable_id TEXT`); err != nil {
			log.Printf("⚠️ Failed to add channel_stable_id column: %v", err)
		} else {
			log.Printf("✅ Added channel_stable_id column to channel_quota table")
		}
	}
	if err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('channel_quota') WHERE name='codex_quota_snapshot'`).Scan(&count); err != nil {
		log.Printf("⚠️ Failed to check codex_quota_snapshot column: %v", err)
	} else if count == 0 {
		if _, err = m.db.Exec(`ALTER TABLE channel_quota ADD COLUMN codex_quota_snapshot TEXT`); err != nil {
			log.Printf("⚠️ Failed to add codex_quota_snapshot column: %v", err)
		} else {
			log.Printf("✅ Added codex_quota_snapshot column to channel_quota table")
		}
	}

	// Create request_debug_logs table for storing full request/response data
	debugSchema := `
	CREATE TABLE IF NOT EXISTS request_debug_logs (
		request_id TEXT PRIMARY KEY,
		request_method TEXT NOT NULL,
		request_path TEXT NOT NULL,
		request_headers BLOB,
		request_removed_headers BLOB,
		request_modified_headers BLOB,
		request_body BLOB,
		request_body_size INTEGER DEFAULT 0,
		response_status INTEGER DEFAULT 0,
		response_headers BLOB,
		response_body BLOB,
		response_body_size INTEGER DEFAULT 0,
		created_at DATETIME DEFAULT CURRENT_TIMESTAMP,
		capture_seq BIGINT NOT NULL DEFAULT 0,
		local_purge_seq BIGINT NOT NULL DEFAULT 0,
		FOREIGN KEY (request_id) REFERENCES request_logs(id) ON DELETE CASCADE
	);
	CREATE INDEX IF NOT EXISTS idx_debug_logs_created ON request_debug_logs(created_at);
	`
	if _, err := m.db.Exec(debugSchema); err != nil {
		log.Printf("⚠️ Failed to create request_debug_logs table: %v", err)
	}
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_debug_logs') WHERE name='request_removed_headers'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check request_removed_headers column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_debug_logs ADD COLUMN request_removed_headers BLOB`)
		if err != nil {
			log.Printf("⚠️ Failed to add request_removed_headers column: %v", err)
		} else {
			log.Printf("✅ Added request_removed_headers column to request_debug_logs table")
		}
	}
	err = m.db.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('request_debug_logs') WHERE name='request_modified_headers'`).Scan(&count)
	if err != nil {
		log.Printf("⚠️ Failed to check request_modified_headers column: %v", err)
	} else if count == 0 {
		_, err = m.db.Exec(`ALTER TABLE request_debug_logs ADD COLUMN request_modified_headers BLOB`)
		if err != nil {
			log.Printf("⚠️ Failed to add request_modified_headers column: %v", err)
		} else {
			log.Printf("✅ Added request_modified_headers column to request_debug_logs table")
		}
	}
	for _, col := range []struct {
		table string
		name  string
		def   string
	}{
		{"request_logs", "has_archived_debug", "BOOLEAN NOT NULL DEFAULT 0"},
		{"request_logs", "debug_capture_seq", "BIGINT NOT NULL DEFAULT 0"},
		{"request_debug_logs", "capture_seq", "BIGINT NOT NULL DEFAULT 0"},
		{"request_debug_logs", "local_purge_seq", "BIGINT NOT NULL DEFAULT 0"},
	} {
		exists, colErr := m.columnExists(col.table, col.name)
		if colErr != nil {
			return fmt.Errorf("check %s.%s column: %w", col.table, col.name, colErr)
		}
		if !exists {
			if _, execErr := m.db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, col.table, col.name, col.def)); execErr != nil {
				return fmt.Errorf("add %s.%s column: %w", col.table, col.name, execErr)
			}
			log.Printf("✅ Added %s column to %s table", col.name, col.table)
		}
	}

	// Create channel_suspensions table for storing suspended channels (quota exhausted)
	suspensionSchema := `
	CREATE TABLE IF NOT EXISTS channel_suspensions (
		channel_id INTEGER NOT NULL,
		channel_type TEXT NOT NULL,
		suspended_at DATETIME NOT NULL,
		suspended_until DATETIME NOT NULL,
		reason TEXT,
		PRIMARY KEY (channel_id, channel_type)
	);
	CREATE INDEX IF NOT EXISTS idx_suspensions_until ON channel_suspensions(suspended_until);
	`
	if _, err := m.db.Exec(suspensionSchema); err != nil {
		log.Printf("⚠️ Failed to create channel_suspensions table: %v", err)
	}

	for _, column := range []string{"subscription_account_key", "degrade_check", "upstream_account", "upstream_session"} {
		if exists, err := m.columnExists("request_logs", column); err != nil {
			return err
		} else if !exists {
			if _, err := m.db.Exec(`ALTER TABLE request_logs ADD COLUMN ` + column + ` TEXT`); err != nil {
				return err
			}
		}
	}
	return nil
}

// SetChannelUIDResolver configures stable channel UID resolution for request logs.
func (m *Manager) SetChannelUIDResolver(resolver ChannelUIDResolver) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.uidResolver = resolver
}

// SetChannelDomainResolver configures upstream domain resolution for request logs.
func (m *Manager) SetChannelDomainResolver(resolver ChannelDomainResolver) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.domainResolver = resolver
}

// SetCreditDebitRecorder configures credit debit recording after priced terminal request updates.
func (m *Manager) SetCreditDebitRecorder(recorder func(requestLogID string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.creditDebitRecorder = recorder
}

func (m *Manager) maybeRecordCreditDebit(id string, record *RequestLog) {
	if record == nil || record.Price <= 0 || record.Status == StatusPending || record.Status == StatusFailover || record.Status == StatusRetryWait {
		return
	}
	m.mu.RLock()
	recorder := m.creditDebitRecorder
	m.mu.RUnlock()
	if recorder != nil {
		recorder(id)
	}
}

func normalizeChannelContext(record *RequestLog) {
	if record == nil {
		return
	}
	record.ChannelUID = strings.TrimSpace(record.ChannelUID)
	record.ChannelName = strings.TrimSpace(record.ChannelName)

	// Treat zero-value channel index as "unknown" when no channel identity is provided.
	if record.ChannelID == 0 && record.ChannelUID == "" && record.ChannelName == "" {
		record.ChannelID = -1
	}
}

func (m *Manager) resolveChannelUID(record *RequestLog) {
	if record == nil {
		return
	}
	if record.ChannelUID != "" {
		return
	}
	if m.uidResolver == nil {
		return
	}
	// Avoid resolving by index before a channel is actually selected.
	if record.ChannelName == "" {
		return
	}
	if channelUID := strings.TrimSpace(m.uidResolver(record.Endpoint, record.ChannelID, record.ChannelName)); channelUID != "" {
		record.ChannelUID = channelUID
	}
}

func (m *Manager) resolveChannelDomain(record *RequestLog) {
	if record == nil {
		return
	}
	if record.Domain != "" {
		return
	}
	if m.domainResolver == nil {
		return
	}
	if record.ChannelUID == "" && record.ChannelName == "" && record.ChannelID < 0 {
		return
	}
	if domain := strings.TrimSpace(m.domainResolver(record.Endpoint, record.ChannelID, record.ChannelUID, record.ChannelName)); domain != "" {
		record.Domain = domain
	}
}

func isMissingColumnErr(err error, column string) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	col := strings.ToLower(strings.TrimSpace(column))
	if col == "" || !strings.Contains(msg, col) {
		return false
	}
	return strings.Contains(msg, "does not exist") ||
		strings.Contains(msg, "no such column") ||
		strings.Contains(msg, "no column") ||
		strings.Contains(msg, "unknown column")
}

func isAnyMissingColumnErr(err error) bool {
	if err == nil {
		return false
	}
	msg := strings.ToLower(err.Error())
	return strings.Contains(msg, "does not exist") ||
		strings.Contains(msg, "no such column") ||
		strings.Contains(msg, "no column") ||
		strings.Contains(msg, "unknown column")
}

func requestLogUpdateQuery() string {
	return `
	UPDATE request_logs SET
		status = ?,
		first_token_time = COALESCE(first_token_time, ?),
		first_token_duration_ms = CASE
			WHEN first_token_duration_ms = 0 AND ? > 0 THEN ?
			ELSE first_token_duration_ms
		END,
		complete_time = ?,
		duration_ms = ?,
		provider = ?,
		provider_name = ?,
		response_model = ?,
		original_x_initiator = CASE
			WHEN TRIM(COALESCE(?, '')) != '' THEN ?
			ELSE original_x_initiator
		END,
		effective_x_initiator = CASE
			WHEN TRIM(COALESCE(?, '')) != '' THEN ?
			ELSE effective_x_initiator
		END,
		service_tier = CASE
			WHEN ? AND TRIM(COALESCE(?, '')) = '' THEN ''
			WHEN TRIM(COALESCE(?, '')) != '' THEN ?
			ELSE service_tier
		END,
		service_tier_overridden = CASE
			WHEN ? THEN TRUE
			ELSE service_tier_overridden
		END,
		priced_by_target_model = CASE
			WHEN ? THEN TRUE
			ELSE priced_by_target_model
		END,
		input_tokens = ?,
		output_tokens = ?,
		cache_creation_input_tokens = ?,
		cache_read_input_tokens = ?,
		total_tokens = ?,
		price = ?,
		input_cost = ?,
		output_cost = ?,
		cache_creation_cost = ?,
		cache_read_cost = ?,
		http_status = ?,
		transport = CASE
			WHEN TRIM(COALESCE(?, '')) != '' THEN ?
			ELSE transport
		END,
		channel_id = CASE
			WHEN TRIM(COALESCE(?, '')) != '' OR TRIM(COALESCE(?, '')) != '' THEN ?
			ELSE channel_id
		END,
		channel_uid = CASE
			WHEN TRIM(COALESCE(?, '')) != '' THEN ?
			ELSE channel_uid
		END,
		channel_name = CASE
			WHEN TRIM(COALESCE(?, '')) != '' THEN ?
			ELSE channel_name
		END,
		subscription_account_key = COALESCE(NULLIF(?, ''), subscription_account_key),
		domain = CASE
			WHEN TRIM(COALESCE(?, '')) != '' THEN ?
			ELSE domain
		END,
		error = ?,
		upstream_error = ?,
		failover_info = ?
	WHERE id = ?
	`
}

// Add inserts a new request log record
func (m *Manager) Add(record *RequestLog) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	normalizeChannelContext(record)
	m.resolveChannelUID(record)
	m.resolveChannelDomain(record)

	if record.ID == "" {
		record.ID = generateID()
	}
	if record.CreatedAt.IsZero() {
		record.CreatedAt = time.Now()
	}
	if record.Status == "" {
		record.Status = StatusCompleted
	}

	// Calculate total tokens
	record.TotalTokens = record.InputTokens + record.OutputTokens

	query := `
	INSERT INTO request_logs (
		id, status, initial_time, first_token_time, first_token_duration_ms, complete_time, duration_ms,
		provider, provider_name, model, response_model, reasoning_effort, service_tier, service_tier_overridden,
		priced_by_target_model,
		original_x_initiator, effective_x_initiator, input_tokens, output_tokens,
		cache_creation_input_tokens, cache_read_input_tokens, total_tokens,
		price, input_cost, output_cost, cache_creation_cost, cache_read_cost,
		http_status, stream, transport, channel_id, channel_uid, channel_name, subscription_account_key,
		endpoint, domain, client_id, session_id, api_key_id, error, upstream_error, failover_info, created_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	`

	// Convert api_key_id to nullable value (nil = not set, 0 = master key)
	var apiKeyID interface{}
	if record.APIKeyID != nil {
		apiKeyID = *record.APIKeyID
	} else {
		apiKeyID = nil
	}
	var firstTokenTime interface{}
	if record.FirstTokenTime != nil {
		firstTokenTime = *record.FirstTokenTime
	}

	_, err := m.db.Exec(m.convertQuery(query),
		record.ID,
		record.Status,
		record.InitialTime,
		firstTokenTime,
		record.FirstTokenDurationMs,
		record.CompleteTime,
		record.DurationMs,
		record.Type,
		record.ProviderName,
		record.Model,
		record.ResponseModel,
		record.ReasoningEffort,
		record.ServiceTier,
		record.ServiceTierOverridden,
		record.PricedByTargetModel,
		record.OriginalXInitiator,
		record.EffectiveXInitiator,
		record.InputTokens,
		record.OutputTokens,
		record.CacheCreationInputTokens,
		record.CacheReadInputTokens,
		record.TotalTokens,
		record.Price,
		record.InputCost,
		record.OutputCost,
		record.CacheCreationCost,
		record.CacheReadCost,
		record.HTTPStatus,
		record.Stream,
		record.Transport,
		record.ChannelID,
		record.ChannelUID,
		record.ChannelName,
		record.SubscriptionAccountKey,
		record.Endpoint,
		record.Domain,
		record.ClientID,
		record.SessionID,
		apiKeyID,
		record.Error,
		record.UpstreamError,
		record.FailoverInfo,
		record.CreatedAt,
	)
	if err != nil && isAnyMissingColumnErr(err) {
		legacyQuery := `
		INSERT INTO request_logs (
			id, status, initial_time, complete_time, duration_ms,
			provider, model, input_tokens, output_tokens, total_tokens,
			price, http_status, stream, channel_id, channel_name,
			endpoint, error, created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		`
		_, err = m.db.Exec(m.convertQuery(legacyQuery),
			record.ID,
			record.Status,
			record.InitialTime,
			record.CompleteTime,
			record.DurationMs,
			record.Type,
			record.Model,
			record.InputTokens,
			record.OutputTokens,
			record.TotalTokens,
			record.Price,
			record.HTTPStatus,
			record.Stream,
			record.ChannelID,
			record.ChannelName,
			record.Endpoint,
			record.Error,
			record.CreatedAt,
		)
		if err == nil {
			log.Printf("⚠️ request_logs schema drift detected; inserted request log in legacy compatibility mode; rich request metadata may be dropped")
		}
	}

	if err != nil {
		return fmt.Errorf("failed to insert request log: %w", err)
	}

	// Broadcast log created event (skip if no clients to save memory)
	if m.broadcaster != nil && m.broadcaster.HasClients() {
		m.broadcaster.Broadcast(NewLogCreatedEvent(record))
	}

	// Notify other instances (PostgreSQL only)
	m.notifyOtherInstances("created", record.ID)

	return nil
}

// Update updates an existing request log record (used to complete a pending request)
func (m *Manager) Update(id string, record *RequestLog) error {
	m.mu.Lock()

	normalizeChannelContext(record)
	m.resolveChannelUID(record)
	m.resolveChannelDomain(record)

	// Calculate total tokens
	record.TotalTokens = record.InputTokens + record.OutputTokens
	var firstTokenTime interface{}
	if record.FirstTokenTime != nil {
		firstTokenTime = *record.FirstTokenTime
	}

	result, err := m.db.Exec(m.convertQuery(requestLogUpdateQuery()),
		record.Status,
		firstTokenTime,
		record.FirstTokenDurationMs,
		record.FirstTokenDurationMs,
		record.CompleteTime,
		record.DurationMs,
		record.Type,
		record.ProviderName,
		record.ResponseModel,
		record.OriginalXInitiator,
		record.OriginalXInitiator,
		record.EffectiveXInitiator,
		record.EffectiveXInitiator,
		record.ServiceTierOverridden,
		record.ServiceTier,
		record.ServiceTier,
		record.ServiceTier,
		record.ServiceTierOverridden,
		record.PricedByTargetModel,
		record.InputTokens,
		record.OutputTokens,
		record.CacheCreationInputTokens,
		record.CacheReadInputTokens,
		record.TotalTokens,
		record.Price,
		record.InputCost,
		record.OutputCost,
		record.CacheCreationCost,
		record.CacheReadCost,
		record.HTTPStatus,
		record.Transport,
		record.Transport,
		record.ChannelUID,
		record.ChannelName,
		record.ChannelID,
		record.ChannelUID,
		record.ChannelUID,
		record.ChannelName,
		record.ChannelName,
		record.SubscriptionAccountKey,
		record.Domain,
		record.Domain,
		record.Error,
		record.UpstreamError,
		record.FailoverInfo,
		id,
	)
	if err != nil && isAnyMissingColumnErr(err) {
		legacyQuery := `
		UPDATE request_logs SET
			status = ?,
			complete_time = ?,
			duration_ms = ?,
			provider = ?,
			input_tokens = ?,
			output_tokens = ?,
			total_tokens = ?,
			price = ?,
			http_status = ?,
			channel_id = CASE
				WHEN TRIM(COALESCE(?, '')) != '' THEN ?
				ELSE channel_id
			END,
			channel_name = CASE
				WHEN TRIM(COALESCE(?, '')) != '' THEN ?
				ELSE channel_name
			END,
			error = ?,
			upstream_error = ?,
			failover_info = ?
		WHERE id = ?
		`
		result, err = m.db.Exec(m.convertQuery(legacyQuery),
			record.Status,
			record.CompleteTime,
			record.DurationMs,
			record.Type,
			record.InputTokens,
			record.OutputTokens,
			record.TotalTokens,
			record.Price,
			record.HTTPStatus,
			record.ChannelName,
			record.ChannelID,
			record.ChannelName,
			record.ChannelName,
			record.Error,
			record.UpstreamError,
			record.FailoverInfo,
			id,
		)
		if err == nil {
			log.Printf("⚠️ request_logs schema drift detected; updated request log in legacy compatibility mode; rich request metadata may be dropped")
		}
	}

	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("failed to update request log: %w", err)
	}

	rowsAffected, err := result.RowsAffected()
	if err != nil {
		m.mu.Unlock()
		return fmt.Errorf("failed to get rows affected: %w", err)
	}

	if rowsAffected == 0 {
		m.mu.Unlock()
		return fmt.Errorf("request log not found: %s", id)
	}

	// Broadcast log updated event (skip if no clients to save memory)
	// Read complete record from DB to include api_key_id and has_debug_data
	if m.broadcaster != nil && m.broadcaster.HasClients() {
		if completeRecord, err := m.getCompleteRecordForSSE(id); err == nil {
			m.broadcaster.Broadcast(NewLogUpdatedEvent(id, completeRecord))
		} else {
			// Fallback to partial record if read fails
			m.broadcaster.Broadcast(NewLogUpdatedEvent(id, record))
		}
	}

	// Notify other instances (PostgreSQL only)
	m.notifyOtherInstances("updated", id)

	m.mu.Unlock()
	m.maybeRecordCreditDebit(id, record)

	return nil
}

// getCompleteRecordForSSE fetches a complete record for SSE broadcasting
// This includes fields like api_key_id and computed has_debug_data
// Note: caller must hold the mutex
func (m *Manager) getCompleteRecordForSSE(id string) (*RequestLog, error) {
	query := m.convertQuery(`
		SELECT r.id, r.status, r.initial_time, r.first_token_time, r.first_token_duration_ms, r.complete_time, r.duration_ms,
			   r.provider, r.provider_name, r.model, r.response_model, r.reasoning_effort, r.service_tier, r.service_tier_overridden,
				   r.priced_by_target_model,
			   r.original_x_initiator, r.effective_x_initiator,
			   r.input_tokens, r.output_tokens,
			   r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
			   r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
			   r.http_status, r.stream, r.transport, r.channel_id, r.channel_uid, r.channel_name, COALESCE((` + subscriptionAccountGroupExpr + `), ''),
			   r.endpoint, r.domain, r.client_id, r.session_id, r.api_key_id, r.error, r.upstream_error, r.failover_info, COALESCE(r.degrade_check, ''), COALESCE(r.upstream_account, ''), COALESCE(r.upstream_session, ''),
			   CASE WHEN d.request_id IS NOT NULL OR r.has_archived_debug THEN 1 ELSE 0 END as has_debug_data,
			   COALESCE(r.has_archived_debug, FALSE) as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
		WHERE r.id = ?
	`)
	legacyQuery := m.convertQuery(`
		SELECT r.id, r.status, r.initial_time, r.first_token_time, r.first_token_duration_ms, r.complete_time, r.duration_ms,
			   r.provider, r.provider_name, r.model, r.response_model, r.reasoning_effort,
			   r.input_tokens, r.output_tokens,
			   r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
			   r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
			   r.http_status, r.stream, r.channel_id, r.channel_uid, r.channel_name,
			   r.endpoint, r.client_id, r.session_id, r.api_key_id, r.error, r.upstream_error, r.failover_info,
			   CASE WHEN d.request_id IS NOT NULL THEN 1 ELSE 0 END as has_debug_data,
			   FALSE as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
		WHERE r.id = ?
	`)
	legacyArchivedQuery := m.convertQuery(`
		SELECT r.id, r.status, r.initial_time, r.first_token_time, r.first_token_duration_ms, r.complete_time, r.duration_ms,
			   r.provider, r.provider_name, r.model, r.response_model, r.reasoning_effort,
			   r.input_tokens, r.output_tokens,
			   r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
			   r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
			   r.http_status, r.stream, r.channel_id, r.channel_uid, r.channel_name,
			   r.endpoint, r.client_id, r.session_id, r.api_key_id, r.error, r.upstream_error, r.failover_info,
			   CASE WHEN d.request_id IS NOT NULL OR r.has_archived_debug THEN 1 ELSE 0 END as has_debug_data,
			   COALESCE(r.has_archived_debug, FALSE) as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
		WHERE r.id = ?
	`)

	var r RequestLog
	var channelID, apiKeyID sql.NullInt64
	var serviceTierOverridden sql.NullBool
	var pricedByTargetModel sql.NullBool
	var hasArchivedDebug sql.NullBool
	var channelUID, channelName, endpoint, domain, clientID, sessionID, errorStr, upstreamErrorStr, failoverInfoStr, status, providerName, responseModel, reasoningEffort, serviceTier, originalXInitiator, effectiveXInitiator, transport sql.NullString
	var initialTime, firstTokenTime, completeTime sql.NullString
	var hasDebugData int

	err := m.db.QueryRow(query, id).Scan(
		&r.ID, &status, &initialTime, &firstTokenTime, &r.FirstTokenDurationMs, &completeTime, &r.DurationMs,
		&r.Type, &providerName, &r.Model, &responseModel, &reasoningEffort, &serviceTier, &serviceTierOverridden, &pricedByTargetModel, &originalXInitiator, &effectiveXInitiator,
		&r.InputTokens, &r.OutputTokens,
		&r.CacheCreationInputTokens, &r.CacheReadInputTokens, &r.TotalTokens,
		&r.Price, &r.InputCost, &r.OutputCost, &r.CacheCreationCost, &r.CacheReadCost,
		&r.HTTPStatus, &r.Stream, &transport, &channelID, &channelUID, &channelName, &r.SubscriptionAccountKey,
		&endpoint, &domain, &clientID, &sessionID, &apiKeyID, &errorStr, &upstreamErrorStr, &failoverInfoStr, &r.DegradeCheck, &r.UpstreamAccount, &r.UpstreamSession,
		&hasDebugData, &hasArchivedDebug,
	)
	if err != nil && isAnyMissingColumnErr(err) {
		serviceTier = sql.NullString{}
		serviceTierOverridden = sql.NullBool{}
		scanLegacy := func(q string) error {
			return m.db.QueryRow(q, id).Scan(
				&r.ID, &status, &initialTime, &firstTokenTime, &r.FirstTokenDurationMs, &completeTime, &r.DurationMs,
				&r.Type, &providerName, &r.Model, &responseModel, &reasoningEffort,
				&r.InputTokens, &r.OutputTokens,
				&r.CacheCreationInputTokens, &r.CacheReadInputTokens, &r.TotalTokens,
				&r.Price, &r.InputCost, &r.OutputCost, &r.CacheCreationCost, &r.CacheReadCost,
				&r.HTTPStatus, &r.Stream, &channelID, &channelUID, &channelName,
				&endpoint, &clientID, &sessionID, &apiKeyID, &errorStr, &upstreamErrorStr, &failoverInfoStr,
				&hasDebugData, &hasArchivedDebug,
			)
		}
		err = scanLegacy(legacyArchivedQuery)
		if err != nil && isMissingColumnErr(err, "has_archived_debug") {
			err = scanLegacy(legacyQuery)
		}
	}
	if err != nil {
		return nil, err
	}

	r.HasDebugData = hasDebugData == 1
	r.HasArchivedDebug = hasArchivedDebug.Valid && hasArchivedDebug.Bool

	if status.Valid {
		r.Status = status.String
	}
	if providerName.Valid {
		r.ProviderName = providerName.String
	}
	if responseModel.Valid {
		r.ResponseModel = responseModel.String
	}
	if reasoningEffort.Valid {
		r.ReasoningEffort = reasoningEffort.String
	}
	if serviceTier.Valid {
		r.ServiceTier = serviceTier.String
	}
	if serviceTierOverridden.Valid {
		r.ServiceTierOverridden = serviceTierOverridden.Bool
	}
	if pricedByTargetModel.Valid {
		r.PricedByTargetModel = pricedByTargetModel.Bool
	}
	if originalXInitiator.Valid {
		r.OriginalXInitiator = originalXInitiator.String
	}
	if effectiveXInitiator.Valid {
		r.EffectiveXInitiator = effectiveXInitiator.String
	}
	if transport.Valid {
		r.Transport = transport.String
	}
	if initialTime.Valid && initialTime.String != "" {
		r.InitialTime = parseTimeString(initialTime.String)
	}
	if firstTokenTime.Valid && firstTokenTime.String != "" {
		parsedFirstTokenTime := parseTimeString(firstTokenTime.String)
		r.FirstTokenTime = &parsedFirstTokenTime
	}
	if completeTime.Valid && completeTime.String != "" {
		r.CompleteTime = parseTimeString(completeTime.String)
	}
	if channelID.Valid {
		r.ChannelID = int(channelID.Int64)
	}
	if channelUID.Valid {
		r.ChannelUID = channelUID.String
	}
	if channelName.Valid {
		r.ChannelName = channelName.String
	}
	if endpoint.Valid {
		r.Endpoint = endpoint.String
		if domain.Valid {
			r.Domain = domain.String
		}
	}
	if clientID.Valid {
		r.ClientID = clientID.String
	}
	if sessionID.Valid {
		r.SessionID = sessionID.String
	}
	if apiKeyID.Valid {
		value := apiKeyID.Int64
		r.APIKeyID = &value
	}
	if errorStr.Valid {
		r.Error = errorStr.String
	}
	if upstreamErrorStr.Valid {
		r.UpstreamError = upstreamErrorStr.String
	}
	if failoverInfoStr.Valid {
		r.FailoverInfo = failoverInfoStr.String
	}

	return &r, nil
}

const (
	problemRequestCondition = "r.status IN ('" + StatusError + "', '" + StatusTimeout + "', '" + StatusFailover + "', '" + StatusRetryWait + "')"
	// More than 5 s to the first token or 30 s in total.
	slowRequestCondition = "(r.status <> '" + StatusPending + "' AND (r.first_token_duration_ms > 5000 OR r.duration_ms > 30000))"
)

var searchedLogColumns = []string{
	"r.model", "r.response_model", "r.channel_name", "r.provider_name", "r.client_id", "r.session_id",
	"r.error", "r.upstream_error", "r.failover_info",
}

var likePatternEscaper = strings.NewReplacer(`\`, `\\`, "%", `\%`, "_", `\_`, "...", "%")

// logSearchCondition matches text anywhere in a column. "..." stands for any text, because the web UI shortens IDs
// like that.
func logSearchCondition(search string) (string, []interface{}) {
	text := strings.ToLower(search)
	pattern := "%" + likePatternEscaper.Replace(text) + "%"
	parts := []string{"CAST(r.http_status AS TEXT) = ?"}
	args := []interface{}{text}
	for _, column := range searchedLogColumns {
		parts = append(parts, "LOWER("+column+`) LIKE ? ESCAPE '\'`)
		args = append(args, pattern)
	}
	return "(" + strings.Join(parts, " OR ") + ")", args
}

func whereAll(conditions []string) string {
	if len(conditions) == 0 {
		return ""
	}
	return "WHERE " + strings.Join(conditions, " AND ")
}

func (m *Manager) countLogViews(conditions []string, args []interface{}) (*LogViewCounts, error) {
	query := m.convertQuery(fmt.Sprintf(`
		SELECT COUNT(*),
			   COALESCE(SUM(CASE WHEN %s THEN 1 ELSE 0 END), 0),
			   COALESCE(SUM(CASE WHEN %s THEN 1 ELSE 0 END), 0)
		FROM request_logs r %s
	`, problemRequestCondition, slowRequestCondition, whereAll(conditions)))
	var counts LogViewCounts
	if err := m.db.QueryRow(query, args...).Scan(&counts.All, &counts.Problems, &counts.Slow); err != nil {
		return nil, fmt.Errorf("failed to count request log views: %w", err)
	}
	return &counts, nil
}

// GetRecent retrieves the most recent request logs
func (m *Manager) GetRecent(filter *RequestLogFilter) (*RequestLogListResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if filter == nil {
		filter = &RequestLogFilter{}
	}
	if filter.Limit <= 0 {
		filter.Limit = 100
	}
	if filter.Limit > 1000 {
		filter.Limit = 1000
	}

	// Build query with filters
	var conditions []string
	var args []interface{}

	if filter.Provider != "" {
		conditions = append(conditions, "r.provider = ?")
		args = append(args, filter.Provider)
	}
	if filter.Channel != "" {
		conditions = append(conditions, "(r.subscription_account_key = ? OR ("+subscriptionAccountGroupExpr+") = ? OR r.channel_name = ? OR r.provider_name = ? OR r.provider = ? OR (r.channel_uid = '"+ForwardProxyChannelUID+"' AND r.domain = ?))")
		args = append(args, filter.Channel, filter.Channel, filter.Channel, filter.Channel, filter.Channel, filter.Channel)
	}
	if filter.Model != "" {
		conditions = append(conditions, "r.model = ?")
		args = append(args, filter.Model)
	}
	if filter.HTTPStatus != 0 {
		conditions = append(conditions, "r.http_status = ?")
		args = append(args, filter.HTTPStatus)
	}
	if filter.Endpoint != "" {
		conditions = append(conditions, "r.endpoint = ?")
		args = append(args, filter.Endpoint)
	}
	if filter.ClientID != "" {
		conditions = append(conditions, "r.client_id = ?")
		args = append(args, filter.ClientID)
	}
	if filter.SessionID != "" {
		conditions = append(conditions, "r.session_id = ?")
		args = append(args, filter.SessionID)
	}
	if filter.Search != "" {
		condition, searchArgs := logSearchCondition(filter.Search)
		conditions = append(conditions, condition)
		args = append(args, searchArgs...)
	}
	if filter.From != nil {
		conditions = append(conditions, "r.initial_time >= ?")
		args = append(args, *filter.From)
	}
	if filter.To != nil {
		conditions = append(conditions, "r.initial_time <= ?")
		args = append(args, *filter.To)
	}
	conditions, args = appendAPIKeyScope(conditions, args, filter, "r.api_key_id")

	var views *LogViewCounts
	if filter.View != "" {
		var err error
		if views, err = m.countLogViews(conditions, args); err != nil {
			return nil, err
		}
	}
	switch filter.View {
	case LogViewProblems:
		conditions = append(conditions, problemRequestCondition)
	case LogViewSlow:
		conditions = append(conditions, slowRequestCondition)
	}
	whereClause := whereAll(conditions)

	// Get total count (use same alias for consistency with conditions)
	countQuery := m.convertQuery(fmt.Sprintf("SELECT COUNT(*) FROM request_logs r %s", whereClause))
	var total int64
	if err := m.db.QueryRow(countQuery, args...).Scan(&total); err != nil {
		return nil, fmt.Errorf("failed to count request logs: %w", err)
	}

	// Get records with debug data check via LEFT JOIN
	query := m.convertQuery(fmt.Sprintf(`
		SELECT r.id, r.status, r.initial_time, r.first_token_time, r.first_token_duration_ms, r.complete_time, r.duration_ms,
			   r.provider, r.provider_name, r.model, r.response_model, r.reasoning_effort, r.service_tier, r.service_tier_overridden,
				   r.priced_by_target_model,
			   r.original_x_initiator, r.effective_x_initiator, r.input_tokens, r.output_tokens,
			   r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
			   r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
			   r.http_status, r.stream, r.transport, r.channel_id, r.channel_uid, r.channel_name, COALESCE((`+subscriptionAccountGroupExpr+`), ''),
			   r.endpoint, r.domain, r.client_id, r.session_id, r.api_key_id, r.error, r.upstream_error, r.failover_info, COALESCE(r.degrade_check, ''), COALESCE(r.upstream_account, ''), COALESCE(r.upstream_session, ''), r.created_at,
			   CASE WHEN d.request_id IS NOT NULL OR r.has_archived_debug THEN 1 ELSE 0 END as has_debug_data,
			   COALESCE(r.has_archived_debug, FALSE) as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
		%s
		ORDER BY r.initial_time DESC
		LIMIT ? OFFSET ?
	`, whereClause))
	legacyArchivedQuery := m.convertQuery(fmt.Sprintf(`
		SELECT r.id, r.status, r.initial_time, r.first_token_time, r.first_token_duration_ms, r.complete_time, r.duration_ms,
			   r.provider, r.provider_name, r.model, r.response_model, r.reasoning_effort, r.input_tokens, r.output_tokens,
			   r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
			   r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
			   r.http_status, r.stream, r.channel_id, r.channel_uid, r.channel_name,
			   r.endpoint, r.client_id, r.session_id, r.api_key_id, r.error, r.upstream_error, r.failover_info, r.created_at,
			   CASE WHEN d.request_id IS NOT NULL OR r.has_archived_debug THEN 1 ELSE 0 END as has_debug_data,
			   COALESCE(r.has_archived_debug, FALSE) as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
		%s
		ORDER BY r.initial_time DESC
		LIMIT ? OFFSET ?
	`, whereClause))
	legacyQuery := m.convertQuery(fmt.Sprintf(`
		SELECT r.id, r.status, r.initial_time, r.first_token_time, r.first_token_duration_ms, r.complete_time, r.duration_ms,
			   r.provider, r.provider_name, r.model, r.response_model, r.reasoning_effort, r.input_tokens, r.output_tokens,
			   r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
			   r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
			   r.http_status, r.stream, r.channel_id, r.channel_uid, r.channel_name,
			   r.endpoint, r.client_id, r.session_id, r.api_key_id, r.error, r.upstream_error, r.failover_info, r.created_at,
			   CASE WHEN d.request_id IS NOT NULL THEN 1 ELSE 0 END as has_debug_data,
			   FALSE as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
		%s
		ORDER BY r.initial_time DESC
		LIMIT ? OFFSET ?
	`, whereClause))

	args = append(args, filter.Limit, filter.Offset)

	rows, err := m.db.Query(query, args...)
	legacyMode := false
	if err != nil && isAnyMissingColumnErr(err) {
		rows, err = m.db.Query(legacyArchivedQuery, args...)
		if err != nil && isMissingColumnErr(err, "has_archived_debug") {
			rows, err = m.db.Query(legacyQuery, args...)
		}
		legacyMode = true
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query request logs: %w", err)
	}
	defer rows.Close()

	var records []RequestLog
	for rows.Next() {
		var r RequestLog
		var channelID, apiKeyID sql.NullInt64
		var serviceTierOverridden sql.NullBool
		var pricedByTargetModel sql.NullBool
		var hasArchivedDebug sql.NullBool
		var channelUID, channelName, endpoint, domain, clientID, sessionID, errorStr, upstreamErrorStr, failoverInfoStr, status, providerName, responseModel, reasoningEffort, serviceTier, originalXInitiator, effectiveXInitiator, transport sql.NullString
		var initialTime, firstTokenTime, completeTime, createdAt sql.NullString
		var hasDebugData int

		var err error
		if legacyMode {
			err = rows.Scan(
				&r.ID, &status, &initialTime, &firstTokenTime, &r.FirstTokenDurationMs, &completeTime, &r.DurationMs,
				&r.Type, &providerName, &r.Model, &responseModel, &reasoningEffort, &r.InputTokens, &r.OutputTokens,
				&r.CacheCreationInputTokens, &r.CacheReadInputTokens, &r.TotalTokens,
				&r.Price, &r.InputCost, &r.OutputCost, &r.CacheCreationCost, &r.CacheReadCost,
				&r.HTTPStatus, &r.Stream, &channelID, &channelUID, &channelName,
				&endpoint, &clientID, &sessionID, &apiKeyID, &errorStr, &upstreamErrorStr, &failoverInfoStr, &createdAt,
				&hasDebugData, &hasArchivedDebug,
			)
			serviceTier = sql.NullString{}
		} else {
			err = rows.Scan(
				&r.ID, &status, &initialTime, &firstTokenTime, &r.FirstTokenDurationMs, &completeTime, &r.DurationMs,
				&r.Type, &providerName, &r.Model, &responseModel, &reasoningEffort, &serviceTier, &serviceTierOverridden, &pricedByTargetModel, &originalXInitiator, &effectiveXInitiator, &r.InputTokens, &r.OutputTokens,
				&r.CacheCreationInputTokens, &r.CacheReadInputTokens, &r.TotalTokens,
				&r.Price, &r.InputCost, &r.OutputCost, &r.CacheCreationCost, &r.CacheReadCost,
				&r.HTTPStatus, &r.Stream, &transport, &channelID, &channelUID, &channelName, &r.SubscriptionAccountKey,
				&endpoint, &domain, &clientID, &sessionID, &apiKeyID, &errorStr, &upstreamErrorStr, &failoverInfoStr, &r.DegradeCheck, &r.UpstreamAccount, &r.UpstreamSession, &createdAt,
				&hasDebugData, &hasArchivedDebug,
			)
		}
		if err != nil {
			return nil, fmt.Errorf("failed to scan request log: %w", err)
		}

		r.HasDebugData = hasDebugData == 1
		r.HasArchivedDebug = hasArchivedDebug.Valid && hasArchivedDebug.Bool

		if status.Valid {
			r.Status = status.String
		} else {
			r.Status = StatusCompleted
		}
		if providerName.Valid {
			r.ProviderName = providerName.String
		}
		if responseModel.Valid {
			r.ResponseModel = responseModel.String
		}
		if reasoningEffort.Valid {
			r.ReasoningEffort = reasoningEffort.String
		}
		if serviceTier.Valid {
			r.ServiceTier = serviceTier.String
		}
		if serviceTierOverridden.Valid {
			r.ServiceTierOverridden = serviceTierOverridden.Bool
		}
		if pricedByTargetModel.Valid {
			r.PricedByTargetModel = pricedByTargetModel.Bool
		}
		if originalXInitiator.Valid {
			r.OriginalXInitiator = originalXInitiator.String
		}
		if effectiveXInitiator.Valid {
			r.EffectiveXInitiator = effectiveXInitiator.String
		}
		if transport.Valid {
			r.Transport = transport.String
		}
		if initialTime.Valid && initialTime.String != "" {
			r.InitialTime = parseTimeString(initialTime.String)
		}
		if firstTokenTime.Valid && firstTokenTime.String != "" {
			parsedFirstTokenTime := parseTimeString(firstTokenTime.String)
			r.FirstTokenTime = &parsedFirstTokenTime
		}
		if completeTime.Valid && completeTime.String != "" {
			r.CompleteTime = parseTimeString(completeTime.String)
		}
		if createdAt.Valid && createdAt.String != "" {
			r.CreatedAt = parseTimeString(createdAt.String)
		}
		if channelID.Valid {
			r.ChannelID = int(channelID.Int64)
		}
		if channelUID.Valid {
			r.ChannelUID = channelUID.String
		}
		if channelName.Valid {
			r.ChannelName = channelName.String
			if domain.Valid {
				r.Domain = domain.String
			}
		}
		if endpoint.Valid {
			r.Endpoint = endpoint.String
		}
		if clientID.Valid {
			r.ClientID = clientID.String
		}
		if sessionID.Valid {
			r.SessionID = sessionID.String
		}
		if apiKeyID.Valid {
			r.APIKeyID = &apiKeyID.Int64
		}
		if errorStr.Valid {
			r.Error = errorStr.String
		}
		if upstreamErrorStr.Valid {
			r.UpstreamError = upstreamErrorStr.String
		}
		if failoverInfoStr.Valid {
			r.FailoverInfo = failoverInfoStr.String
		}
		redactLogForScope(&r, filter)

		records = append(records, r)
	}

	return &RequestLogListResponse{
		Requests: records,
		Total:    total,
		HasMore:  int64(filter.Offset+len(records)) < total,
		Views:    views,
	}, nil
}

// GetRecentChannelCalls returns the latest call outcomes per (endpoint, channel).
// Results are ordered oldest -> newest within each channel to preserve UI slot order.
func (m *Manager) GetRecentChannelCalls(limitPerChannel int) ([]ChannelRecentCall, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if limitPerChannel <= 0 {
		limitPerChannel = 20
	}
	if limitPerChannel > 100 {
		limitPerChannel = 100
	}

	query := m.convertQuery(`
		WITH ranked AS (
			SELECT
				endpoint,
				channel_id,
				channel_uid,
				status,
				http_status,
				model,
				channel_name,
				COALESCE(complete_time, initial_time, created_at) AS event_time,
				COALESCE(NULLIF(TRIM(channel_uid), ''), '__idx_' || CAST(channel_id AS TEXT)) AS channel_key,
				ROW_NUMBER() OVER (
					PARTITION BY endpoint, COALESCE(NULLIF(TRIM(channel_uid), ''), '__idx_' || CAST(channel_id AS TEXT))
					ORDER BY COALESCE(complete_time, initial_time, created_at) DESC, id DESC
				) AS rn
			FROM request_logs
			WHERE endpoint IN (?, ?, ?)
				AND (
					(channel_uid IS NOT NULL AND TRIM(channel_uid) != '')
					OR (channel_id IS NOT NULL AND channel_id >= 0)
				)
				AND status IN (?, ?)
		)
		SELECT endpoint, channel_id, channel_uid, status, http_status, model, channel_name
			   , CAST(event_time AS TEXT) AS event_time
		FROM ranked
		WHERE rn <= ?
		ORDER BY endpoint ASC, channel_key ASC, event_time ASC, rn DESC
	`)

	legacyMode := false
	rows, err := m.db.Query(query,
		"/v1/messages",
		"/v1/responses",
		"/v1/gemini",
		StatusCompleted,
		StatusError,
		limitPerChannel,
	)
	if err != nil && isAnyMissingColumnErr(err) {
		legacyQuery := m.convertQuery(`
			WITH ranked AS (
				SELECT
					endpoint,
					channel_id,
					status,
					http_status,
					model,
					channel_name,
					COALESCE(complete_time, initial_time, created_at) AS event_time,
					ROW_NUMBER() OVER (
						PARTITION BY endpoint, channel_id
						ORDER BY COALESCE(complete_time, initial_time, created_at) DESC, id DESC
					) AS rn
				FROM request_logs
				WHERE endpoint IN (?, ?, ?)
					AND channel_id IS NOT NULL
					AND channel_id >= 0
					AND status IN (?, ?)
			)
			SELECT endpoint, channel_id, status, http_status, model, channel_name
				   , CAST(event_time AS TEXT) AS event_time
			FROM ranked
			WHERE rn <= ?
			ORDER BY endpoint ASC, channel_id ASC, event_time ASC, rn DESC
		`)
		rows, err = m.db.Query(legacyQuery,
			"/v1/messages",
			"/v1/responses",
			"/v1/gemini",
			StatusCompleted,
			StatusError,
			limitPerChannel,
		)
		if err == nil {
			legacyMode = true
			log.Printf("⚠️ request_logs schema drift detected; reading recent channel calls in legacy compatibility mode; stable channel metadata may be incomplete")
		}
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query recent channel calls: %w", err)
	}
	defer rows.Close()

	recent := make([]ChannelRecentCall, 0)
	for rows.Next() {
		var call ChannelRecentCall
		call.ChannelID = -1
		var status string
		var channelID sql.NullInt64
		var channelUID sql.NullString
		var model sql.NullString
		var channelName sql.NullString
		var eventTime sql.NullString
		if legacyMode {
			if err := rows.Scan(&call.Endpoint, &channelID, &status, &call.HTTPStatus, &model, &channelName, &eventTime); err != nil {
				return nil, fmt.Errorf("failed to scan recent channel call (legacy): %w", err)
			}
		} else {
			if err := rows.Scan(&call.Endpoint, &channelID, &channelUID, &status, &call.HTTPStatus, &model, &channelName, &eventTime); err != nil {
				return nil, fmt.Errorf("failed to scan recent channel call: %w", err)
			}
		}
		if channelID.Valid {
			call.ChannelID = int(channelID.Int64)
		}
		if channelUID.Valid {
			call.ChannelUID = channelUID.String
		}
		if call.HTTPStatus < 0 {
			call.HTTPStatus = 0
		}
		call.Success = status == StatusCompleted
		if model.Valid {
			call.Model = model.String
		}
		if channelName.Valid {
			call.ChannelName = channelName.String
		}
		if eventTime.Valid && eventTime.String != "" {
			call.Timestamp = parseTimeString(eventTime.String)
		}
		recent = append(recent, call)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed while reading recent channel calls: %w", err)
	}

	return recent, nil
}

// GetStats retrieves aggregated statistics
func (m *Manager) GetStats(filter *RequestLogFilter) (*RequestLogStats, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	if filter == nil {
		filter = &RequestLogFilter{}
	}

	// Build where clause - exclude non-terminal audit/in-flight request states from statistics.
	var conditions []string
	var args []interface{}

	// Only count terminal request outcomes in statistics.
	conditions = append(conditions, "status NOT IN (?, ?, ?, ?)")
	args = append(args, StatusPending, StatusTimeout, StatusFailover, StatusRetryWait)

	if filter.From != nil {
		conditions = append(conditions, "initial_time >= ?")
		args = append(args, *filter.From)
	}
	if filter.To != nil {
		conditions = append(conditions, "initial_time <= ?")
		args = append(args, *filter.To)
	}
	if filter.ClientID != "" {
		conditions = append(conditions, "client_id = ?")
		args = append(args, filter.ClientID)
	}
	if filter.SessionID != "" {
		conditions = append(conditions, "session_id = ?")
		args = append(args, filter.SessionID)
	}
	if filter.Endpoint != "" {
		conditions = append(conditions, "endpoint = ?")
		args = append(args, filter.Endpoint)
	}
	conditions, args = appendAPIKeyScope(conditions, args, filter, "api_key_id")

	whereClause := "WHERE " + strings.Join(conditions, " AND ")

	stats := &RequestLogStats{
		ByProvider: make(map[string]ProviderStats),
		ByModel:    make(map[string]ModelStats),
		ByClient:   make(map[string]GroupStats),
		BySession:  make(map[string]GroupStats),
		ByAPIKey:   make(map[string]GroupStats),
	}

	// Get total stats
	query := m.convertQuery(fmt.Sprintf(`
		SELECT
			COUNT(*),
			COALESCE(SUM(CASE WHEN status = 'completed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'error' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(input_tokens), 0),
			COALESCE(SUM(output_tokens), 0),
			COALESCE(SUM(cache_creation_input_tokens), 0),
			COALESCE(SUM(cache_read_input_tokens), 0),
			COALESCE(SUM(total_tokens), 0),
			COALESCE(SUM(price), 0),
			COALESCE(AVG(CASE WHEN duration_ms > 0 THEN duration_ms END), 0),
			COALESCE(AVG(CASE WHEN output_tokens > 0 AND duration_ms > 0 THEN output_tokens * 1000.0 / duration_ms END), 0),
			COALESCE(SUM(CASE WHEN output_tokens > 0 AND duration_ms > 0 THEN 1 ELSE 0 END), 0),
			MIN(initial_time),
			MAX(initial_time)
		FROM request_logs %s
	`, whereClause))

	var avgLatency float64
	var minTimeStr, maxTimeStr sql.NullString
	err := m.db.QueryRow(query, args...).Scan(
		&stats.TotalRequests,
		&stats.TotalSuccess,
		&stats.TotalFailure,
		&stats.TotalTokens.InputTokens,
		&stats.TotalTokens.OutputTokens,
		&stats.TotalTokens.CacheCreationInputTokens,
		&stats.TotalTokens.CacheReadInputTokens,
		&stats.TotalTokens.TotalTokens,
		&stats.TotalCost,
		&avgLatency,
		&stats.AvgTPS,
		&stats.AvgTPSSampleCount,
		&minTimeStr,
		&maxTimeStr,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get total stats: %w", err)
	}
	stats.AvgLatencyMs = avgLatency

	// Calculate P95 latency from individual durations
	if stats.TotalRequests > 0 {
		p95Query := m.convertQuery(fmt.Sprintf(`
			SELECT COALESCE(duration_ms, 0)
			FROM request_logs %s AND duration_ms > 0
			ORDER BY duration_ms ASC
		`, whereClause))
		p95Rows, p95Err := m.db.Query(p95Query, args...)
		if p95Err == nil {
			defer p95Rows.Close()
			var durations []int64
			for p95Rows.Next() {
				var d int64
				if err := p95Rows.Scan(&d); err == nil {
					durations = append(durations, d)
				}
			}
			if len(durations) > 0 {
				stats.P95LatencyMs = percentileMs(durations, 95)
			}
		}
	}

	// Parse time strings from SQLite
	if minTimeStr.Valid && minTimeStr.String != "" {
		if t, err := time.Parse(time.RFC3339Nano, minTimeStr.String); err == nil {
			stats.TimeRange.From = t
		} else if t, err := time.Parse("2006-01-02 15:04:05", minTimeStr.String); err == nil {
			stats.TimeRange.From = t
		}
	}
	if maxTimeStr.Valid && maxTimeStr.String != "" {
		if t, err := time.Parse(time.RFC3339Nano, maxTimeStr.String); err == nil {
			stats.TimeRange.To = t
		} else if t, err := time.Parse("2006-01-02 15:04:05", maxTimeStr.String); err == nil {
			stats.TimeRange.To = t
		}
	}

	// Enhanced group query template with success/failure/latency
	const groupSelectCols = `COUNT(*),
			COALESCE(SUM(CASE WHEN status = 'completed' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(CASE WHEN status = 'error' THEN 1 ELSE 0 END), 0),
			COALESCE(SUM(input_tokens), 0),
			COALESCE(SUM(output_tokens), 0),
			COALESCE(SUM(cache_creation_input_tokens), 0),
			COALESCE(SUM(cache_read_input_tokens), 0),
			COALESCE(SUM(price), 0),
			COALESCE(AVG(CASE WHEN duration_ms > 0 THEN duration_ms END), 0),
			COALESCE(AVG(CASE WHEN output_tokens > 0 AND duration_ms > 0 THEN output_tokens * 1000.0 / duration_ms END), 0),
			COALESCE(SUM(CASE WHEN output_tokens > 0 AND duration_ms > 0 THEN 1 ELSE 0 END), 0)`

	if !filter.RedactChannel {
		// Get stats by provider — the channel name for forward-proxied rows, the provider name
		// otherwise. See providerGroupExpr.
		providerQuery := m.convertQuery(fmt.Sprintf(`
			SELECT %s, %s
			FROM request_logs %s
			GROUP BY %s
		`, providerGroupExpr, groupSelectCols, whereClause, providerGroupExpr))

		providerRows, err := m.db.Query(providerQuery, args...)
		if err != nil {
			return nil, fmt.Errorf("failed to get provider stats: %w", err)
		}
		defer providerRows.Close()

		for providerRows.Next() {
			var provider string
			var ps ProviderStats
			if err := providerRows.Scan(&provider, &ps.Count, &ps.Success, &ps.Failure, &ps.InputTokens, &ps.OutputTokens, &ps.CacheCreationInputTokens, &ps.CacheReadInputTokens, &ps.Cost, &ps.AvgLatencyMs, &ps.AvgTPS, &ps.AvgTPSSampleCount); err != nil {
				return nil, fmt.Errorf("failed to scan provider stats: %w", err)
			}
			stats.ByProvider[provider] = ps
		}
	}

	// Get stats by model
	modelQuery := m.convertQuery(fmt.Sprintf(`
		SELECT model, %s
		FROM request_logs %s
		GROUP BY model
	`, groupSelectCols, whereClause))

	modelRows, err := m.db.Query(modelQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get model stats: %w", err)
	}
	defer modelRows.Close()

	for modelRows.Next() {
		var model string
		var ms ModelStats
		if err := modelRows.Scan(&model, &ms.Count, &ms.Success, &ms.Failure, &ms.InputTokens, &ms.OutputTokens, &ms.CacheCreationInputTokens, &ms.CacheReadInputTokens, &ms.Cost, &ms.AvgLatencyMs, &ms.AvgTPS, &ms.AvgTPSSampleCount); err != nil {
			return nil, fmt.Errorf("failed to scan model stats: %w", err)
		}
		stats.ByModel[model] = ms
	}

	// Get stats by user
	userQuery := m.convertQuery(fmt.Sprintf(`
		SELECT COALESCE(NULLIF(TRIM(client_id), ''), '<unknown>'), %s
		FROM request_logs %s
		GROUP BY COALESCE(NULLIF(TRIM(client_id), ''), '<unknown>')
	`, groupSelectCols, whereClause))

	userRows, err := m.db.Query(userQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get user stats: %w", err)
	}
	defer userRows.Close()

	for userRows.Next() {
		var client string
		var us GroupStats
		if err := userRows.Scan(&client, &us.Count, &us.Success, &us.Failure, &us.InputTokens, &us.OutputTokens, &us.CacheCreationInputTokens, &us.CacheReadInputTokens, &us.Cost, &us.AvgLatencyMs, &us.AvgTPS, &us.AvgTPSSampleCount); err != nil {
			return nil, fmt.Errorf("failed to scan client stats: %w", err)
		}
		stats.ByClient[client] = us
	}

	// Get stats by session
	sessionQuery := m.convertQuery(fmt.Sprintf(`
		SELECT COALESCE(NULLIF(TRIM(session_id), ''), '<unknown>'), %s
		FROM request_logs %s
		GROUP BY COALESCE(NULLIF(TRIM(session_id), ''), '<unknown>')
	`, groupSelectCols, whereClause))

	sessionRows, err := m.db.Query(sessionQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get session stats: %w", err)
	}
	defer sessionRows.Close()

	for sessionRows.Next() {
		var session string
		var ss GroupStats
		if err := sessionRows.Scan(&session, &ss.Count, &ss.Success, &ss.Failure, &ss.InputTokens, &ss.OutputTokens, &ss.CacheCreationInputTokens, &ss.CacheReadInputTokens, &ss.Cost, &ss.AvgLatencyMs, &ss.AvgTPS, &ss.AvgTPSSampleCount); err != nil {
			return nil, fmt.Errorf("failed to scan session stats: %w", err)
		}
		stats.BySession[session] = ss
	}

	// Get stats by API key (0 = master, NULL = unknown)
	apiKeyQuery := m.convertQuery(fmt.Sprintf(`
		SELECT CASE WHEN api_key_id IS NULL THEN '<unknown>' WHEN api_key_id = 0 THEN 'master' ELSE CAST(api_key_id AS TEXT) END, %s
		FROM request_logs %s
		GROUP BY CASE WHEN api_key_id IS NULL THEN '<unknown>' WHEN api_key_id = 0 THEN 'master' ELSE CAST(api_key_id AS TEXT) END
	`, groupSelectCols, whereClause))

	apiKeyRows, err := m.db.Query(apiKeyQuery, args...)
	if err != nil {
		return nil, fmt.Errorf("failed to get api key stats: %w", err)
	}
	defer apiKeyRows.Close()

	for apiKeyRows.Next() {
		var apiKey string
		var aks GroupStats
		if err := apiKeyRows.Scan(&apiKey, &aks.Count, &aks.Success, &aks.Failure, &aks.InputTokens, &aks.OutputTokens, &aks.CacheCreationInputTokens, &aks.CacheReadInputTokens, &aks.Cost, &aks.AvgLatencyMs, &aks.AvgTPS, &aks.AvgTPSSampleCount); err != nil {
			return nil, fmt.Errorf("failed to scan api key stats: %w", err)
		}
		stats.ByAPIKey[apiKey] = aks
	}

	return stats, nil
}

// GetDailyStats returns daily aggregated data points for a date range.
// The days begin at midnight in the time zone of from. Optional endpoint filter.
func (m *Manager) GetDailyStats(from, to time.Time, endpoint string, filters ...*RequestLogFilter) (*DailyStatsResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var filter *RequestLogFilter
	if len(filters) > 0 {
		filter = filters[0]
	}

	now := time.Now()
	if to.After(now) {
		to = now
	}
	if to.Before(from) {
		return &DailyStatsResponse{DataPoints: []DailyStatsDataPoint{}}, nil
	}

	conditions := []string{
		"status NOT IN (?, ?, ?, ?)",
		"initial_time >= ?",
		"initial_time <= ?",
	}
	args := []interface{}{StatusPending, StatusTimeout, StatusFailover, StatusRetryWait, from.UTC(), to.UTC()}
	if endpoint != "" {
		conditions = append(conditions, "endpoint = ?")
		args = append(args, endpoint)
	}
	conditions, args = appendAPIKeyScope(conditions, args, filter, "api_key_id")

	query := fmt.Sprintf(`
		SELECT
			initial_time,
			status,
			COALESCE(input_tokens, 0),
			COALESCE(output_tokens, 0),
			COALESCE(cache_creation_input_tokens, 0),
			COALESCE(cache_read_input_tokens, 0),
			COALESCE(price, 0),
			COALESCE(duration_ms, 0)
		FROM request_logs
		WHERE %s
	`, strings.Join(conditions, " AND "))

	query += ` ORDER BY initial_time ASC`

	rows, err := m.db.Query(m.convertQuery(query), args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query daily stats: %w", err)
	}
	defer rows.Close()

	dayBuckets := make(map[string]*DailyStatsDataPoint)
	dayDurationSums := make(map[string]float64)
	dayDurationCounts := make(map[string]int64)
	dayTPSSums := make(map[string]float64)
	dayTPSCounts := make(map[string]int64)
	var dayKeys []string
	for rows.Next() {
		var initialTimeStr string
		var status string
		var inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int64
		var cost float64
		var durationMs int64

		if err := rows.Scan(
			&initialTimeStr,
			&status,
			&inputTokens,
			&outputTokens,
			&cacheCreationTokens,
			&cacheReadTokens,
			&cost,
			&durationMs,
		); err != nil {
			continue
		}

		initialTime := parseTimeString(initialTimeStr)
		if initialTime.IsZero() {
			continue
		}
		dayKey := initialTime.In(from.Location()).Format("2006-01-02")

		dp, exists := dayBuckets[dayKey]
		if !exists {
			dp = &DailyStatsDataPoint{Date: dayKey}
			dayBuckets[dayKey] = dp
			dayKeys = append(dayKeys, dayKey)
		}

		dp.Requests++
		dp.InputTokens += inputTokens
		dp.OutputTokens += outputTokens
		dp.CacheCreationInputTokens += cacheCreationTokens
		dp.CacheReadInputTokens += cacheReadTokens
		dp.Cost += cost

		if status == StatusCompleted {
			dp.Success++
		} else if status == StatusError {
			dp.Failure++
		}

		if durationMs > 0 {
			dayDurationSums[dayKey] += float64(durationMs)
			dayDurationCounts[dayKey]++
		}
		if outputTokens > 0 && durationMs > 0 {
			dayTPSSums[dayKey] += float64(outputTokens) * 1000.0 / float64(durationMs)
			dayTPSCounts[dayKey]++
		}
	}

	sort.Strings(dayKeys)

	dataPoints := make([]DailyStatsDataPoint, 0, len(dayKeys))
	for _, dayKey := range dayKeys {
		dp := dayBuckets[dayKey]
		if dayDurationCounts[dayKey] > 0 {
			dp.AvgDurationMs = dayDurationSums[dayKey] / float64(dayDurationCounts[dayKey])
		}
		if dayTPSCounts[dayKey] > 0 {
			dp.AvgTPS = dayTPSSums[dayKey] / float64(dayTPSCounts[dayKey])
			dp.AvgTPSSampleCount = dayTPSCounts[dayKey]
		}
		dataPoints = append(dataPoints, *dp)
	}

	return &DailyStatsResponse{DataPoints: dataPoints}, nil
}

// ClearAll deletes all request logs
func (m *Manager) ClearAll() error {
	m.mu.Lock()
	defer m.mu.Unlock()

	_, err := m.db.Exec("DELETE FROM request_logs")
	if err != nil {
		return fmt.Errorf("failed to clear request logs: %w", err)
	}
	return nil
}

// GetByID retrieves a single request log by ID
func (m *Manager) GetByID(id string) (*RequestLog, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.getByIDLocked(id, nil)
}

func (m *Manager) GetByIDScoped(id string, filter *RequestLogFilter) (*RequestLog, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	return m.getByIDLocked(id, filter)
}

func (m *Manager) getByIDLocked(id string, filter *RequestLogFilter) (*RequestLog, error) {
	conditions := []string{"r.id = ?"}
	args := []interface{}{id}
	conditions, args = appendAPIKeyScope(conditions, args, filter, "r.api_key_id")
	whereClause := "WHERE " + strings.Join(conditions, " AND ")

	query := `
		SELECT r.id, r.initial_time, r.first_token_time, r.first_token_duration_ms, r.complete_time, r.duration_ms,
			   r.provider, r.provider_name, r.model, r.response_model, r.reasoning_effort, r.service_tier, r.service_tier_overridden,
				   r.priced_by_target_model,
			   r.original_x_initiator, r.effective_x_initiator,
			   r.input_tokens, r.output_tokens,
			   r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
			   r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
			   r.http_status, r.stream, r.transport, r.channel_id, r.channel_uid, r.channel_name, COALESCE((` + subscriptionAccountGroupExpr + `), ''),
			   r.endpoint, r.domain, r.client_id, r.session_id, r.api_key_id, r.error, r.upstream_error, r.failover_info, COALESCE(r.degrade_check, ''), COALESCE(r.upstream_account, ''), COALESCE(r.upstream_session, ''), r.created_at,
			   CASE WHEN d.request_id IS NOT NULL OR r.has_archived_debug THEN 1 ELSE 0 END as has_debug_data,
			   COALESCE(r.has_archived_debug, FALSE) as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
	`
	legacyArchivedQuery := `
		SELECT r.id, r.initial_time, r.first_token_time, r.first_token_duration_ms, r.complete_time, r.duration_ms,
			   r.provider, r.provider_name, r.model, r.response_model, r.reasoning_effort,
			   r.input_tokens, r.output_tokens,
			   r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
			   r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
			   r.http_status, r.stream, r.channel_id, r.channel_uid, r.channel_name,
			   r.endpoint, r.client_id, r.session_id, r.api_key_id, r.error, r.upstream_error, r.failover_info, r.created_at,
			   CASE WHEN d.request_id IS NOT NULL OR r.has_archived_debug THEN 1 ELSE 0 END as has_debug_data,
			   COALESCE(r.has_archived_debug, FALSE) as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
	`
	legacyQuery := `
		SELECT r.id, r.initial_time, r.first_token_time, r.first_token_duration_ms, r.complete_time, r.duration_ms,
			   r.provider, r.provider_name, r.model, r.response_model, r.reasoning_effort,
			   r.input_tokens, r.output_tokens,
			   r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
			   r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
			   r.http_status, r.stream, r.channel_id, r.channel_uid, r.channel_name,
			   r.endpoint, r.client_id, r.session_id, r.api_key_id, r.error, r.upstream_error, r.failover_info, r.created_at,
			   CASE WHEN d.request_id IS NOT NULL THEN 1 ELSE 0 END as has_debug_data,
			   FALSE as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
	`
	query += "\n\t\t" + whereClause
	legacyArchivedQuery += "\n\t\t" + whereClause
	legacyQuery += "\n\t\t" + whereClause

	var r RequestLog
	var channelID, apiKeyID sql.NullInt64
	var serviceTierOverridden sql.NullBool
	var pricedByTargetModel sql.NullBool
	var hasArchivedDebug sql.NullBool
	var firstTokenTime sql.NullString
	var providerName, responseModel, reasoningEffort, serviceTier, originalXInitiator, effectiveXInitiator, transport sql.NullString
	var channelUID, channelName, endpoint, domain, clientID, sessionID, errorStr, upstreamErrorStr, failoverInfoStr sql.NullString
	var hasDebugData int

	err := m.db.QueryRow(m.convertQuery(query), args...).Scan(
		&r.ID, &r.InitialTime, &firstTokenTime, &r.FirstTokenDurationMs, &r.CompleteTime, &r.DurationMs,
		&r.Type, &providerName, &r.Model, &responseModel, &reasoningEffort, &serviceTier, &serviceTierOverridden, &pricedByTargetModel, &originalXInitiator, &effectiveXInitiator,
		&r.InputTokens, &r.OutputTokens,
		&r.CacheCreationInputTokens, &r.CacheReadInputTokens, &r.TotalTokens,
		&r.Price, &r.InputCost, &r.OutputCost, &r.CacheCreationCost, &r.CacheReadCost,
		&r.HTTPStatus, &r.Stream, &transport, &channelID, &channelUID, &channelName, &r.SubscriptionAccountKey,
		&endpoint, &domain, &clientID, &sessionID, &apiKeyID, &errorStr, &upstreamErrorStr, &failoverInfoStr, &r.DegradeCheck, &r.UpstreamAccount, &r.UpstreamSession, &r.CreatedAt,
		&hasDebugData, &hasArchivedDebug,
	)
	if err != nil && isAnyMissingColumnErr(err) {
		serviceTier = sql.NullString{}
		serviceTierOverridden = sql.NullBool{}
		scanLegacy := func(q string) error {
			return m.db.QueryRow(m.convertQuery(q), args...).Scan(
				&r.ID, &r.InitialTime, &firstTokenTime, &r.FirstTokenDurationMs, &r.CompleteTime, &r.DurationMs,
				&r.Type, &providerName, &r.Model, &responseModel, &reasoningEffort,
				&r.InputTokens, &r.OutputTokens,
				&r.CacheCreationInputTokens, &r.CacheReadInputTokens, &r.TotalTokens,
				&r.Price, &r.InputCost, &r.OutputCost, &r.CacheCreationCost, &r.CacheReadCost,
				&r.HTTPStatus, &r.Stream, &channelID, &channelUID, &channelName,
				&endpoint, &clientID, &sessionID, &apiKeyID, &errorStr, &upstreamErrorStr, &failoverInfoStr, &r.CreatedAt,
				&hasDebugData, &hasArchivedDebug,
			)
		}
		err = scanLegacy(legacyArchivedQuery)
		if err != nil && isMissingColumnErr(err, "has_archived_debug") {
			err = scanLegacy(legacyQuery)
		}
	}
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get request log: %w", err)
	}
	if firstTokenTime.Valid && firstTokenTime.String != "" {
		parsedFirstTokenTime := parseTimeString(firstTokenTime.String)
		r.FirstTokenTime = &parsedFirstTokenTime
	}
	r.HasDebugData = hasDebugData == 1
	r.HasArchivedDebug = hasArchivedDebug.Valid && hasArchivedDebug.Bool
	if providerName.Valid {
		r.ProviderName = providerName.String
	}
	if responseModel.Valid {
		r.ResponseModel = responseModel.String
	}
	if reasoningEffort.Valid {
		r.ReasoningEffort = reasoningEffort.String
	}
	if serviceTier.Valid {
		r.ServiceTier = serviceTier.String
	}
	if serviceTierOverridden.Valid {
		r.ServiceTierOverridden = serviceTierOverridden.Bool
	}
	if pricedByTargetModel.Valid {
		r.PricedByTargetModel = pricedByTargetModel.Bool
	}
	if originalXInitiator.Valid {
		r.OriginalXInitiator = originalXInitiator.String
	}
	if effectiveXInitiator.Valid {
		r.EffectiveXInitiator = effectiveXInitiator.String
	}
	if transport.Valid {
		r.Transport = transport.String
	}

	if channelID.Valid {
		r.ChannelID = int(channelID.Int64)
	}
	if channelUID.Valid {
		r.ChannelUID = channelUID.String
		if domain.Valid {
			r.Domain = domain.String
		}
	}
	if channelName.Valid {
		r.ChannelName = channelName.String
	}
	if endpoint.Valid {
		r.Endpoint = endpoint.String
	}
	if clientID.Valid {
		r.ClientID = clientID.String
	}
	if sessionID.Valid {
		r.SessionID = sessionID.String
	}
	if apiKeyID.Valid {
		value := apiKeyID.Int64
		r.APIKeyID = &value
	}
	if errorStr.Valid {
		r.Error = errorStr.String
	}
	if upstreamErrorStr.Valid {
		r.UpstreamError = upstreamErrorStr.String
	}
	if failoverInfoStr.Valid {
		r.FailoverInfo = failoverInfoStr.String
	}
	redactLogForScope(&r, filter)

	return &r, nil
}

// Cleanup removes old records (older than retention days)
func (m *Manager) Cleanup(retentionDays int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if retentionDays <= 0 {
		retentionDays = 30 // Default 30 days
	}

	cutoff := time.Now().AddDate(0, 0, -retentionDays)

	result, err := m.db.Exec(m.convertQuery(`
		DELETE FROM request_logs
		WHERE initial_time < ?
		  AND has_archived_debug = FALSE
		  AND NOT EXISTS (
			SELECT 1 FROM request_debug_logs
			WHERE request_debug_logs.request_id = request_logs.id
		  )
	`), cutoff)
	if err != nil && isMissingColumnErr(err, "has_archived_debug") {
		result, err = m.db.Exec(m.convertQuery(`
			DELETE FROM request_logs
			WHERE initial_time < ?
			  AND NOT EXISTS (
				SELECT 1 FROM request_debug_logs
				WHERE request_debug_logs.request_id = request_logs.id
			  )
		`), cutoff)
	}
	if err != nil {
		return 0, fmt.Errorf("failed to cleanup old records: %w", err)
	}

	deleted, _ := result.RowsAffected()
	if deleted > 0 {
		log.Printf("🧹 Cleaned up %d old request log records", deleted)
	}

	return deleted, nil
}

// CleanupStalePending marks pending requests older than timeoutSeconds as timeout
func (m *Manager) CleanupStalePending(timeoutSeconds int) (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	if timeoutSeconds <= 0 {
		timeoutSeconds = 300 // Default 300 seconds (5 minutes)
	}

	cutoff := time.Now().Add(-time.Duration(timeoutSeconds) * time.Second)
	now := time.Now()

	query := `
	UPDATE request_logs SET
		status = ?,
		complete_time = ?,
		error = ?
	WHERE status = ? AND initial_time < ?
	`

	result, err := m.db.Exec(m.convertQuery(query),
		StatusTimeout,
		now,
		"request timed out",
		StatusPending,
		cutoff,
	)
	if err != nil {
		return 0, fmt.Errorf("failed to cleanup stale pending requests: %w", err)
	}

	updated, _ := result.RowsAffected()
	if updated > 0 {
		log.Printf("⏰ Marked %d stale pending requests as timeout (older than %d seconds)", updated, timeoutSeconds)
	}

	return updated, nil
}

// GetActiveSessions returns sessions with recent activity (within threshold duration)
func (m *Manager) GetActiveSessions(threshold time.Duration, filters ...*RequestLogFilter) ([]ActiveSession, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var filter *RequestLogFilter
	if len(filters) > 0 {
		filter = filters[0]
	}

	if threshold <= 0 {
		threshold = 30 * time.Minute // Default 30 minutes
	}

	cutoff := time.Now().Add(-threshold)

	subConditions := []string{"r2.session_id = r1.session_id", "r2.status = 'completed'"}
	var subArgs []interface{}
	subConditions, subArgs = appendAPIKeyScope(subConditions, subArgs, filter, "r2.api_key_id")

	outerConditions := []string{
		"session_id != ''",
		"session_id IS NOT NULL",
		"TRIM(session_id) != ''",
		"status NOT IN (?, ?, ?)",
	}
	outerArgs := []interface{}{StatusPending, StatusTimeout, StatusFailover}
	outerConditions, outerArgs = appendAPIKeyScope(outerConditions, outerArgs, filter, "r1.api_key_id")

	query := fmt.Sprintf(`
		SELECT
			session_id,
			(SELECT provider FROM request_logs r2
			 WHERE %s
			 ORDER BY initial_time DESC LIMIT 1) as type,
			MIN(initial_time) as first_request_time,
			MAX(initial_time) as last_request_time,
			COUNT(*) as count,
			COALESCE(SUM(input_tokens), 0) as input_tokens,
			COALESCE(SUM(output_tokens), 0) as output_tokens,
			COALESCE(SUM(cache_creation_input_tokens), 0) as cache_creation_input_tokens,
			COALESCE(SUM(cache_read_input_tokens), 0) as cache_read_input_tokens,
			COALESCE(SUM(price), 0) as cost
		FROM request_logs r1
		WHERE %s
		GROUP BY session_id
		HAVING MAX(initial_time) > ?
		ORDER BY last_request_time DESC
	`, strings.Join(subConditions, " AND "), strings.Join(outerConditions, " AND "))

	args := append(subArgs, outerArgs...)
	args = append(args, cutoff)
	rows, err := m.db.Query(m.convertQuery(query), args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query active sessions: %w", err)
	}
	defer rows.Close()

	var sessions []ActiveSession
	for rows.Next() {
		var s ActiveSession
		var sessionType sql.NullString
		var firstRequestTimeStr, lastRequestTimeStr string

		err := rows.Scan(
			&s.SessionID,
			&sessionType,
			&firstRequestTimeStr,
			&lastRequestTimeStr,
			&s.Count,
			&s.InputTokens,
			&s.OutputTokens,
			&s.CacheCreationInputTokens,
			&s.CacheReadInputTokens,
			&s.Cost,
		)
		if err != nil {
			return nil, fmt.Errorf("failed to scan active session: %w", err)
		}

		s.FirstRequestTime = parseTimeString(firstRequestTimeStr)
		s.LastRequestTime = parseTimeString(lastRequestTimeStr)

		if sessionType.Valid {
			s.Type = sessionType.String
		}

		sessions = append(sessions, s)
	}

	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("error iterating active sessions: %w", err)
	}

	return sessions, nil
}

// Close closes the database connection.
// When using shared DB (via NewManagerWithDB), this is a no-op.
func (m *Manager) Close() error {
	// Don't close shared database connections
	if m.dbPath == "" {
		return nil
	}
	if m.db != nil {
		return m.db.Close()
	}
	return nil
}

// GetDB returns the underlying database connection
// Used by other managers that share the same database
func (m *Manager) GetDB() *sql.DB {
	return m.db
}

// Dialect returns the SQL dialect of the shared connection, so callers that write their own
// statements against GetDB() can adapt placeholders instead of assuming SQLite.
func (m *Manager) Dialect() database.Dialect {
	return m.dialect
}

// GetBroadcaster returns the SSE broadcaster for real-time updates
func (m *Manager) GetBroadcaster() *Broadcaster {
	return m.broadcaster
}

// ========== User Alias Methods ==========

// UserAlias represents a user ID to alias mapping
type UserAlias struct {
	UserID    string    `json:"userId"`
	Alias     string    `json:"alias"`
	CreatedAt time.Time `json:"createdAt"`
	UpdatedAt time.Time `json:"updatedAt"`
}

// GetAllAliases retrieves all user aliases
func (m *Manager) GetAllAliases() (map[string]string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	query := `SELECT user_id, alias FROM user_aliases`
	rows, err := m.db.Query(query)
	if err != nil {
		return nil, fmt.Errorf("failed to query user aliases: %w", err)
	}
	defer rows.Close()

	aliases := make(map[string]string)
	for rows.Next() {
		var userID, alias string
		if err := rows.Scan(&userID, &alias); err != nil {
			return nil, fmt.Errorf("failed to scan user alias: %w", err)
		}
		aliases[userID] = alias
	}

	return aliases, nil
}

// GetAlias retrieves a single alias by user ID
func (m *Manager) GetAlias(userID string) (*UserAlias, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	query := `SELECT user_id, alias, created_at, updated_at FROM user_aliases WHERE user_id = ?`
	var ua UserAlias
	var createdAt, updatedAt string

	err := m.db.QueryRow(m.convertQuery(query), userID).Scan(&ua.UserID, &ua.Alias, &createdAt, &updatedAt)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("failed to get user alias: %w", err)
	}

	ua.CreatedAt = parseTimeString(createdAt)
	ua.UpdatedAt = parseTimeString(updatedAt)

	return &ua, nil
}

// SetAlias creates or updates a user alias
func (m *Manager) SetAlias(userID, alias string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	if userID == "" || alias == "" {
		return fmt.Errorf("user_id and alias are required")
	}

	// Check if alias is unique (excluding current user)
	var count int
	err := m.db.QueryRow(m.convertQuery(`SELECT COUNT(*) FROM user_aliases WHERE alias = ? AND user_id != ?`), alias, userID).Scan(&count)
	if err != nil {
		return fmt.Errorf("failed to check alias uniqueness: %w", err)
	}
	if count > 0 {
		return fmt.Errorf("alias already in use")
	}

	// Upsert the alias
	query := `
	INSERT INTO user_aliases (user_id, alias, created_at, updated_at)
	VALUES (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
	ON CONFLICT(user_id) DO UPDATE SET
		alias = excluded.alias,
		updated_at = CURRENT_TIMESTAMP
	`
	_, err = m.db.Exec(m.convertQuery(query), userID, alias)
	if err != nil {
		return fmt.Errorf("failed to set user alias: %w", err)
	}

	return nil
}

// DeleteAlias removes a user alias
func (m *Manager) DeleteAlias(userID string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	result, err := m.db.Exec(m.convertQuery(`DELETE FROM user_aliases WHERE user_id = ?`), userID)
	if err != nil {
		return fmt.Errorf("failed to delete user alias: %w", err)
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected == 0 {
		return fmt.Errorf("alias not found")
	}

	return nil
}

// ImportAliases imports multiple aliases (used for migration from localStorage)
func (m *Manager) ImportAliases(aliases map[string]string) (int, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	tx, err := m.db.Begin()
	if err != nil {
		return 0, fmt.Errorf("failed to begin transaction: %w", err)
	}
	defer tx.Rollback()

	stmt, err := tx.Prepare(`
		INSERT INTO user_aliases (user_id, alias, created_at, updated_at)
		VALUES (?, ?, CURRENT_TIMESTAMP, CURRENT_TIMESTAMP)
		ON CONFLICT(user_id) DO UPDATE SET
			alias = excluded.alias,
			updated_at = CURRENT_TIMESTAMP
	`)
	if err != nil {
		return 0, fmt.Errorf("failed to prepare statement: %w", err)
	}
	defer stmt.Close()

	imported := 0
	for userID, alias := range aliases {
		if userID == "" || alias == "" {
			continue
		}
		if _, err := stmt.Exec(userID, alias); err != nil {
			log.Printf("⚠️ Failed to import alias for %s: %v", userID, err)
			continue
		}
		imported++
	}

	if err := tx.Commit(); err != nil {
		return 0, fmt.Errorf("failed to commit transaction: %w", err)
	}

	return imported, nil
}

type statsHistoryBucket struct {
	dp            *StatsHistoryDataPoint
	durationsMs   []int64
	durationSumMs int64
}

func intervalForStatsHistoryWindow(windowLen time.Duration) time.Duration {
	switch {
	case windowLen <= time.Hour:
		return 1 * time.Minute
	case windowLen <= 6*time.Hour:
		return 5 * time.Minute
	case windowLen <= 24*time.Hour:
		return 15 * time.Minute
	case windowLen <= 7*24*time.Hour:
		return 1 * time.Hour
	default:
		return 4 * time.Hour
	}
}

// GetStatsHistory returns time-series statistics for charts
// duration: time range to query (e.g., "1h", "6h", "24h", or "today")
// endpoint: optional filter for endpoint ("/v1/messages" or "/v1/responses")
func (m *Manager) GetStatsHistory(duration string, endpoint string, filters ...*RequestLogFilter) (*StatsHistoryResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var filter *RequestLogFilter
	if len(filters) > 0 {
		filter = filters[0]
	}

	// Calculate time range and interval
	now := time.Now()
	var since time.Time
	var interval time.Duration
	var durationLabel string

	switch duration {
	case "1h":
		since = now.Add(-1 * time.Hour)
		interval = 1 * time.Minute
		durationLabel = "1h"
	case "6h":
		since = now.Add(-6 * time.Hour)
		interval = 5 * time.Minute
		durationLabel = "6h"
	case "24h":
		since = now.Add(-24 * time.Hour)
		interval = 15 * time.Minute
		durationLabel = "24h"
	case "today", "period":
		// Start of today in local timezone
		year, month, day := now.Date()
		since = time.Date(year, month, day, 0, 0, 0, 0, now.Location())
		// Calculate interval based on elapsed time today
		elapsed := now.Sub(since)
		if elapsed < time.Hour {
			interval = 1 * time.Minute
		} else if elapsed < 6*time.Hour {
			interval = 5 * time.Minute
		} else {
			interval = 15 * time.Minute
		}
		if duration == "today" {
			durationLabel = "today"
		} else {
			durationLabel = "period"
		}
	default:
		since = now.Add(-1 * time.Hour)
		interval = 1 * time.Minute
		durationLabel = "1h"
	}

	conditions := []string{"initial_time >= ?"}
	args := []interface{}{since}
	if endpoint != "" {
		conditions = append(conditions, "endpoint = ?")
		args = append(args, endpoint)
	}
	conditions, args = appendAPIKeyScope(conditions, args, filter, "api_key_id")

	query := fmt.Sprintf(`
		SELECT
			initial_time,
			status,
			COALESCE(duration_ms, 0) as duration_ms,
			COALESCE(input_tokens, 0) as input_tokens,
			COALESCE(output_tokens, 0) as output_tokens,
			COALESCE(cache_creation_input_tokens, 0) as cache_creation,
			COALESCE(cache_read_input_tokens, 0) as cache_read,
			COALESCE(price, 0) as price
		FROM request_logs
		WHERE %s
	`, strings.Join(conditions, " AND "))

	query += ` ORDER BY initial_time ASC`

	rows, err := m.db.Query(m.convertQuery(query), args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query stats history: %w", err)
	}
	defer rows.Close()

	// Create time buckets
	buckets := make(map[int64]*statsHistoryBucket)
	var summary StatsHistorySummary
	summary.Duration = durationLabel

	var latencyDurations []int64
	var latencySumMs int64

	for rows.Next() {
		var initialTimeStr string
		var status string
		var durationMs int64
		var inputTokens, outputTokens, cacheCreation, cacheRead int64
		var price float64

		if err := rows.Scan(&initialTimeStr, &status, &durationMs, &inputTokens, &outputTokens, &cacheCreation, &cacheRead, &price); err != nil {
			continue
		}

		initialTime := parseTimeString(initialTimeStr)
		if initialTime.IsZero() {
			continue
		}

		// Calculate bucket key (truncate to interval)
		bucketTime := initialTime.Truncate(interval)
		bucketKey := bucketTime.Unix()

		// Get or create bucket
		if _, exists := buckets[bucketKey]; !exists {
			buckets[bucketKey] = &statsHistoryBucket{
				dp: &StatsHistoryDataPoint{
					Timestamp: bucketTime,
				},
			}
		}

		bucket := buckets[bucketKey]
		bucket.dp.Requests++
		bucket.dp.InputTokens += inputTokens
		bucket.dp.OutputTokens += outputTokens
		bucket.dp.CacheCreationInputTokens += cacheCreation
		bucket.dp.CacheReadInputTokens += cacheRead
		bucket.dp.Cost += price

		// Count success/failure
		if status == StatusCompleted {
			bucket.dp.Success++
			summary.TotalSuccess++
		} else if status == StatusError || status == StatusTimeout {
			bucket.dp.Failure++
			summary.TotalFailure++
		}

		// Aggregate latency (exclude empty/unknown durations)
		if durationMs > 0 {
			bucket.durationsMs = append(bucket.durationsMs, durationMs)
			bucket.durationSumMs += durationMs
			latencyDurations = append(latencyDurations, durationMs)
			latencySumMs += durationMs
		}

		// Update summary
		summary.TotalRequests++
		summary.TotalInputTokens += inputTokens
		summary.TotalOutputTokens += outputTokens
		summary.TotalCacheCreationTokens += cacheCreation
		summary.TotalCacheReadTokens += cacheRead
		summary.TotalCost += price
	}

	// Calculate success rate
	if summary.TotalRequests > 0 {
		summary.AvgSuccessRate = float64(summary.TotalSuccess) / float64(summary.TotalRequests) * 100
	}

	// Calculate latency summary
	if len(latencyDurations) > 0 {
		summary.AvgDurationMs = float64(latencySumMs) / float64(len(latencyDurations))
		sort.Slice(latencyDurations, func(i, j int) bool { return latencyDurations[i] < latencyDurations[j] })
		summary.P50DurationMs = percentileMs(latencyDurations, 50)
		summary.P95DurationMs = percentileMs(latencyDurations, 95)
	}

	// Convert buckets map to sorted slice
	dataPoints := make([]StatsHistoryDataPoint, 0, len(buckets))
	for _, bucket := range buckets {
		if len(bucket.durationsMs) > 0 {
			bucket.dp.AvgDurationMs = float64(bucket.durationSumMs) / float64(len(bucket.durationsMs))
			sort.Slice(bucket.durationsMs, func(i, j int) bool { return bucket.durationsMs[i] < bucket.durationsMs[j] })
			bucket.dp.P50DurationMs = percentileMs(bucket.durationsMs, 50)
			bucket.dp.P95DurationMs = percentileMs(bucket.durationsMs, 95)
		}
		dataPoints = append(dataPoints, *bucket.dp)
	}

	// Sort by timestamp
	sort.Slice(dataPoints, func(i, j int) bool { return dataPoints[i].Timestamp.Before(dataPoints[j].Timestamp) })

	return &StatsHistoryResponse{
		DataPoints: dataPoints,
		Summary:    summary,
	}, nil
}

// GetStatsHistoryRange returns time-series statistics for charts within a custom date range.
// duration: window size to display (e.g., "1h", "6h", "24h", or "period" for the whole range)
// from/to: RFC3339 timestamps defining the selected period (typically from the logs page)
// endpoint: optional filter for endpoint ("/v1/messages" or "/v1/responses")
func (m *Manager) GetStatsHistoryRange(duration string, from, to time.Time, endpoint string, filters ...*RequestLogFilter) (*StatsHistoryResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var filter *RequestLogFilter
	if len(filters) > 0 {
		filter = filters[0]
	}

	now := time.Now()
	rangeStart := from
	rangeEnd := to
	if rangeEnd.After(now) {
		rangeEnd = now
	}
	if rangeEnd.Before(rangeStart) {
		return &StatsHistoryResponse{
			DataPoints: []StatsHistoryDataPoint{},
			Summary:    StatsHistorySummary{Duration: duration},
		}, nil
	}

	windowEnd := rangeEnd
	windowStart := rangeStart
	durationLabel := duration

	switch duration {
	case "period", "today":
		windowStart = rangeStart
		if duration == "today" {
			durationLabel = "today"
		} else {
			durationLabel = "period"
		}
	case "1h":
		windowStart = windowEnd.Add(-1 * time.Hour)
		durationLabel = "1h"
	case "6h":
		windowStart = windowEnd.Add(-6 * time.Hour)
		durationLabel = "6h"
	case "24h":
		windowStart = windowEnd.Add(-24 * time.Hour)
		durationLabel = "24h"
	default:
		windowStart = windowEnd.Add(-1 * time.Hour)
		durationLabel = "1h"
	}

	if windowStart.Before(rangeStart) {
		windowStart = rangeStart
	}

	interval := intervalForStatsHistoryWindow(windowEnd.Sub(windowStart))

	conditions := []string{"initial_time >= ?", "initial_time <= ?"}
	args := []interface{}{windowStart, windowEnd}
	if endpoint != "" {
		conditions = append(conditions, "endpoint = ?")
		args = append(args, endpoint)
	}
	conditions, args = appendAPIKeyScope(conditions, args, filter, "api_key_id")

	query := fmt.Sprintf(`
		SELECT
			initial_time,
			status,
			COALESCE(duration_ms, 0) as duration_ms,
			COALESCE(input_tokens, 0) as input_tokens,
			COALESCE(output_tokens, 0) as output_tokens,
			COALESCE(cache_creation_input_tokens, 0) as cache_creation,
			COALESCE(cache_read_input_tokens, 0) as cache_read,
			COALESCE(price, 0) as price
		FROM request_logs
		WHERE %s
	`, strings.Join(conditions, " AND "))
	query += ` ORDER BY initial_time ASC`

	rows, err := m.db.Query(m.convertQuery(query), args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query stats history (range): %w", err)
	}
	defer rows.Close()

	buckets := make(map[int64]*statsHistoryBucket)
	var summary StatsHistorySummary
	summary.Duration = durationLabel

	var latencyDurations []int64
	var latencySumMs int64

	for rows.Next() {
		var initialTimeStr string
		var status string
		var durationMs int64
		var inputTokens, outputTokens, cacheCreation, cacheRead int64
		var price float64

		if err := rows.Scan(&initialTimeStr, &status, &durationMs, &inputTokens, &outputTokens, &cacheCreation, &cacheRead, &price); err != nil {
			continue
		}

		initialTime := parseTimeString(initialTimeStr)
		if initialTime.IsZero() {
			continue
		}

		bucketTime := initialTime.Truncate(interval)
		bucketKey := bucketTime.Unix()

		if _, exists := buckets[bucketKey]; !exists {
			buckets[bucketKey] = &statsHistoryBucket{
				dp: &StatsHistoryDataPoint{
					Timestamp: bucketTime,
				},
			}
		}

		bucket := buckets[bucketKey]
		bucket.dp.Requests++
		bucket.dp.InputTokens += inputTokens
		bucket.dp.OutputTokens += outputTokens
		bucket.dp.CacheCreationInputTokens += cacheCreation
		bucket.dp.CacheReadInputTokens += cacheRead
		bucket.dp.Cost += price

		if status == StatusCompleted {
			bucket.dp.Success++
			summary.TotalSuccess++
		} else if status == StatusError || status == StatusTimeout {
			bucket.dp.Failure++
			summary.TotalFailure++
		}

		if durationMs > 0 {
			bucket.durationsMs = append(bucket.durationsMs, durationMs)
			bucket.durationSumMs += durationMs
			latencyDurations = append(latencyDurations, durationMs)
			latencySumMs += durationMs
		}

		summary.TotalRequests++
		summary.TotalInputTokens += inputTokens
		summary.TotalOutputTokens += outputTokens
		summary.TotalCacheCreationTokens += cacheCreation
		summary.TotalCacheReadTokens += cacheRead
		summary.TotalCost += price
	}

	if summary.TotalRequests > 0 {
		summary.AvgSuccessRate = float64(summary.TotalSuccess) / float64(summary.TotalRequests) * 100
	}

	if len(latencyDurations) > 0 {
		summary.AvgDurationMs = float64(latencySumMs) / float64(len(latencyDurations))
		sort.Slice(latencyDurations, func(i, j int) bool { return latencyDurations[i] < latencyDurations[j] })
		summary.P50DurationMs = percentileMs(latencyDurations, 50)
		summary.P95DurationMs = percentileMs(latencyDurations, 95)
	}

	dataPoints := make([]StatsHistoryDataPoint, 0, len(buckets))
	for _, bucket := range buckets {
		if len(bucket.durationsMs) > 0 {
			bucket.dp.AvgDurationMs = float64(bucket.durationSumMs) / float64(len(bucket.durationsMs))
			sort.Slice(bucket.durationsMs, func(i, j int) bool { return bucket.durationsMs[i] < bucket.durationsMs[j] })
			bucket.dp.P50DurationMs = percentileMs(bucket.durationsMs, 50)
			bucket.dp.P95DurationMs = percentileMs(bucket.durationsMs, 95)
		}
		dataPoints = append(dataPoints, *bucket.dp)
	}
	sort.Slice(dataPoints, func(i, j int) bool { return dataPoints[i].Timestamp.Before(dataPoints[j].Timestamp) })

	return &StatsHistoryResponse{
		DataPoints: dataPoints,
		Summary:    summary,
	}, nil
}

// GetProviderStatsHistory returns time-series statistics grouped by provider/channel name.
// duration: time range to query (e.g., "1h", "6h", "24h", or "today")
// endpoint: optional filter for endpoint ("/v1/messages" or "/v1/responses")
func (m *Manager) GetProviderStatsHistory(duration string, endpoint string, filters ...*RequestLogFilter) (*ProviderStatsHistoryResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var filter *RequestLogFilter
	if len(filters) > 0 {
		filter = filters[0]
	}

	// Calculate time range and interval (same logic as GetStatsHistory)
	now := time.Now()
	year, month, day := now.Date()
	periodStart := time.Date(year, month, day, 0, 0, 0, 0, now.Location())
	var since time.Time
	var interval time.Duration
	var durationLabel string

	switch duration {
	case "1h":
		since = now.Add(-1 * time.Hour)
		interval = 1 * time.Minute
		durationLabel = "1h"
	case "6h":
		since = now.Add(-6 * time.Hour)
		interval = 5 * time.Minute
		durationLabel = "6h"
	case "24h":
		since = now.Add(-24 * time.Hour)
		interval = 15 * time.Minute
		durationLabel = "24h"
	case "today", "period":
		since = periodStart
		elapsed := now.Sub(since)
		if elapsed < time.Hour {
			interval = 1 * time.Minute
		} else if elapsed < 6*time.Hour {
			interval = 5 * time.Minute
		} else {
			interval = 15 * time.Minute
		}
		if duration == "today" {
			durationLabel = "today"
		} else {
			durationLabel = "period"
		}
	default:
		since = now.Add(-1 * time.Hour)
		interval = 1 * time.Minute
		durationLabel = "1h"
	}
	if since.Before(periodStart) {
		since = periodStart
	}

	// Precompute all bucket timestamps to keep series aligned (fill missing with 0).
	bucketStart := since.Truncate(interval)
	bucketEnd := now.Truncate(interval)
	bucketTimes := make([]time.Time, 0, int(bucketEnd.Sub(bucketStart)/interval)+1)
	for t := bucketStart; !t.After(bucketEnd); t = t.Add(interval) {
		bucketTimes = append(bucketTimes, t)
	}

	// Baseline cost per provider before the selected time range (within today's period)
	baselineCost := make(map[string]float64)
	baselineConditions := []string{"initial_time >= ?", "initial_time < ?", "status NOT IN (?, ?, ?)"}
	baselineArgs := []interface{}{periodStart, since, StatusPending, StatusTimeout, StatusFailover}
	if endpoint != "" {
		baselineConditions = append(baselineConditions, "endpoint = ?")
		baselineArgs = append(baselineArgs, endpoint)
	}
	baselineConditions, baselineArgs = appendAPIKeyScope(baselineConditions, baselineArgs, filter, "api_key_id")
	baselineQuery := fmt.Sprintf(`
		SELECT
			`+providerGroupExpr+` as provider,
			COALESCE(SUM(price), 0) as cost
		FROM request_logs
		WHERE %s
	`, strings.Join(baselineConditions, " AND "))
	baselineQuery += ` GROUP BY ` + providerGroupExpr

	baselineRows, err := m.db.Query(m.convertQuery(baselineQuery), baselineArgs...)
	if err != nil {
		return nil, fmt.Errorf("failed to query provider baseline cost: %w", err)
	}
	for baselineRows.Next() {
		var provider string
		var cost float64
		if err := baselineRows.Scan(&provider, &cost); err != nil {
			continue
		}
		baselineCost[provider] = cost
	}
	baselineRows.Close()

	// Build query with optional endpoint filter
	conditions := []string{"initial_time >= ?", "initial_time <= ?"}
	args := []interface{}{since, now}
	if endpoint != "" {
		conditions = append(conditions, "endpoint = ?")
		args = append(args, endpoint)
	}
	conditions, args = appendAPIKeyScope(conditions, args, filter, "api_key_id")
	query := fmt.Sprintf(`
			SELECT
				initial_time,
				status,
				`+providerGroupExpr+` as provider,
				COALESCE(duration_ms, 0) as duration_ms,
				COALESCE(input_tokens, 0) as input_tokens,
				COALESCE(output_tokens, 0) as output_tokens,
				COALESCE(cache_creation_input_tokens, 0) as cache_creation,
				COALESCE(cache_read_input_tokens, 0) as cache_read,
				COALESCE(price, 0) as price
			FROM request_logs
			WHERE %s
		`, strings.Join(conditions, " AND "))

	query += ` ORDER BY initial_time ASC`

	rows, err := m.db.Query(m.convertQuery(query), args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query provider stats history: %w", err)
	}
	defer rows.Close()

	providerBuckets := make(map[string]map[int64]*statsHistoryBucket)
	providerSummary := make(map[string]*StatsHistorySummary)
	providerLatency := make(map[string][]int64)
	providerLatencySum := make(map[string]int64)

	var summary StatsHistorySummary
	summary.Duration = durationLabel
	var latencyDurations []int64
	var latencySumMs int64

	for rows.Next() {
		var initialTimeStr string
		var status string
		var provider string
		var durationMs int64
		var inputTokens, outputTokens, cacheCreation, cacheRead int64
		var price float64

		if err := rows.Scan(&initialTimeStr, &status, &provider, &durationMs, &inputTokens, &outputTokens, &cacheCreation, &cacheRead, &price); err != nil {
			continue
		}

		initialTime := parseTimeString(initialTimeStr)
		if initialTime.IsZero() {
			continue
		}

		bucketTime := initialTime.Truncate(interval)
		bucketKey := bucketTime.Unix()

		if _, ok := providerBuckets[provider]; !ok {
			providerBuckets[provider] = make(map[int64]*statsHistoryBucket)
		}
		if _, ok := providerSummary[provider]; !ok {
			providerSummary[provider] = &StatsHistorySummary{Duration: durationLabel}
		}

		// Create bucket if needed
		if _, ok := providerBuckets[provider][bucketKey]; !ok {
			providerBuckets[provider][bucketKey] = &statsHistoryBucket{
				dp: &StatsHistoryDataPoint{
					Timestamp: bucketTime,
				},
			}
		}

		bucket := providerBuckets[provider][bucketKey]
		isCostEligible := status != StatusPending && status != StatusTimeout && status != StatusFailover
		if isCostEligible {
			bucket.dp.Requests++
			bucket.dp.InputTokens += inputTokens
			bucket.dp.OutputTokens += outputTokens
			bucket.dp.CacheCreationInputTokens += cacheCreation
			bucket.dp.CacheReadInputTokens += cacheRead
			bucket.dp.Cost += price

			if status == StatusCompleted {
				bucket.dp.Success++
				providerSummary[provider].TotalSuccess++
				summary.TotalSuccess++
			} else if status == StatusError {
				bucket.dp.Failure++
				providerSummary[provider].TotalFailure++
				summary.TotalFailure++
			}

			if durationMs > 0 {
				bucket.durationsMs = append(bucket.durationsMs, durationMs)
				bucket.durationSumMs += durationMs

				providerLatency[provider] = append(providerLatency[provider], durationMs)
				providerLatencySum[provider] += durationMs

				latencyDurations = append(latencyDurations, durationMs)
				latencySumMs += durationMs
			}

			providerSummary[provider].TotalRequests++
			providerSummary[provider].TotalInputTokens += inputTokens
			providerSummary[provider].TotalOutputTokens += outputTokens
			providerSummary[provider].TotalCacheCreationTokens += cacheCreation
			providerSummary[provider].TotalCacheReadTokens += cacheRead
			providerSummary[provider].TotalCost += price

			summary.TotalRequests++
			summary.TotalInputTokens += inputTokens
			summary.TotalOutputTokens += outputTokens
			summary.TotalCacheCreationTokens += cacheCreation
			summary.TotalCacheReadTokens += cacheRead
			summary.TotalCost += price
		}
	}

	// Finalize summaries
	if summary.TotalRequests > 0 {
		summary.AvgSuccessRate = float64(summary.TotalSuccess) / float64(summary.TotalRequests) * 100
	}
	if len(latencyDurations) > 0 {
		summary.AvgDurationMs = float64(latencySumMs) / float64(len(latencyDurations))
		sort.Slice(latencyDurations, func(i, j int) bool { return latencyDurations[i] < latencyDurations[j] })
		summary.P50DurationMs = percentileMs(latencyDurations, 50)
		summary.P95DurationMs = percentileMs(latencyDurations, 95)
	}

	providerSet := make(map[string]struct{}, len(providerBuckets)+len(baselineCost))
	for p := range providerBuckets {
		providerSet[p] = struct{}{}
	}
	for p, cost := range baselineCost {
		if cost > 0 {
			providerSet[p] = struct{}{}
		}
	}

	providers := make([]string, 0, len(providerSet))
	for p := range providerSet {
		providers = append(providers, p)
	}
	sort.Slice(providers, func(i, j int) bool { return providers[i] < providers[j] })

	series := make([]ProviderStatsHistorySeries, 0, len(providers))
	for _, provider := range providers {
		if _, ok := providerBuckets[provider]; !ok {
			providerBuckets[provider] = make(map[int64]*statsHistoryBucket)
		}
		if _, ok := providerSummary[provider]; !ok {
			providerSummary[provider] = &StatsHistorySummary{Duration: durationLabel}
		}

		// Finalize bucket latency stats
		for _, bucket := range providerBuckets[provider] {
			if len(bucket.durationsMs) > 0 {
				bucket.dp.AvgDurationMs = float64(bucket.durationSumMs) / float64(len(bucket.durationsMs))
				sort.Slice(bucket.durationsMs, func(i, j int) bool { return bucket.durationsMs[i] < bucket.durationsMs[j] })
				bucket.dp.P50DurationMs = percentileMs(bucket.durationsMs, 50)
				bucket.dp.P95DurationMs = percentileMs(bucket.durationsMs, 95)
			}
		}

		// Finalize provider latency summary
		if ps := providerSummary[provider]; ps != nil {
			if ps.TotalRequests > 0 {
				ps.AvgSuccessRate = float64(ps.TotalSuccess) / float64(ps.TotalRequests) * 100
			}
			if durations := providerLatency[provider]; len(durations) > 0 {
				ps.AvgDurationMs = float64(providerLatencySum[provider]) / float64(len(durations))
				sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
				ps.P50DurationMs = percentileMs(durations, 50)
				ps.P95DurationMs = percentileMs(durations, 95)
			}
		}

		dataPoints := make([]StatsHistoryDataPoint, 0, len(bucketTimes))
		for _, bt := range bucketTimes {
			key := bt.Unix()
			if bucket, ok := providerBuckets[provider][key]; ok && bucket.dp != nil {
				dataPoints = append(dataPoints, *bucket.dp)
			} else {
				dataPoints = append(dataPoints, StatsHistoryDataPoint{Timestamp: bt})
			}
		}

		series = append(series, ProviderStatsHistorySeries{
			Provider:     provider,
			BaselineCost: baselineCost[provider],
			DataPoints:   dataPoints,
			Summary:      *providerSummary[provider],
		})
	}

	return &ProviderStatsHistoryResponse{
		Providers: series,
		Summary:   summary,
	}, nil
}

// GetProviderStatsHistoryRange returns provider/channel grouped time-series statistics within a custom date range.
// duration: window size to display (e.g., "1h", "6h", "24h", or "period" for the whole range)
// from/to: RFC3339 timestamps defining the selected period (typically from the logs page)
// endpoint: optional filter for endpoint ("/v1/messages" or "/v1/responses")
func (m *Manager) GetProviderStatsHistoryRange(duration string, from, to time.Time, endpoint string, filters ...*RequestLogFilter) (*ProviderStatsHistoryResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var filter *RequestLogFilter
	if len(filters) > 0 {
		filter = filters[0]
	}

	now := time.Now()
	rangeStart := from
	rangeEnd := to
	if rangeEnd.After(now) {
		rangeEnd = now
	}
	if rangeEnd.Before(rangeStart) {
		return &ProviderStatsHistoryResponse{
			Providers: []ProviderStatsHistorySeries{},
			Summary:   StatsHistorySummary{Duration: duration},
		}, nil
	}

	windowEnd := rangeEnd
	windowStart := rangeStart
	durationLabel := duration

	switch duration {
	case "period", "today":
		windowStart = rangeStart
		if duration == "today" {
			durationLabel = "today"
		} else {
			durationLabel = "period"
		}
	case "1h":
		windowStart = windowEnd.Add(-1 * time.Hour)
		durationLabel = "1h"
	case "6h":
		windowStart = windowEnd.Add(-6 * time.Hour)
		durationLabel = "6h"
	case "24h":
		windowStart = windowEnd.Add(-24 * time.Hour)
		durationLabel = "24h"
	default:
		windowStart = windowEnd.Add(-1 * time.Hour)
		durationLabel = "1h"
	}

	if windowStart.Before(rangeStart) {
		windowStart = rangeStart
	}

	interval := intervalForStatsHistoryWindow(windowEnd.Sub(windowStart))

	bucketStart := windowStart.Truncate(interval)
	bucketEnd := windowEnd.Truncate(interval)
	bucketTimes := make([]time.Time, 0, int(bucketEnd.Sub(bucketStart)/interval)+1)
	for t := bucketStart; !t.After(bucketEnd); t = t.Add(interval) {
		bucketTimes = append(bucketTimes, t)
	}

	// Baseline cost per provider before the selected time range (within the selected period)
	baselineCost := make(map[string]float64)
	if windowStart.After(rangeStart) {
		baselineConditions := []string{"initial_time >= ?", "initial_time < ?", "status NOT IN (?, ?, ?)"}
		baselineArgs := []interface{}{rangeStart, windowStart, StatusPending, StatusTimeout, StatusFailover}
		if endpoint != "" {
			baselineConditions = append(baselineConditions, "endpoint = ?")
			baselineArgs = append(baselineArgs, endpoint)
		}
		baselineConditions, baselineArgs = appendAPIKeyScope(baselineConditions, baselineArgs, filter, "api_key_id")
		baselineQuery := fmt.Sprintf(`
			SELECT
				`+providerGroupExpr+` as provider,
				COALESCE(SUM(price), 0) as cost
			FROM request_logs
			WHERE %s
		`, strings.Join(baselineConditions, " AND "))
		baselineQuery += ` GROUP BY ` + providerGroupExpr

		baselineRows, err := m.db.Query(m.convertQuery(baselineQuery), baselineArgs...)
		if err != nil {
			return nil, fmt.Errorf("failed to query provider baseline cost (range): %w", err)
		}
		for baselineRows.Next() {
			var provider string
			var cost float64
			if err := baselineRows.Scan(&provider, &cost); err != nil {
				continue
			}
			baselineCost[provider] = cost
		}
		baselineRows.Close()
	}

	conditions := []string{"initial_time >= ?", "initial_time <= ?"}
	args := []interface{}{windowStart, windowEnd}
	if endpoint != "" {
		conditions = append(conditions, "endpoint = ?")
		args = append(args, endpoint)
	}
	conditions, args = appendAPIKeyScope(conditions, args, filter, "api_key_id")
	query := fmt.Sprintf(`
			SELECT
				initial_time,
				status,
				`+providerGroupExpr+` as provider,
				COALESCE(duration_ms, 0) as duration_ms,
				COALESCE(input_tokens, 0) as input_tokens,
				COALESCE(output_tokens, 0) as output_tokens,
				COALESCE(cache_creation_input_tokens, 0) as cache_creation,
				COALESCE(cache_read_input_tokens, 0) as cache_read,
				COALESCE(price, 0) as price
			FROM request_logs
			WHERE %s
		`, strings.Join(conditions, " AND "))
	query += ` ORDER BY initial_time ASC`

	rows, err := m.db.Query(m.convertQuery(query), args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query provider stats history (range): %w", err)
	}
	defer rows.Close()

	providerBuckets := make(map[string]map[int64]*statsHistoryBucket)
	providerSummary := make(map[string]*StatsHistorySummary)
	providerLatency := make(map[string][]int64)
	providerLatencySum := make(map[string]int64)

	var summary StatsHistorySummary
	summary.Duration = durationLabel
	var latencyDurations []int64
	var latencySumMs int64

	for rows.Next() {
		var initialTimeStr string
		var status string
		var provider string
		var durationMs int64
		var inputTokens, outputTokens, cacheCreation, cacheRead int64
		var price float64

		if err := rows.Scan(&initialTimeStr, &status, &provider, &durationMs, &inputTokens, &outputTokens, &cacheCreation, &cacheRead, &price); err != nil {
			continue
		}

		initialTime := parseTimeString(initialTimeStr)
		if initialTime.IsZero() {
			continue
		}

		bucketTime := initialTime.Truncate(interval)
		bucketKey := bucketTime.Unix()

		if _, ok := providerBuckets[provider]; !ok {
			providerBuckets[provider] = make(map[int64]*statsHistoryBucket)
		}
		if _, ok := providerSummary[provider]; !ok {
			providerSummary[provider] = &StatsHistorySummary{Duration: durationLabel}
		}

		if _, ok := providerBuckets[provider][bucketKey]; !ok {
			providerBuckets[provider][bucketKey] = &statsHistoryBucket{
				dp: &StatsHistoryDataPoint{
					Timestamp: bucketTime,
				},
			}
		}

		bucket := providerBuckets[provider][bucketKey]
		isCostEligible := status != StatusPending && status != StatusTimeout && status != StatusFailover
		if isCostEligible {
			bucket.dp.Requests++
			bucket.dp.InputTokens += inputTokens
			bucket.dp.OutputTokens += outputTokens
			bucket.dp.CacheCreationInputTokens += cacheCreation
			bucket.dp.CacheReadInputTokens += cacheRead
			bucket.dp.Cost += price

			if status == StatusCompleted {
				bucket.dp.Success++
				providerSummary[provider].TotalSuccess++
				summary.TotalSuccess++
			} else if status == StatusError {
				bucket.dp.Failure++
				providerSummary[provider].TotalFailure++
				summary.TotalFailure++
			}

			if durationMs > 0 {
				bucket.durationsMs = append(bucket.durationsMs, durationMs)
				bucket.durationSumMs += durationMs

				providerLatency[provider] = append(providerLatency[provider], durationMs)
				providerLatencySum[provider] += durationMs

				latencyDurations = append(latencyDurations, durationMs)
				latencySumMs += durationMs
			}

			providerSummary[provider].TotalRequests++
			providerSummary[provider].TotalInputTokens += inputTokens
			providerSummary[provider].TotalOutputTokens += outputTokens
			providerSummary[provider].TotalCacheCreationTokens += cacheCreation
			providerSummary[provider].TotalCacheReadTokens += cacheRead
			providerSummary[provider].TotalCost += price

			summary.TotalRequests++
			summary.TotalInputTokens += inputTokens
			summary.TotalOutputTokens += outputTokens
			summary.TotalCacheCreationTokens += cacheCreation
			summary.TotalCacheReadTokens += cacheRead
			summary.TotalCost += price
		}
	}

	if summary.TotalRequests > 0 {
		summary.AvgSuccessRate = float64(summary.TotalSuccess) / float64(summary.TotalRequests) * 100
	}
	if len(latencyDurations) > 0 {
		summary.AvgDurationMs = float64(latencySumMs) / float64(len(latencyDurations))
		sort.Slice(latencyDurations, func(i, j int) bool { return latencyDurations[i] < latencyDurations[j] })
		summary.P50DurationMs = percentileMs(latencyDurations, 50)
		summary.P95DurationMs = percentileMs(latencyDurations, 95)
	}

	providerSet := make(map[string]struct{}, len(providerBuckets)+len(baselineCost))
	for p := range providerBuckets {
		providerSet[p] = struct{}{}
	}
	for p, cost := range baselineCost {
		if cost > 0 {
			providerSet[p] = struct{}{}
		}
	}

	providers := make([]string, 0, len(providerSet))
	for p := range providerSet {
		providers = append(providers, p)
	}
	sort.Slice(providers, func(i, j int) bool { return providers[i] < providers[j] })

	series := make([]ProviderStatsHistorySeries, 0, len(providers))
	for _, provider := range providers {
		if _, ok := providerBuckets[provider]; !ok {
			providerBuckets[provider] = make(map[int64]*statsHistoryBucket)
		}
		if _, ok := providerSummary[provider]; !ok {
			providerSummary[provider] = &StatsHistorySummary{Duration: durationLabel}
		}

		for _, bucket := range providerBuckets[provider] {
			if len(bucket.durationsMs) > 0 {
				bucket.dp.AvgDurationMs = float64(bucket.durationSumMs) / float64(len(bucket.durationsMs))
				sort.Slice(bucket.durationsMs, func(i, j int) bool { return bucket.durationsMs[i] < bucket.durationsMs[j] })
				bucket.dp.P50DurationMs = percentileMs(bucket.durationsMs, 50)
				bucket.dp.P95DurationMs = percentileMs(bucket.durationsMs, 95)
			}
		}

		if ps := providerSummary[provider]; ps != nil {
			if ps.TotalRequests > 0 {
				ps.AvgSuccessRate = float64(ps.TotalSuccess) / float64(ps.TotalRequests) * 100
			}
			if durations := providerLatency[provider]; len(durations) > 0 {
				ps.AvgDurationMs = float64(providerLatencySum[provider]) / float64(len(durations))
				sort.Slice(durations, func(i, j int) bool { return durations[i] < durations[j] })
				ps.P50DurationMs = percentileMs(durations, 50)
				ps.P95DurationMs = percentileMs(durations, 95)
			}
		}

		dataPoints := make([]StatsHistoryDataPoint, 0, len(bucketTimes))
		for _, bt := range bucketTimes {
			key := bt.Unix()
			if bucket, ok := providerBuckets[provider][key]; ok && bucket.dp != nil {
				dataPoints = append(dataPoints, *bucket.dp)
			} else {
				dataPoints = append(dataPoints, StatsHistoryDataPoint{Timestamp: bt})
			}
		}

		series = append(series, ProviderStatsHistorySeries{
			Provider:     provider,
			BaselineCost: baselineCost[provider],
			DataPoints:   dataPoints,
			Summary:      *providerSummary[provider],
		})
	}

	return &ProviderStatsHistoryResponse{
		Providers: series,
		Summary:   summary,
	}, nil
}

// GetChannelStatsHistory returns time-series statistics for a specific channel
func (m *Manager) GetChannelStatsHistory(channelID int, duration string, endpoint string, filters ...*RequestLogFilter) (*ChannelStatsHistoryResponse, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	var filter *RequestLogFilter
	if len(filters) > 0 {
		filter = filters[0]
	}

	// Calculate time range and interval (same logic as GetStatsHistory)
	now := time.Now()
	var since time.Time
	var interval time.Duration
	var durationLabel string

	switch duration {
	case "1h":
		since = now.Add(-1 * time.Hour)
		interval = 1 * time.Minute
		durationLabel = "1h"
	case "6h":
		since = now.Add(-6 * time.Hour)
		interval = 5 * time.Minute
		durationLabel = "6h"
	case "24h":
		since = now.Add(-24 * time.Hour)
		interval = 15 * time.Minute
		durationLabel = "24h"
	case "today":
		year, month, day := now.Date()
		since = time.Date(year, month, day, 0, 0, 0, 0, now.Location())
		elapsed := now.Sub(since)
		if elapsed < time.Hour {
			interval = 1 * time.Minute
		} else if elapsed < 6*time.Hour {
			interval = 5 * time.Minute
		} else {
			interval = 15 * time.Minute
		}
		durationLabel = "today"
	default:
		since = now.Add(-1 * time.Hour)
		interval = 1 * time.Minute
		durationLabel = "1h"
	}

	conditions := []string{"initial_time >= ?", "channel_id = ?"}
	args := []interface{}{since, channelID}
	if endpoint != "" {
		conditions = append(conditions, "endpoint = ?")
		args = append(args, endpoint)
	}
	conditions, args = appendAPIKeyScope(conditions, args, filter, "api_key_id")

	query := fmt.Sprintf(`
		SELECT
			initial_time,
			status,
			COALESCE(duration_ms, 0) as duration_ms,
			channel_name,
			COALESCE(input_tokens, 0) as input_tokens,
			COALESCE(output_tokens, 0) as output_tokens,
			COALESCE(cache_creation_input_tokens, 0) as cache_creation,
			COALESCE(cache_read_input_tokens, 0) as cache_read,
			COALESCE(price, 0) as price
		FROM request_logs
		WHERE %s
	`, strings.Join(conditions, " AND "))

	query += ` ORDER BY initial_time ASC`

	rows, err := m.db.Query(m.convertQuery(query), args...)
	if err != nil {
		return nil, fmt.Errorf("failed to query channel stats history: %w", err)
	}
	defer rows.Close()

	// Create time buckets
	buckets := make(map[int64]*statsHistoryBucket)
	var summary StatsHistorySummary
	var channelName string
	summary.Duration = durationLabel

	var latencyDurations []int64
	var latencySumMs int64

	for rows.Next() {
		var initialTimeStr string
		var status string
		var durationMs int64
		var chName string
		var inputTokens, outputTokens, cacheCreation, cacheRead int64
		var price float64

		if err := rows.Scan(&initialTimeStr, &status, &durationMs, &chName, &inputTokens, &outputTokens, &cacheCreation, &cacheRead, &price); err != nil {
			continue
		}

		if channelName == "" {
			channelName = chName
		}

		initialTime := parseTimeString(initialTimeStr)
		if initialTime.IsZero() {
			continue
		}

		// Calculate bucket key
		bucketTime := initialTime.Truncate(interval)
		bucketKey := bucketTime.Unix()

		if _, exists := buckets[bucketKey]; !exists {
			buckets[bucketKey] = &statsHistoryBucket{
				dp: &StatsHistoryDataPoint{
					Timestamp: bucketTime,
				},
			}
		}

		bucket := buckets[bucketKey]
		bucket.dp.Requests++
		bucket.dp.InputTokens += inputTokens
		bucket.dp.OutputTokens += outputTokens
		bucket.dp.CacheCreationInputTokens += cacheCreation
		bucket.dp.CacheReadInputTokens += cacheRead
		bucket.dp.Cost += price

		if status == StatusCompleted {
			bucket.dp.Success++
			summary.TotalSuccess++
		} else if status == StatusError || status == StatusTimeout {
			bucket.dp.Failure++
			summary.TotalFailure++
		}

		if durationMs > 0 {
			bucket.durationsMs = append(bucket.durationsMs, durationMs)
			bucket.durationSumMs += durationMs
			latencyDurations = append(latencyDurations, durationMs)
			latencySumMs += durationMs
		}

		summary.TotalRequests++
		summary.TotalInputTokens += inputTokens
		summary.TotalOutputTokens += outputTokens
		summary.TotalCacheCreationTokens += cacheCreation
		summary.TotalCacheReadTokens += cacheRead
		summary.TotalCost += price
	}

	if summary.TotalRequests > 0 {
		summary.AvgSuccessRate = float64(summary.TotalSuccess) / float64(summary.TotalRequests) * 100
	}

	if len(latencyDurations) > 0 {
		summary.AvgDurationMs = float64(latencySumMs) / float64(len(latencyDurations))
		sort.Slice(latencyDurations, func(i, j int) bool { return latencyDurations[i] < latencyDurations[j] })
		summary.P50DurationMs = percentileMs(latencyDurations, 50)
		summary.P95DurationMs = percentileMs(latencyDurations, 95)
	}

	// Convert to sorted slice
	dataPoints := make([]StatsHistoryDataPoint, 0, len(buckets))
	for _, bucket := range buckets {
		if len(bucket.durationsMs) > 0 {
			bucket.dp.AvgDurationMs = float64(bucket.durationSumMs) / float64(len(bucket.durationsMs))
			sort.Slice(bucket.durationsMs, func(i, j int) bool { return bucket.durationsMs[i] < bucket.durationsMs[j] })
			bucket.dp.P50DurationMs = percentileMs(bucket.durationsMs, 50)
			bucket.dp.P95DurationMs = percentileMs(bucket.durationsMs, 95)
		}
		dataPoints = append(dataPoints, *bucket.dp)
	}

	sort.Slice(dataPoints, func(i, j int) bool { return dataPoints[i].Timestamp.Before(dataPoints[j].Timestamp) })

	return &ChannelStatsHistoryResponse{
		ChannelID:   channelID,
		ChannelName: channelName,
		DataPoints:  dataPoints,
		Summary:     summary,
	}, nil
}

// generateID creates a unique request ID
func generateID() string {
	return fmt.Sprintf("req_%d", time.Now().UnixNano())
}

// parseTimeString parses a time string from SQLite in various formats
func parseTimeString(s string) time.Time {
	if s == "" {
		return time.Time{}
	}

	// Handle Go's internal time format with monotonic clock (e.g., "2025-12-15 22:41:43.377695946 +0800 CST m=+560.016976256")
	// Strip the monotonic clock part if present
	if idx := strings.Index(s, " m="); idx != -1 {
		s = s[:idx]
	}

	// Try standard library parsing first - it handles most RFC3339 variants
	if t, err := time.Parse(time.RFC3339Nano, s); err == nil {
		return t
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t
	}

	// Try Go's default time format (used when time.Time is stored as string)
	// Format: "2006-01-02 15:04:05.999999999 -0700 MST"
	if t, err := time.Parse("2006-01-02 15:04:05.999999999 -0700 MST", s); err == nil {
		return t
	}
	if t, err := time.Parse("2006-01-02 15:04:05.999999999 +0800 CST", s); err == nil {
		return t
	}

	// Try other common formats
	formats := []string{
		"2006-01-02T15:04:05.999999999-07:00",
		"2006-01-02T15:04:05-07:00",
		"2006-01-02T15:04:05Z",
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999-07",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05-07",
		"2006-01-02 15:04:05",
	}
	for _, format := range formats {
		if t, err := time.Parse(format, s); err == nil {
			return t
		}
	}
	return time.Time{}
}

func percentileMs(sorted []int64, p float64) int64 {
	n := len(sorted)
	if n == 0 {
		return 0
	}
	if n == 1 {
		return sorted[0]
	}
	if p <= 0 {
		return sorted[0]
	}
	if p >= 100 {
		return sorted[n-1]
	}

	// Linear interpolation between closest ranks for smoother percentiles on small samples.
	pos := (p / 100) * float64(n-1)
	lower := int(math.Floor(pos))
	upper := int(math.Ceil(pos))
	if lower < 0 {
		lower = 0
	}
	if upper >= n {
		upper = n - 1
	}
	if lower == upper {
		return sorted[lower]
	}
	weight := pos - float64(lower)
	value := float64(sorted[lower]) + (float64(sorted[upper])-float64(sorted[lower]))*weight
	return int64(math.Round(value))
}

// ChannelQuota represents persisted quota data for a channel
type ChannelQuota struct {
	ChannelID              int
	ChannelStableID        string
	ChannelName            string
	PlanType               string
	PrimaryUsedPercent     int
	PrimaryWindowMinutes   int
	PrimaryResetAt         *time.Time
	SecondaryUsedPercent   int
	SecondaryWindowMinutes int
	SecondaryResetAt       *time.Time
	CreditsHasCredits      bool
	CreditsUnlimited       bool
	CreditsBalance         string
	IsExceeded             bool
	ExceededAt             *time.Time
	RecoverAt              *time.Time
	ExceededReason         string
	CodexQuotaSnapshot     string
	UpdatedAt              time.Time
}

func (m *Manager) ensureChannelQuotaPersistenceColumns() error {
	if m == nil || m.db == nil {
		return nil
	}
	columns := []struct {
		name       string
		definition string
	}{
		{name: "channel_stable_id", definition: "TEXT"},
		{name: "codex_quota_snapshot", definition: "TEXT"},
	}

	for _, column := range columns {
		exists, err := m.columnExists("channel_quota", column.name)
		if err != nil {
			return fmt.Errorf("check channel_quota.%s column: %w", column.name, err)
		}
		if exists {
			continue
		}
		if _, err := m.db.Exec(fmt.Sprintf("ALTER TABLE channel_quota ADD COLUMN %s %s", column.name, column.definition)); err != nil {
			return fmt.Errorf("add channel_quota.%s column: %w", column.name, err)
		}
		log.Printf("✅ Added %s column to channel_quota table", column.name)
	}

	return nil
}

func (m *Manager) columnExists(table string, column string) (bool, error) {
	return m.columnExistsContext(context.Background(), table, column)
}

func (m *Manager) columnExistsContext(ctx context.Context, table string, column string) (bool, error) {
	if ctx == nil {
		ctx = context.Background()
	}
	helper := database.NewDialectHelper(m.dialect)
	query := helper.ColumnExistsQuery(table, column)
	var count int
	if err := m.db.QueryRowContext(ctx, query).Scan(&count); err != nil {
		return false, err
	}
	return count > 0, nil
}

// SaveChannelQuota saves or updates quota data for a channel
func (m *Manager) SaveChannelQuota(q *ChannelQuota) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	stableID := strings.TrimSpace(q.ChannelStableID)
	now := time.Now()

	if stableID != "" {
		var existingChannelID int
		err := m.db.QueryRow(m.convertQuery(`
			SELECT channel_id
			FROM channel_quota
			WHERE channel_stable_id = ?
			ORDER BY updated_at DESC
			LIMIT 1
		`), stableID).Scan(&existingChannelID)
		if err != nil && err != sql.ErrNoRows {
			return err
		}
		if err == nil {
			targetChannelID := existingChannelID
			if q.ChannelID != existingChannelID {
				available, err := m.channelQuotaIDAvailableForStableID(q.ChannelID, stableID)
				if err != nil {
					return err
				}
				if available {
					targetChannelID = q.ChannelID
				}
			}

			return m.updateChannelQuotaByID(existingChannelID, targetChannelID, q, now)
		}

		insertChannelID := q.ChannelID
		available, err := m.channelQuotaIDAvailableForStableID(q.ChannelID, stableID)
		if err != nil {
			return err
		}
		if !available {
			insertChannelID, err = m.nextSyntheticChannelQuotaID()
			if err != nil {
				return err
			}
		}
		return m.insertOrUpdateChannelQuota(insertChannelID, q, now)
	}

	return m.insertOrUpdateChannelQuota(q.ChannelID, q, now)
}

func (m *Manager) channelQuotaIDAvailableForStableID(channelID int, _ string) (bool, error) {
	var existingStableID sql.NullString
	err := m.db.QueryRow(m.convertQuery(`
		SELECT channel_stable_id
		FROM channel_quota
		WHERE channel_id = ?
	`), channelID).Scan(&existingStableID)
	if err == sql.ErrNoRows {
		return true, nil
	}
	if err != nil {
		return false, err
	}
	return false, nil
}

func (m *Manager) nextSyntheticChannelQuotaID() (int, error) {
	var minID sql.NullInt64
	if err := m.db.QueryRow(`
		SELECT MIN(channel_id)
		FROM channel_quota
		WHERE channel_id < 0
	`).Scan(&minID); err != nil {
		return 0, err
	}
	if !minID.Valid {
		return -1, nil
	}
	return int(minID.Int64) - 1, nil
}

func (m *Manager) updateChannelQuotaByID(existingChannelID int, targetChannelID int, q *ChannelQuota, updatedAt time.Time) error {
	query := `
	UPDATE channel_quota SET
		channel_id = ?,
		channel_stable_id = ?,
		channel_name = ?,
		plan_type = ?,
		primary_used_percent = ?,
		primary_window_minutes = ?,
		primary_reset_at = ?,
		secondary_used_percent = ?,
		secondary_window_minutes = ?,
		secondary_reset_at = ?,
		credits_has_credits = ?,
		credits_unlimited = ?,
		credits_balance = ?,
		is_exceeded = ?,
		exceeded_at = ?,
		recover_at = ?,
		exceeded_reason = ?,
		codex_quota_snapshot = ?,
		updated_at = ?
	WHERE channel_id = ?
	`

	_, err := m.db.Exec(m.convertQuery(query),
		targetChannelID, q.ChannelStableID, q.ChannelName, q.PlanType,
		q.PrimaryUsedPercent, q.PrimaryWindowMinutes, q.PrimaryResetAt,
		q.SecondaryUsedPercent, q.SecondaryWindowMinutes, q.SecondaryResetAt,
		q.CreditsHasCredits, q.CreditsUnlimited, q.CreditsBalance,
		q.IsExceeded, q.ExceededAt, q.RecoverAt, q.ExceededReason, q.CodexQuotaSnapshot, updatedAt,
		existingChannelID,
	)
	return err
}

func (m *Manager) insertOrUpdateChannelQuota(channelID int, q *ChannelQuota, updatedAt time.Time) error {
	query := `
	INSERT INTO channel_quota (
		channel_id, channel_stable_id, channel_name, plan_type,
		primary_used_percent, primary_window_minutes, primary_reset_at,
		secondary_used_percent, secondary_window_minutes, secondary_reset_at,
		credits_has_credits, credits_unlimited, credits_balance,
		is_exceeded, exceeded_at, recover_at, exceeded_reason, codex_quota_snapshot, updated_at
	) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
	ON CONFLICT(channel_id) DO UPDATE SET
		channel_stable_id = excluded.channel_stable_id,
		channel_name = excluded.channel_name,
		plan_type = excluded.plan_type,
		primary_used_percent = excluded.primary_used_percent,
		primary_window_minutes = excluded.primary_window_minutes,
		primary_reset_at = excluded.primary_reset_at,
		secondary_used_percent = excluded.secondary_used_percent,
		secondary_window_minutes = excluded.secondary_window_minutes,
		secondary_reset_at = excluded.secondary_reset_at,
		credits_has_credits = excluded.credits_has_credits,
		credits_unlimited = excluded.credits_unlimited,
		credits_balance = excluded.credits_balance,
		is_exceeded = excluded.is_exceeded,
		exceeded_at = excluded.exceeded_at,
		recover_at = excluded.recover_at,
		exceeded_reason = excluded.exceeded_reason,
		codex_quota_snapshot = excluded.codex_quota_snapshot,
		updated_at = excluded.updated_at
	`

	_, err := m.db.Exec(m.convertQuery(query),
		channelID, q.ChannelStableID, q.ChannelName, q.PlanType,
		q.PrimaryUsedPercent, q.PrimaryWindowMinutes, q.PrimaryResetAt,
		q.SecondaryUsedPercent, q.SecondaryWindowMinutes, q.SecondaryResetAt,
		q.CreditsHasCredits, q.CreditsUnlimited, q.CreditsBalance,
		q.IsExceeded, q.ExceededAt, q.RecoverAt, q.ExceededReason, q.CodexQuotaSnapshot, updatedAt,
	)
	return err
}

// GetChannelQuota retrieves quota data for a specific channel
func (m *Manager) GetChannelQuota(channelID int) (*ChannelQuota, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	query := `
	SELECT channel_id, channel_stable_id, channel_name, plan_type,
		primary_used_percent, primary_window_minutes, primary_reset_at,
		secondary_used_percent, secondary_window_minutes, secondary_reset_at,
		credits_has_credits, credits_unlimited, credits_balance,
		is_exceeded, exceeded_at, recover_at, exceeded_reason, codex_quota_snapshot, updated_at
	FROM channel_quota WHERE channel_id = ?
	`

	var q ChannelQuota
	var primaryResetAt, secondaryResetAt, exceededAt, recoverAt sql.NullTime
	var channelStableID, planType, creditsBalance, exceededReason, codexQuotaSnapshot sql.NullString

	err := m.db.QueryRow(m.convertQuery(query), channelID).Scan(
		&q.ChannelID, &channelStableID, &q.ChannelName, &planType,
		&q.PrimaryUsedPercent, &q.PrimaryWindowMinutes, &primaryResetAt,
		&q.SecondaryUsedPercent, &q.SecondaryWindowMinutes, &secondaryResetAt,
		&q.CreditsHasCredits, &q.CreditsUnlimited, &creditsBalance,
		&q.IsExceeded, &exceededAt, &recoverAt, &exceededReason, &codexQuotaSnapshot, &q.UpdatedAt,
	)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}

	applyChannelQuotaNullableText(&q, channelStableID, planType, creditsBalance, exceededReason, codexQuotaSnapshot)
	if primaryResetAt.Valid {
		q.PrimaryResetAt = &primaryResetAt.Time
	}
	if secondaryResetAt.Valid {
		q.SecondaryResetAt = &secondaryResetAt.Time
	}
	if exceededAt.Valid {
		q.ExceededAt = &exceededAt.Time
	}
	if recoverAt.Valid {
		q.RecoverAt = &recoverAt.Time
	}

	return &q, nil
}

// GetAllChannelQuotas retrieves all stored quota data
func (m *Manager) GetAllChannelQuotas() ([]*ChannelQuota, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	query := `
	SELECT channel_id, channel_stable_id, channel_name, plan_type,
		primary_used_percent, primary_window_minutes, primary_reset_at,
		secondary_used_percent, secondary_window_minutes, secondary_reset_at,
		credits_has_credits, credits_unlimited, credits_balance,
		is_exceeded, exceeded_at, recover_at, exceeded_reason, codex_quota_snapshot, updated_at
	FROM channel_quota
	`

	rows, err := m.db.Query(query)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var quotas []*ChannelQuota
	for rows.Next() {
		var q ChannelQuota
		var primaryResetAt, secondaryResetAt, exceededAt, recoverAt sql.NullTime
		var channelStableID, planType, creditsBalance, exceededReason, codexQuotaSnapshot sql.NullString

		err := rows.Scan(
			&q.ChannelID, &channelStableID, &q.ChannelName, &planType,
			&q.PrimaryUsedPercent, &q.PrimaryWindowMinutes, &primaryResetAt,
			&q.SecondaryUsedPercent, &q.SecondaryWindowMinutes, &secondaryResetAt,
			&q.CreditsHasCredits, &q.CreditsUnlimited, &creditsBalance,
			&q.IsExceeded, &exceededAt, &recoverAt, &exceededReason, &codexQuotaSnapshot, &q.UpdatedAt,
		)
		if err != nil {
			return nil, err
		}

		applyChannelQuotaNullableText(&q, channelStableID, planType, creditsBalance, exceededReason, codexQuotaSnapshot)
		if primaryResetAt.Valid {
			q.PrimaryResetAt = &primaryResetAt.Time
		}
		if secondaryResetAt.Valid {
			q.SecondaryResetAt = &secondaryResetAt.Time
		}
		if exceededAt.Valid {
			q.ExceededAt = &exceededAt.Time
		}
		if recoverAt.Valid {
			q.RecoverAt = &recoverAt.Time
		}

		quotas = append(quotas, &q)
	}

	return quotas, rows.Err()
}

func applyChannelQuotaNullableText(q *ChannelQuota, channelStableID, planType, creditsBalance, exceededReason, codexQuotaSnapshot sql.NullString) {
	if q == nil {
		return
	}
	if channelStableID.Valid {
		q.ChannelStableID = channelStableID.String
	}
	if planType.Valid {
		q.PlanType = planType.String
	}
	if creditsBalance.Valid {
		q.CreditsBalance = creditsBalance.String
	}
	if exceededReason.Valid {
		q.ExceededReason = exceededReason.String
	}
	if codexQuotaSnapshot.Valid {
		q.CodexQuotaSnapshot = codexQuotaSnapshot.String
	}
}

// ChannelSuspension represents a suspended channel record
type ChannelSuspension struct {
	ChannelID      int       `json:"channelId"`
	ChannelType    string    `json:"channelType"` // "messages" or "responses"
	SuspendedAt    time.Time `json:"suspendedAt"`
	SuspendedUntil time.Time `json:"suspendedUntil"`
	Reason         string    `json:"reason"`
}

// SuspendChannel marks a channel as suspended until the specified time
func (m *Manager) SuspendChannel(channelID int, channelType string, suspendedUntil time.Time, reason string) error {
	m.mu.Lock()
	defer m.mu.Unlock()

	var query string
	if m.dialect == database.DialectPostgreSQL {
		query = `
			INSERT INTO channel_suspensions (channel_id, channel_type, suspended_at, suspended_until, reason)
			VALUES ($1, $2, $3, $4, $5)
			ON CONFLICT (channel_id, channel_type) DO UPDATE SET
				suspended_at = EXCLUDED.suspended_at,
				suspended_until = EXCLUDED.suspended_until,
				reason = EXCLUDED.reason
		`
	} else {
		query = `
			INSERT OR REPLACE INTO channel_suspensions (channel_id, channel_type, suspended_at, suspended_until, reason)
			VALUES (?, ?, ?, ?, ?)
		`
	}
	_, err := m.db.Exec(query, channelID, channelType, time.Now(), suspendedUntil, reason)
	if err != nil {
		return fmt.Errorf("failed to suspend channel: %w", err)
	}

	log.Printf("⏸️ Channel [%d] (%s) suspended until %s, reason: %s",
		channelID, channelType, suspendedUntil.Format(time.RFC3339), reason)
	return nil
}

// IsChannelSuspended checks if a channel is currently suspended
// Returns (isSuspended, suspendedUntil, reason)
func (m *Manager) IsChannelSuspended(channelID int, channelType string) (bool, time.Time, string) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var suspendedUntil time.Time
	var reason sql.NullString

	query := `SELECT suspended_until, reason FROM channel_suspensions WHERE channel_id = ? AND channel_type = ?`
	err := m.db.QueryRow(m.convertQuery(query), channelID, channelType).Scan(&suspendedUntil, &reason)
	if err != nil {
		if !errors.Is(err, sql.ErrNoRows) {
			// Real DB error - log it but treat as not suspended to avoid blocking requests
			log.Printf("⚠️ DB error checking channel [%d] (%s) suspension: %v", channelID, channelType, err)
		}
		return false, time.Time{}, ""
	}

	// Check if suspension has expired
	now := time.Now()
	if now.After(suspendedUntil) {
		// Suspension expired - periodic cleanup will handle removal
		log.Printf("⏸️ Channel [%d] (%s) suspension expired (until: %s, now: %s)",
			channelID, channelType, suspendedUntil.Format(time.RFC3339), now.Format(time.RFC3339))
		return false, time.Time{}, ""
	}

	reasonStr := ""
	if reason.Valid {
		reasonStr = reason.String
	}
	log.Printf("⏸️ Channel [%d] (%s) is suspended until %s (reason: %s)",
		channelID, channelType, suspendedUntil.Format(time.RFC3339), reasonStr)
	return true, suspendedUntil, reasonStr
}

// ClearChannelSuspension removes the suspension for a channel
// Returns (cleared, error) where cleared indicates if a suspension was actually removed
func (m *Manager) ClearChannelSuspension(channelID int, channelType string) (bool, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	query := `DELETE FROM channel_suspensions WHERE channel_id = ? AND channel_type = ?`
	result, err := m.db.Exec(m.convertQuery(query), channelID, channelType)
	if err != nil {
		return false, fmt.Errorf("failed to clear channel suspension: %w", err)
	}

	rowsAffected, _ := result.RowsAffected()
	if rowsAffected > 0 {
		log.Printf("✅ Channel [%d] (%s) suspension cleared", channelID, channelType)
	}
	return rowsAffected > 0, nil
}

// ClearExpiredSuspensions removes all expired suspensions
func (m *Manager) ClearExpiredSuspensions() (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	query := `DELETE FROM channel_suspensions WHERE suspended_until < ?`
	result, err := m.db.Exec(m.convertQuery(query), time.Now())
	if err != nil {
		return 0, fmt.Errorf("failed to clear expired suspensions: %w", err)
	}

	return result.RowsAffected()
}

// GetAllSuspensions returns all current suspensions
func (m *Manager) GetAllSuspensions() ([]*ChannelSuspension, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	query := `SELECT channel_id, channel_type, suspended_at, suspended_until, reason
			  FROM channel_suspensions
			  WHERE suspended_until > ?
			  ORDER BY channel_id, channel_type`

	rows, err := m.db.Query(m.convertQuery(query), time.Now())
	if err != nil {
		return nil, fmt.Errorf("failed to get suspensions: %w", err)
	}
	defer rows.Close()

	var suspensions []*ChannelSuspension
	for rows.Next() {
		var s ChannelSuspension
		var reason sql.NullString
		err := rows.Scan(&s.ChannelID, &s.ChannelType, &s.SuspendedAt, &s.SuspendedUntil, &reason)
		if err != nil {
			return nil, err
		}
		if reason.Valid {
			s.Reason = reason.String
		}
		suspensions = append(suspensions, &s)
	}

	return suspensions, rows.Err()
}
