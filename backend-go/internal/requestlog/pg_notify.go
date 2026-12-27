package requestlog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"time"

	"github.com/lib/pq"
)

const (
	pgNotifyChannel = "request_log_events"
)

// NotificationPayload represents the data sent via PostgreSQL NOTIFY
type NotificationPayload struct {
	EventType string `json:"type"`   // "created", "updated" or "subscription:quota"
	LogID     string `json:"log_id"` // Request log ID or subscription settings key
	Timestamp int64  `json:"ts"`     // Unix timestamp
	Provider  string `json:"provider,omitempty"`
}

// startPGListener starts listening for PostgreSQL NOTIFY events
// This enables cross-instance SSE broadcasting
func (m *Manager) startPGListener(ctx context.Context) error {
	if !m.isPostgres() {
		return nil // Only for PostgreSQL
	}

	// Get connection string from the database
	// We need a dedicated connection for LISTEN
	connStr, err := m.getConnectionString()
	if err != nil {
		return err
	}

	listener := pq.NewListener(connStr, 10*time.Second, time.Minute, func(ev pq.ListenerEventType, err error) {
		if err != nil {
			log.Printf("⚠️ PostgreSQL listener error: %v", err)
		}
	})

	if err := listener.Listen(pgNotifyChannel); err != nil {
		return err
	}

	log.Printf("📡 PostgreSQL LISTEN started on channel: %s", pgNotifyChannel)

	// Start listening goroutine
	go func() {
		defer listener.Close()

		for {
			select {
			case <-ctx.Done():
				log.Printf("📡 PostgreSQL LISTEN stopped")
				return

			case notification := <-listener.Notify:
				if notification == nil {
					continue
				}

				// Parse notification payload
				var payload NotificationPayload
				if err := json.Unmarshal([]byte(notification.Extra), &payload); err != nil {
					log.Printf("⚠️ Failed to parse notification: %v", err)
					continue
				}

				// Handle the notification
				m.handleNotification(&payload)

			case <-time.After(90 * time.Second):
				// Send periodic ping to keep connection alive
				if err := listener.Ping(); err != nil {
					log.Printf("⚠️ PostgreSQL listener ping failed: %v", err)
				}
			}
		}
	}()

	return nil
}

// handleNotification processes a notification from another instance
func (m *Manager) handleNotification(payload *NotificationPayload) {
	// Skip if no SSE clients connected (save resources)
	if m.broadcaster == nil || !m.broadcaster.HasClients() {
		return
	}

	// Small delay to ensure the transaction is fully committed and visible
	// This handles PostgreSQL's transaction isolation
	time.Sleep(10 * time.Millisecond)

	// Hydrate the persisted snapshot and broadcast to local SSE clients.
	switch payload.EventType {
	case EventSubscriptionQuota:
		if err := m.broadcastPersistedSubscriptionQuota(payload); err != nil {
			log.Printf("⚠️ Failed to broadcast subscription quota: %v", err)
		}
	case "created":
		// Fetch partial record for log:created event
		if record, err := m.getPartialRecordForSSE(payload.LogID); err == nil {
			m.broadcaster.Broadcast(NewLogCreatedEvent(record))
		} else {
			log.Printf("⚠️ Failed to fetch partial record for SSE: %v", err)
		}

	case "updated":
		// Fetch complete record for log:updated event
		if record, err := m.getCompleteRecordForSSE(payload.LogID); err == nil {
			m.broadcaster.Broadcast(NewLogUpdatedEvent(payload.LogID, record))
		} else {
			// Fallback to partial record so status transitions (pending -> completed/error)
			// are still delivered even if complete-row hydration fails.
			if partial, partialErr := m.getPartialRecordForSSE(payload.LogID); partialErr == nil {
				m.broadcaster.Broadcast(NewLogUpdatedEvent(payload.LogID, partial))
			} else {
				log.Printf("⚠️ Failed to fetch complete record for SSE: %v", err)
				log.Printf("⚠️ Failed to fetch partial fallback record for SSE: %v", partialErr)
			}
		}
	}
}

