package requestlog

import (
	"bytes"
	"compress/gzip"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"time"
)

// DebugLogEntry represents full request/response data for debugging
type DebugLogEntry struct {
	RequestID              string            `json:"requestId"`
	RequestMethod          string            `json:"requestMethod"`
	RequestPath            string            `json:"requestPath"`
	RequestHeaders         map[string]string `json:"requestHeaders"`
	RequestHeadersRaw      map[string]string `json:"requestHeadersRaw,omitempty"`
	RequestRemovedHeaders  map[string]string `json:"requestRemovedHeaders,omitempty"`
	RequestModifiedHeaders map[string]string `json:"requestModifiedHeaders,omitempty"`
	RequestBody            string            `json:"requestBody"`
	RequestBodySize        int               `json:"requestBodySize"`
	ResponseStatus         int               `json:"responseStatus"`
	ResponseHeaders        map[string]string `json:"responseHeaders"`
	ResponseHeadersRaw     map[string]string `json:"responseHeadersRaw,omitempty"`
	ResponseBody           string            `json:"responseBody"`
	ResponseBodySize       int               `json:"responseBodySize"`
	CreatedAt              time.Time         `json:"createdAt"`
}

// sensitiveHeaders are headers that should be masked in debug logs
var sensitiveHeaders = []string{
	"authorization",
	"x-api-key",
	"cookie",
	"set-cookie",
	"proxy-authorization",
}

// compressData compresses data using gzip
func compressData(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}

	var buf bytes.Buffer
	writer := gzip.NewWriter(&buf)
	if _, err := writer.Write(data); err != nil {
		return nil, fmt.Errorf("gzip write failed: %w", err)
	}
	if err := writer.Close(); err != nil {
		return nil, fmt.Errorf("gzip close failed: %w", err)
	}
	return buf.Bytes(), nil
}

// decompressData decompresses gzip data
func decompressData(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, nil
	}

	reader, err := gzip.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("gzip reader failed: %w", err)
	}
	defer reader.Close()

	result, err := io.ReadAll(reader)
	if err != nil {
		return nil, fmt.Errorf("gzip read failed: %w", err)
	}
	return result, nil
}

// maskSensitiveHeaders masks sensitive header values
func maskSensitiveHeaders(headers map[string]string) map[string]string {
	result := make(map[string]string, len(headers))
	for k, v := range headers {
		lowerKey := strings.ToLower(k)
		isSensitive := false
		for _, sensitive := range sensitiveHeaders {
			if lowerKey == sensitive {
				isSensitive = true
				break
			}
		}
		if isSensitive && len(v) > 12 {
			// Show first 8 and last 4 characters
			result[k] = v[:8] + "..." + v[len(v)-4:]
		} else if isSensitive {
			result[k] = "***"
		} else {
			result[k] = v
		}
	}
	return result
}

// HttpHeadersToMap converts http.Header to map[string]string
func HttpHeadersToMap(h http.Header) map[string]string {
	result := make(map[string]string, len(h))
	for k, v := range h {
		if len(v) > 0 {
			result[k] = strings.Join(v, ", ")
		}
	}
	return result
}

// truncateBody truncates body if it exceeds maxSize
func truncateBody(body []byte, maxSize int) []byte {
	if maxSize <= 0 || len(body) <= maxSize {
		return body
	}
	truncated := body[:maxSize]
	return append(truncated, []byte("\n... [truncated]")...)
}

