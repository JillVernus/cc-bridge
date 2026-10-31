package requestlog

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"strings"
	"time"
)

const subscriptionQuotaSnapshotQuery = `SELECT value FROM settings WHERE key = ? AND category = 'forward_proxy'`

const subscriptionQuotaHiddenQuery = `SELECT key, value FROM settings WHERE category = 'subscription_quota_hidden'`
const subscriptionQuotaHideQuery = `INSERT INTO settings (key, value, category, updated_at)
	VALUES (?, ?, 'subscription_quota_hidden', CURRENT_TIMESTAMP)
	ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
	WHERE settings.value < excluded.value`
const subscriptionQuotaHiddenPrefix = "subscription_quota_hidden:"

type SubscriptionQuotaPayload struct {
	Provider       string            `json:"provider"`
	Accounts       json.RawMessage   `json:"accounts"`
	HiddenAccounts map[string]string `json:"hiddenAccounts,omitempty"`
	Aliases        map[string]string `json:"aliases"`
}

// Hidden cutoffs live separately so another instance's quota snapshot cannot undo a hide.
func (m *Manager) SubscriptionQuotaHiddenAccounts() (map[string]string, error) {
	hidden := make(map[string]string)
	if m == nil {
		return hidden, nil
	}
	rows, err := m.db.Query(subscriptionQuotaHiddenQuery)
	if err != nil {
		return nil, fmt.Errorf("read hidden subscription accounts: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, value string
		if err := rows.Scan(&key, &value); err != nil {
			return nil, err
		}
		hidden[strings.TrimPrefix(key, subscriptionQuotaHiddenPrefix)] = value
	}
	return hidden, rows.Err()
}

func (m *Manager) HideSubscriptionQuotaAccount(provider, accountID string) (string, error) {
	if m == nil {
		return "", fmt.Errorf("request log manager unavailable")
	}
	if (provider != "codex" && provider != "claude") || strings.TrimSpace(accountID) == "" || len(accountID) > 256 {
		return "", fmt.Errorf("invalid subscription account")
	}
	// Fixed-width UTC timestamps sort chronologically, even for concurrent hide requests.
	hiddenAt := time.Now().UTC().Format("2006-01-02T15:04:05.000000000Z")
	key := subscriptionQuotaHiddenPrefix + provider + ":" + accountID
	if _, err := m.db.Exec(m.convertQuery(subscriptionQuotaHideQuery), key, hiddenAt); err != nil {
		return "", fmt.Errorf("hide subscription account: %w", err)
	}
	if err := m.BroadcastSubscriptionQuota(provider, []any{}); err != nil {
		log.Printf("Failed to broadcast hidden subscription account: %v", err)
	}
	m.NotifySubscriptionQuota(provider)
	return hiddenAt, nil
}

// BroadcastSubscriptionQuota freezes the snapshot before handing it to asynchronous SSE readers.
func (m *Manager) BroadcastSubscriptionQuota(provider string, accounts interface{}) error {
	if !m.broadcaster.HasClients() {
		return nil
	}
	data, err := json.Marshal(accounts)
	if err != nil {
		return fmt.Errorf("encode subscription quota: %w", err)
	}
	hidden, err := m.SubscriptionQuotaHiddenAccounts()
	if err != nil {
		// Quota observations still reach clients during a settings-store outage.
		log.Printf("Failed to load hidden subscription accounts for broadcast: %v", err)
	}
	aliases, err := m.SubscriptionAccountAliases()
	if err != nil {
		log.Printf("Failed to load subscription labels for broadcast: %v", err)
	}
	m.broadcaster.Broadcast(&LogEvent{
		Type:      EventSubscriptionQuota,
		Data:      SubscriptionQuotaPayload{Provider: provider, Accounts: data, HiddenAccounts: hidden, Aliases: aliases},
		Timestamp: time.Now(),
	})
	return nil
}

// NotifySubscriptionQuota sends only the persisted row's identity, not its potentially large snapshot.
func (m *Manager) NotifySubscriptionQuota(provider string) {
	m.notifyPostgres(NotificationPayload{
		EventType: EventSubscriptionQuota,
		LogID:     "forward_proxy_" + provider + "_quota",
		Provider:  provider,
		Timestamp: time.Now().Unix(),
	})
}

func (m *Manager) broadcastPersistedSubscriptionQuota(payload *NotificationPayload) error {
	if (payload.Provider != "codex" && payload.Provider != "claude") ||
		payload.LogID != "forward_proxy_"+payload.Provider+"_quota" {
		return fmt.Errorf("invalid subscription quota notification")
	}
	var raw string
	if err := m.db.QueryRow(m.convertQuery(subscriptionQuotaSnapshotQuery), payload.LogID).Scan(&raw); err == sql.ErrNoRows {
		return m.BroadcastSubscriptionQuota(payload.Provider, []any{})
	} else if err != nil {
		return fmt.Errorf("read subscription quota: %w", err)
	}
	var entries map[string]json.RawMessage
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return fmt.Errorf("decode subscription quota: %w", err)
	}
	accounts := make([]json.RawMessage, 0, len(entries))
	for _, entry := range entries {
		accounts = append(accounts, entry)
	}
	return m.BroadcastSubscriptionQuota(payload.Provider, accounts)
}