// notifyOtherInstances sends a NOTIFY to other instances via PostgreSQL
func (m *Manager) notifyOtherInstances(eventType string, logID string) {
	if !m.isPostgres() {
		return // Only for PostgreSQL
	}

	payload := NotificationPayload{
		EventType: eventType,
		LogID:     logID,
		Timestamp: time.Now().Unix(),
	}
	m.notifyPostgres(payload)
}

func (m *Manager) notifyPostgres(payload NotificationPayload) {
	if !m.isPostgres() {
		return
	}

	data, err := json.Marshal(payload)
	if err != nil {
		log.Printf("⚠️ Failed to marshal notification: %v", err)
		return
	}

	// Send NOTIFY synchronously to ensure it happens after the transaction commits
	// Use a short timeout to avoid blocking
	query := "SELECT pg_notify($1, $2)"
	if _, err := m.db.Exec(query, pgNotifyChannel, string(data)); err != nil {
		log.Printf("⚠️ Failed to send NOTIFY: %v", err)
	}
}

// getConnectionString returns the PostgreSQL connection string
func (m *Manager) getConnectionString() (string, error) {
	if m.connStr == "" {
		return "", fmt.Errorf("connection string not provided")
	}
	return m.connStr, nil
}

// Close stops the PostgreSQL listener (if running)
func (m *Manager) StopListener() {
	if m.listenerStop != nil {
		m.listenerStop()
	}
}