// AddDebugLog stores compressed request/response data
func (m *Manager) AddDebugLog(entry *DebugLogEntry) error {
	if entry == nil || entry.RequestID == "" {
		return fmt.Errorf("invalid debug log entry")
	}

	// Serialize raw headers to JSON. Masking is applied on read so the API can expose
	// both masked and raw views to admin-only consumers.
	reqHeadersJSON, err := json.Marshal(entry.RequestHeaders)
	if err != nil {
		return fmt.Errorf("failed to marshal request headers: %w", err)
	}
	respHeadersJSON, err := json.Marshal(entry.ResponseHeaders)
	if err != nil {
		return fmt.Errorf("failed to marshal response headers: %w", err)
	}
	reqRemovedHeadersJSON, err := json.Marshal(entry.RequestRemovedHeaders)
	if err != nil {
		return fmt.Errorf("failed to marshal removed request headers: %w", err)
	}
	reqModifiedHeadersJSON, err := json.Marshal(entry.RequestModifiedHeaders)
	if err != nil {
		return fmt.Errorf("failed to marshal modified request headers: %w", err)
	}

	// Compress data
	compReqHeaders, err := compressData(reqHeadersJSON)
	if err != nil {
		return fmt.Errorf("failed to compress request headers: %w", err)
	}
	compReqBody, err := compressData([]byte(entry.RequestBody))
	if err != nil {
		return fmt.Errorf("failed to compress request body: %w", err)
	}
	compRespHeaders, err := compressData(respHeadersJSON)
	if err != nil {
		return fmt.Errorf("failed to compress response headers: %w", err)
	}
	compReqRemovedHeaders, err := compressData(reqRemovedHeadersJSON)
	if err != nil {
		return fmt.Errorf("failed to compress removed request headers: %w", err)
	}
	compReqModifiedHeaders, err := compressData(reqModifiedHeadersJSON)
	if err != nil {
		return fmt.Errorf("failed to compress modified request headers: %w", err)
	}
	compRespBody, err := compressData([]byte(entry.ResponseBody))
	if err != nil {
		return fmt.Errorf("failed to compress response body: %w", err)
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	now := time.Now()
	if err := m.addDebugLogVersionedLocked(
		entry,
		compReqHeaders, compReqRemovedHeaders, compReqModifiedHeaders,
		compReqBody, compRespHeaders, compRespBody, now,
	); err != nil {
		if !isAnyMissingColumnErr(err) {
			return fmt.Errorf("failed to insert debug log: %w", err)
		}
		if err := m.addDebugLogLegacyLocked(
			entry,
			compReqHeaders, compReqRemovedHeaders, compReqModifiedHeaders,
			compReqBody, compRespHeaders, compRespBody, now,
		); err != nil {
			return fmt.Errorf("failed to insert debug log: %w", err)
		}
	}

	// Broadcast debug data available event (skip if no clients to save memory)
	if m.broadcaster != nil && m.broadcaster.HasClients() {
		m.broadcaster.Broadcast(NewLogDebugDataEvent(entry.RequestID))
	}

	return nil
}

func (m *Manager) addDebugLogVersionedLocked(
	entry *DebugLogEntry,
	compReqHeaders, compReqRemovedHeaders, compReqModifiedHeaders []byte,
	compReqBody, compRespHeaders, compRespBody []byte,
	createdAt time.Time,
) error {
	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	res, err := tx.Exec(m.convertQuery(`UPDATE request_logs SET debug_capture_seq = debug_capture_seq + 1 WHERE id = ?`), entry.RequestID)
	if err != nil {
		return err
	}
	affected, err := res.RowsAffected()
	if err == nil && affected == 0 {
		return fmt.Errorf("request log %s not found", entry.RequestID)
	}

	var captureSeq int64
	if err := tx.QueryRow(m.convertQuery(`SELECT debug_capture_seq FROM request_logs WHERE id = ?`), entry.RequestID).Scan(&captureSeq); err != nil {
		return err
	}

	upsertQuery := m.convertQuery(`
		INSERT INTO request_debug_logs (
			request_id, request_method, request_path,
			request_headers, request_removed_headers, request_modified_headers, request_body, request_body_size,
			response_status, response_headers, response_body, response_body_size,
			created_at, capture_seq, local_purge_seq
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 0)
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
			local_purge_seq = 0
	`)

	if _, err := tx.Exec(upsertQuery,
		entry.RequestID,
		entry.RequestMethod,
		entry.RequestPath,
		compReqHeaders,
		compReqRemovedHeaders,
		compReqModifiedHeaders,
		compReqBody,
		entry.RequestBodySize,
		entry.ResponseStatus,
		compRespHeaders,
		compRespBody,
		entry.ResponseBodySize,
		createdAt,
		captureSeq,
	); err != nil {
		return err
	}

	return tx.Commit()
}

func (m *Manager) addDebugLogLegacyLocked(
	entry *DebugLogEntry,
	compReqHeaders, compReqRemovedHeaders, compReqModifiedHeaders []byte,
	compReqBody, compRespHeaders, compRespBody []byte,
	createdAt time.Time,
) error {
	query := m.convertQuery(`
		INSERT INTO request_debug_logs (
			request_id, request_method, request_path,
			request_headers, request_removed_headers, request_modified_headers, request_body, request_body_size,
			response_status, response_headers, response_body, response_body_size,
			created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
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
			created_at = EXCLUDED.created_at
	`)
	noModifiedQuery := m.convertQuery(`
		INSERT INTO request_debug_logs (
			request_id, request_method, request_path,
			request_headers, request_removed_headers, request_body, request_body_size,
			response_status, response_headers, response_body, response_body_size,
			created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (request_id) DO UPDATE SET
			request_method = EXCLUDED.request_method,
			request_path = EXCLUDED.request_path,
			request_headers = EXCLUDED.request_headers,
			request_removed_headers = EXCLUDED.request_removed_headers,
			request_body = EXCLUDED.request_body,
			request_body_size = EXCLUDED.request_body_size,
			response_status = EXCLUDED.response_status,
			response_headers = EXCLUDED.response_headers,
			response_body = EXCLUDED.response_body,
			response_body_size = EXCLUDED.response_body_size,
			created_at = EXCLUDED.created_at
	`)
	legacyQuery := m.convertQuery(`
		INSERT INTO request_debug_logs (
			request_id, request_method, request_path,
			request_headers, request_body, request_body_size,
			response_status, response_headers, response_body, response_body_size,
			created_at
		) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT (request_id) DO UPDATE SET
			request_method = EXCLUDED.request_method,
			request_path = EXCLUDED.request_path,
			request_headers = EXCLUDED.request_headers,
			request_body = EXCLUDED.request_body,
			request_body_size = EXCLUDED.request_body_size,
			response_status = EXCLUDED.response_status,
			response_headers = EXCLUDED.response_headers,
			response_body = EXCLUDED.response_body,
			response_body_size = EXCLUDED.response_body_size,
			created_at = EXCLUDED.created_at
	`)

	_, err := m.db.Exec(query,
		entry.RequestID,
		entry.RequestMethod,
		entry.RequestPath,
		compReqHeaders,
		compReqRemovedHeaders,
		compReqModifiedHeaders,
		compReqBody,
		entry.RequestBodySize,
		entry.ResponseStatus,
		compRespHeaders,
		compRespBody,
		entry.ResponseBodySize,
		createdAt,
	)
	if err != nil && isAnyMissingColumnErr(err) {
		_, err = m.db.Exec(noModifiedQuery,
			entry.RequestID,
			entry.RequestMethod,
			entry.RequestPath,
			compReqHeaders,
			compReqRemovedHeaders,
			compReqBody,
			entry.RequestBodySize,
			entry.ResponseStatus,
			compRespHeaders,
			compRespBody,
			entry.ResponseBodySize,
			createdAt,
		)
		if err != nil && isAnyMissingColumnErr(err) {
			_, err = m.db.Exec(legacyQuery,
				entry.RequestID,
				entry.RequestMethod,
				entry.RequestPath,
				compReqHeaders,
				compReqBody,
				entry.RequestBodySize,
				entry.ResponseStatus,
				compRespHeaders,
				compRespBody,
				entry.ResponseBodySize,
				createdAt,
			)
		}
	}
	return err
}

type nullableTimestamp struct {
	Time  time.Time
	Valid bool
}

func (nt *nullableTimestamp) Scan(value interface{}) error {
	if value == nil {
		nt.Time = time.Time{}
		nt.Valid = false
		return nil
	}
	switch v := value.(type) {
	case time.Time:
		nt.Time = v
		nt.Valid = true
		return nil
	case string:
		if strings.TrimSpace(v) == "" {
			nt.Time = time.Time{}
			nt.Valid = false
			return nil
		}
		nt.Time = parseTimeString(v)
		nt.Valid = !nt.Time.IsZero()
		return nil
	case []byte:
		s := string(v)
		if strings.TrimSpace(s) == "" {
			nt.Time = time.Time{}
			nt.Valid = false
			return nil
		}
		nt.Time = parseTimeString(s)
		nt.Valid = !nt.Time.IsZero()
		return nil
	default:
		return fmt.Errorf("cannot scan %T into nullableTimestamp", value)
	}
}

func decompressDebugLogEntry(
	entry *DebugLogEntry,
	reqHeadersBlob, reqRemovedHeadersBlob, reqModifiedHeadersBlob, reqBodyBlob, respHeadersBlob, respBodyBlob []byte,
) {
	if reqHeadersData, err := decompressData(reqHeadersBlob); err == nil && len(reqHeadersData) > 0 {
		_ = json.Unmarshal(reqHeadersData, &entry.RequestHeadersRaw)
		entry.RequestHeaders = maskSensitiveHeaders(entry.RequestHeadersRaw)
	}
	if reqRemovedHeadersData, err := decompressData(reqRemovedHeadersBlob); err == nil && len(reqRemovedHeadersData) > 0 {
		_ = json.Unmarshal(reqRemovedHeadersData, &entry.RequestRemovedHeaders)
	}
	if reqModifiedHeadersData, err := decompressData(reqModifiedHeadersBlob); err == nil && len(reqModifiedHeadersData) > 0 {
		_ = json.Unmarshal(reqModifiedHeadersData, &entry.RequestModifiedHeaders)
	}
	if respHeadersData, err := decompressData(respHeadersBlob); err == nil && len(respHeadersData) > 0 {
		_ = json.Unmarshal(respHeadersData, &entry.ResponseHeadersRaw)
		entry.ResponseHeaders = maskSensitiveHeaders(entry.ResponseHeadersRaw)
	}
	if reqBodyData, err := decompressData(reqBodyBlob); err == nil {
		entry.RequestBody = string(reqBodyData)
	}
	if respBodyData, err := decompressData(respBodyBlob); err == nil {
		entry.ResponseBody = string(respBodyData)
	}
}

// GetDebugLog retrieves and decompresses local debug data from Primary.
func (m *Manager) GetDebugLog(requestID string) (*DebugLogEntry, error) {
	entry, err := m.getLocalDebugLog(context.Background(), requestID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	return entry, err
}

// GetDebugLogContext retrieves debug data from Primary first, falling back to Archive PG when
// Primary misses and has_archived_debug is true on request_logs.
func (m *Manager) GetDebugLogContext(ctx context.Context, requestID string) (*DebugLogEntry, error) {
	if ctx == nil {
		ctx = context.Background()
	}

	entry, err := m.getLocalDebugLog(ctx, requestID)
	if err == nil {
		return entry, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return nil, err
	}

	archived, err := m.hasArchivedDebugFlag(ctx, requestID)
	if err != nil {
		return nil, err
	}
	if !archived {
		return nil, nil
	}

	return m.getArchivedDebugLog(ctx, requestID)
}

func (m *Manager) getLocalDebugLog(ctx context.Context, requestID string) (*DebugLogEntry, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	query := m.convertQuery(`
	SELECT request_id, request_method, request_path,
		   request_headers, request_removed_headers, request_modified_headers, request_body, request_body_size,
		   response_status, response_headers, response_body, response_body_size,
		   created_at
	FROM request_debug_logs
	WHERE request_id = ?
	`)
	noModifiedQuery := m.convertQuery(`
	SELECT request_id, request_method, request_path,
		   request_headers, request_removed_headers, request_body, request_body_size,
		   response_status, response_headers, response_body, response_body_size,
		   created_at
	FROM request_debug_logs
	WHERE request_id = ?
	`)
	legacyQuery := m.convertQuery(`
	SELECT request_id, request_method, request_path,
		   request_headers, request_body, request_body_size,
		   response_status, response_headers, response_body, response_body_size,
		   created_at
	FROM request_debug_logs
	WHERE request_id = ?
	`)

	var entry DebugLogEntry
	var reqHeadersBlob, reqRemovedHeadersBlob, reqModifiedHeadersBlob, reqBodyBlob, respHeadersBlob, respBodyBlob []byte
	var reqBodySize, respStatus, respBodySize sql.NullInt64
	var createdAt nullableTimestamp

	err := m.db.QueryRowContext(ctx, query, requestID).Scan(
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
	if err != nil && isAnyMissingColumnErr(err) {
		reqRemovedHeadersBlob = nil
		reqModifiedHeadersBlob = nil
		err = m.db.QueryRowContext(ctx, noModifiedQuery, requestID).Scan(
			&entry.RequestID,
			&entry.RequestMethod,
			&entry.RequestPath,
			&reqHeadersBlob,
			&reqRemovedHeadersBlob,
			&reqBodyBlob,
			&reqBodySize,
			&respStatus,
			&respHeadersBlob,
			&respBodyBlob,
			&respBodySize,
			&createdAt,
		)
		if err != nil && isAnyMissingColumnErr(err) {
			reqRemovedHeadersBlob = nil
			err = m.db.QueryRowContext(ctx, legacyQuery, requestID).Scan(
				&entry.RequestID,
				&entry.RequestMethod,
				&entry.RequestPath,
				&reqHeadersBlob,
				&reqBodyBlob,
				&reqBodySize,
				&respStatus,
				&respHeadersBlob,
				&respBodyBlob,
				&respBodySize,
				&createdAt,
			)
		}
	}
	if errors.Is(err, sql.ErrNoRows) {
		return nil, sql.ErrNoRows
	}
	if err != nil {
		return nil, fmt.Errorf("failed to query debug log: %w", err)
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

func (m *Manager) hasArchivedDebugFlag(ctx context.Context, requestID string) (bool, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var archived sql.NullBool
	err := m.db.QueryRowContext(ctx, m.convertQuery(`SELECT has_archived_debug FROM request_logs WHERE id = ?`), requestID).Scan(&archived)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		if isMissingColumnErr(err, "has_archived_debug") {
			return false, nil
		}
		return false, fmt.Errorf("failed to query archived debug flag: %w", err)
	}
	return archived.Valid && archived.Bool, nil
}

// HasDebugLog checks if debug data exists for a request
func (m *Manager) HasDebugLog(requestID string) bool {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var count int
	err := m.db.QueryRow(m.convertQuery(`SELECT COUNT(*) FROM request_debug_logs WHERE request_id = ?`), requestID).Scan(&count)
	if err != nil {
		return false
	}
	return count > 0
}

// PurgeExpiredDebugLogs removes logs older than retention period (legacy single-tier)
func (m *Manager) PurgeExpiredDebugLogs(retentionHours int) (int64, error) {
	if retentionHours <= 0 {
		retentionHours = 24
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	cutoff := time.Now().Add(-time.Duration(retentionHours) * time.Hour)
	result, err := m.db.Exec(m.convertQuery(`DELETE FROM request_debug_logs WHERE created_at < ?`), cutoff)
	if err != nil {
		return 0, fmt.Errorf("failed to purge expired debug logs: %w", err)
	}

	return result.RowsAffected()
}

// PurgeExpiredDebugLogsTwoTier removes bodies after fullRetentionHours, then entire rows after headerRetentionHours
func (m *Manager) PurgeExpiredDebugLogsTwoTier(fullRetentionHours, headerRetentionHours int) (bodiesDeleted, rowsDeleted int64, err error) {
	if fullRetentionHours <= 0 {
		fullRetentionHours = 24
	}
	headerRetentionForever := headerRetentionHours == 0
	if headerRetentionHours < 0 {
		headerRetentionHours = 168 // 7 days
	}
	// Ensure header retention is at least as long as full retention
	if !headerRetentionForever && headerRetentionHours < fullRetentionHours {
		headerRetentionHours = fullRetentionHours
	}

	m.mu.Lock()
	defer m.mu.Unlock()

	// Step 1: Delete bodies older than fullRetentionHours (increment local_purge_seq while keeping capture_seq unchanged)
	bodyCutoff := time.Now().Add(-time.Duration(fullRetentionHours) * time.Hour)
	bodyResult, err := m.db.Exec(
		m.convertQuery(`UPDATE request_debug_logs SET request_body = NULL, response_body = NULL, local_purge_seq = local_purge_seq + 1 WHERE created_at < ? AND (request_body IS NOT NULL OR response_body IS NOT NULL)`),
		bodyCutoff,
	)
	if err != nil && isMissingColumnErr(err, "local_purge_seq") {
		bodyResult, err = m.db.Exec(
			m.convertQuery(`UPDATE request_debug_logs SET request_body = NULL, response_body = NULL WHERE created_at < ? AND (request_body IS NOT NULL OR response_body IS NOT NULL)`),
			bodyCutoff,
		)
	}
	if err != nil {
		return 0, 0, fmt.Errorf("failed to purge debug log bodies: %w", err)
	}
	bodiesDeleted, _ = bodyResult.RowsAffected()

	if headerRetentionForever {
		return bodiesDeleted, 0, nil
	}

	// Step 2: Delete entire rows older than headerRetentionHours
	headerCutoff := time.Now().Add(-time.Duration(headerRetentionHours) * time.Hour)
	rowResult, err := m.db.Exec(
		m.convertQuery(`DELETE FROM request_debug_logs WHERE created_at < ?`),
		headerCutoff,
	)
	if err != nil {
		return bodiesDeleted, 0, fmt.Errorf("failed to purge debug log rows: %w", err)
	}
	rowsDeleted, _ = rowResult.RowsAffected()

	return bodiesDeleted, rowsDeleted, nil
}

// PurgeAllDebugLogHeaders clears stored header data and removes rows that become empty.
func (m *Manager) PurgeAllDebugLogHeaders() (headersCleared, rowsDeleted int64, err error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	updateQuery := `UPDATE request_debug_logs
		SET request_headers = NULL, request_removed_headers = NULL, request_modified_headers = NULL, response_headers = NULL,
		    local_purge_seq = local_purge_seq + 1
		WHERE request_headers IS NOT NULL OR request_removed_headers IS NOT NULL OR request_modified_headers IS NOT NULL OR response_headers IS NOT NULL`
	deleteQuery := `DELETE FROM request_debug_logs
		WHERE request_headers IS NULL
		  AND request_removed_headers IS NULL
		  AND request_modified_headers IS NULL
		  AND response_headers IS NULL
		  AND (request_body IS NULL OR length(request_body) = 0)
		  AND (response_body IS NULL OR length(response_body) = 0)`

	result, err := m.db.Exec(m.convertQuery(updateQuery))
	if err != nil && isMissingColumnErr(err, "local_purge_seq") {
		updateQuery = `UPDATE request_debug_logs
			SET request_headers = NULL, request_removed_headers = NULL, request_modified_headers = NULL, response_headers = NULL
			WHERE request_headers IS NOT NULL OR request_removed_headers IS NOT NULL OR request_modified_headers IS NOT NULL OR response_headers IS NOT NULL`
		result, err = m.db.Exec(m.convertQuery(updateQuery))
	}
	if err != nil && isAnyMissingColumnErr(err) {
		updateQuery = `UPDATE request_debug_logs
			SET request_headers = NULL, request_removed_headers = NULL, response_headers = NULL
			WHERE request_headers IS NOT NULL OR request_removed_headers IS NOT NULL OR response_headers IS NOT NULL`
		deleteQuery = `DELETE FROM request_debug_logs
			WHERE request_headers IS NULL
			  AND request_removed_headers IS NULL
			  AND response_headers IS NULL
			  AND (request_body IS NULL OR length(request_body) = 0)
			  AND (response_body IS NULL OR length(response_body) = 0)`
		result, err = m.db.Exec(m.convertQuery(updateQuery))
		if err != nil && isAnyMissingColumnErr(err) {
			updateQuery = `UPDATE request_debug_logs
				SET request_headers = NULL, response_headers = NULL
				WHERE request_headers IS NOT NULL OR response_headers IS NOT NULL`
			deleteQuery = `DELETE FROM request_debug_logs
				WHERE request_headers IS NULL
				  AND response_headers IS NULL
				  AND (request_body IS NULL OR length(request_body) = 0)
				  AND (response_body IS NULL OR length(response_body) = 0)`
			result, err = m.db.Exec(m.convertQuery(updateQuery))
		}
	}
	if err != nil {
		return 0, 0, fmt.Errorf("failed to purge debug log headers: %w", err)
	}
	headersCleared, _ = result.RowsAffected()

	rowResult, err := m.db.Exec(m.convertQuery(deleteQuery))
	if err != nil {
		return headersCleared, 0, fmt.Errorf("failed to delete empty debug log rows: %w", err)
	}
	rowsDeleted, _ = rowResult.RowsAffected()

	return headersCleared, rowsDeleted, nil
}

// PurgeAllDebugLogs removes all debug logs
func (m *Manager) PurgeAllDebugLogs() (int64, error) {
	m.mu.Lock()
	defer m.mu.Unlock()

	result, err := m.db.Exec(`DELETE FROM request_debug_logs`)
	if err != nil {
		return 0, fmt.Errorf("failed to purge all debug logs: %w", err)
	}

	return result.RowsAffected()
}

// GetDebugLogCount returns the number of debug log entries
func (m *Manager) GetDebugLogCount() (int64, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()

	var count int64
	err := m.db.QueryRow(`SELECT COUNT(*) FROM request_debug_logs`).Scan(&count)
	if err != nil {
		return 0, err
	}
	return count, nil
}

// StartDebugLogCleanup starts a background goroutine to periodically clean up expired debug logs (legacy single-tier)
func (m *Manager) StartDebugLogCleanup(getRetentionHours func() int) {
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()

		for range ticker.C {
			retentionHours := getRetentionHours()
			if retentionHours > 0 {
				deleted, err := m.PurgeExpiredDebugLogs(retentionHours)
				if err != nil {
					log.Printf("⚠️ Failed to purge expired debug logs: %v", err)
				} else if deleted > 0 {
					log.Printf("🧹 Purged %d expired debug logs (retention: %d hours)", deleted, retentionHours)
				}
			}
		}
	}()
}

// StartDebugLogCleanupTwoTier starts a background goroutine with two-tier retention
func (m *Manager) StartDebugLogCleanupTwoTier(getFullRetentionHours, getHeaderRetentionHours func() int) {
	go func() {
		ticker := time.NewTicker(1 * time.Hour)
		defer ticker.Stop()

		for range ticker.C {
			fullHours := getFullRetentionHours()
			headerHours := getHeaderRetentionHours()
			if fullHours > 0 && headerHours >= 0 {
				bodiesDeleted, rowsDeleted, err := m.PurgeExpiredDebugLogsTwoTier(fullHours, headerHours)
				if err != nil {
					log.Printf("⚠️ Failed to purge expired debug logs: %v", err)
				} else if bodiesDeleted > 0 || rowsDeleted > 0 {
					log.Printf("🧹 Purged debug logs: %d bodies (full retention: %dh), %d rows (header retention: %dh)", bodiesDeleted, fullHours, rowsDeleted, headerHours)
				}
			}
		}
	}()
}

// CreateDebugLogEntry is a helper to create a DebugLogEntry from HTTP request/response
func CreateDebugLogEntry(
	requestID string,
	req *http.Request,
	reqBody []byte,
	respStatus int,
	respHeaders http.Header,
	respBody []byte,
	maxBodySize int,
) *DebugLogEntry {
	entry := &DebugLogEntry{
		RequestID:        requestID,
		RequestMethod:    req.Method,
		RequestPath:      req.URL.Path,
		RequestHeaders:   HttpHeadersToMap(req.Header),
		RequestBodySize:  len(reqBody),
		ResponseStatus:   respStatus,
		ResponseHeaders:  HttpHeadersToMap(respHeaders),
		ResponseBodySize: len(respBody),
	}

	if maxBodySize < 0 {
		return entry
	}

	// Truncate bodies if needed
	if maxBodySize > 0 {
		entry.RequestBody = string(truncateBody(reqBody, maxBodySize))
		entry.ResponseBody = string(truncateBody(respBody, maxBodySize))
	} else {
		entry.RequestBody = string(reqBody)
		entry.ResponseBody = string(respBody)
	}

	return entry
}