// getPartialRecordForSSE fetches minimal fields for log:created event
func (m *Manager) getPartialRecordForSSE(id string) (*RequestLog, error) {
	query := m.convertQuery(`
		SELECT r.id, r.status, r.provider, r.provider_name, r.model, r.response_model, r.service_tier, r.service_tier_overridden,
		       r.priced_by_target_model,
		       r.original_x_initiator, r.effective_x_initiator,
		       r.first_token_time, r.first_token_duration_ms, r.duration_ms, r.http_status, r.input_tokens, r.output_tokens,
		       r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
		       r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
		       r.api_key_id, r.error, r.upstream_error, r.failover_info, COALESCE(r.degrade_check, ''), COALESCE(r.upstream_account, ''), COALESCE(r.upstream_session, ''), r.complete_time,
		       r.channel_id, r.channel_uid, r.channel_name, COALESCE((` + subscriptionAccountGroupExpr + `), ''), r.endpoint, r.stream, r.transport,
		       r.client_id, r.session_id, r.reasoning_effort, r.initial_time,
		       CASE WHEN d.request_id IS NOT NULL OR r.has_archived_debug THEN 1 ELSE 0 END as has_debug_data,
		       COALESCE(r.has_archived_debug, FALSE) as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
		WHERE r.id = ?
	`)
	legacyArchivedQuery := m.convertQuery(`
		SELECT r.id, r.status, r.provider, r.provider_name, r.model, r.response_model,
		       r.first_token_time, r.first_token_duration_ms, r.duration_ms, r.http_status, r.input_tokens, r.output_tokens,
		       r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
		       r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
		       r.api_key_id, r.error, r.upstream_error, r.failover_info, r.complete_time,
		       r.channel_id, r.channel_uid, r.channel_name, r.endpoint, r.stream,
		       r.client_id, r.session_id, r.reasoning_effort, r.initial_time,
		       CASE WHEN d.request_id IS NOT NULL OR r.has_archived_debug THEN 1 ELSE 0 END as has_debug_data,
		       COALESCE(r.has_archived_debug, FALSE) as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
		WHERE r.id = ?
	`)
	legacyQuery := m.convertQuery(`
		SELECT r.id, r.status, r.provider, r.provider_name, r.model, r.response_model,
		       r.first_token_time, r.first_token_duration_ms, r.duration_ms, r.http_status, r.input_tokens, r.output_tokens,
		       r.cache_creation_input_tokens, r.cache_read_input_tokens, r.total_tokens,
		       r.price, r.input_cost, r.output_cost, r.cache_creation_cost, r.cache_read_cost,
		       r.api_key_id, r.error, r.upstream_error, r.failover_info, r.complete_time,
		       r.channel_id, r.channel_uid, r.channel_name, r.endpoint, r.stream,
		       r.client_id, r.session_id, r.reasoning_effort, r.initial_time,
		       CASE WHEN d.request_id IS NOT NULL THEN 1 ELSE 0 END as has_debug_data,
		       FALSE as has_archived_debug
		FROM request_logs r
		LEFT JOIN request_debug_logs d ON r.id = d.request_id
		WHERE r.id = ?
	`)

	var r RequestLog
	var hasDebugData int
	var hasArchivedDebug sql.NullBool
	var channelID, apiKeyID sql.NullInt64
	var serviceTierOverridden sql.NullBool
	var pricedByTargetModel sql.NullBool
	var completeTime, firstTokenTime sql.NullTime
	var providerName, model, responseModel, serviceTier, originalXInitiator, effectiveXInitiator sql.NullString
	var channelUID, channelName, endpoint, clientID, sessionID, reasoningEffort, transport sql.NullString
	var errorStr, upstreamErrorStr, failoverInfoStr sql.NullString

	err := m.db.QueryRow(query, id).Scan(
		&r.ID, &r.Status, &r.Type, &providerName, &model, &responseModel, &serviceTier, &serviceTierOverridden, &pricedByTargetModel, &originalXInitiator, &effectiveXInitiator,
		&firstTokenTime, &r.FirstTokenDurationMs, &r.DurationMs, &r.HTTPStatus, &r.InputTokens, &r.OutputTokens,
		&r.CacheCreationInputTokens, &r.CacheReadInputTokens, &r.TotalTokens,
		&r.Price, &r.InputCost, &r.OutputCost, &r.CacheCreationCost, &r.CacheReadCost,
		&apiKeyID, &errorStr, &upstreamErrorStr, &failoverInfoStr, &r.DegradeCheck, &r.UpstreamAccount, &r.UpstreamSession, &completeTime,
		&channelID, &channelUID, &channelName, &r.SubscriptionAccountKey, &endpoint, &r.Stream, &transport,
		&clientID, &sessionID, &reasoningEffort, &r.InitialTime,
		&hasDebugData, &hasArchivedDebug,
	)
	if err != nil && isAnyMissingColumnErr(err) {
		serviceTier = sql.NullString{}
		serviceTierOverridden = sql.NullBool{}
		scanLegacy := func(q string) error {
			return m.db.QueryRow(q, id).Scan(
				&r.ID, &r.Status, &r.Type, &providerName, &model, &responseModel,
				&firstTokenTime, &r.FirstTokenDurationMs, &r.DurationMs, &r.HTTPStatus, &r.InputTokens, &r.OutputTokens,
				&r.CacheCreationInputTokens, &r.CacheReadInputTokens, &r.TotalTokens,
				&r.Price, &r.InputCost, &r.OutputCost, &r.CacheCreationCost, &r.CacheReadCost,
				&apiKeyID, &errorStr, &upstreamErrorStr, &failoverInfoStr, &completeTime,
				&channelID, &channelUID, &channelName, &endpoint, &r.Stream,
				&clientID, &sessionID, &reasoningEffort, &r.InitialTime,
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

	if providerName.Valid {
		r.ProviderName = providerName.String
	} else {
		r.ProviderName = r.Type
	}
	if model.Valid {
		r.Model = model.String
	}
	if responseModel.Valid {
		r.ResponseModel = responseModel.String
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
	if firstTokenTime.Valid {
		parsedFirstTokenTime := firstTokenTime.Time
		r.FirstTokenTime = &parsedFirstTokenTime
	}
	if completeTime.Valid {
		r.CompleteTime = completeTime.Time
	}
	if apiKeyID.Valid {
		value := apiKeyID.Int64
		r.APIKeyID = &value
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
	}
	if transport.Valid {
		r.Transport = transport.String
	}
	if clientID.Valid {
		r.ClientID = clientID.String
	}
	if sessionID.Valid {
		r.SessionID = sessionID.String
	}
	if reasoningEffort.Valid {
		r.ReasoningEffort = reasoningEffort.String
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
