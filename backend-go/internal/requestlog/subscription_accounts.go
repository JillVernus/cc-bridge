package requestlog

import (
	"fmt"
	"log"
	"strings"
)

const subscriptionAliasCategory = "subscription_account_alias"
const subscriptionAliasPrefix = "subscription_account_alias:"
const subscriptionAliasImportKey = "forward_proxy_subscription_aliases_imported"

// SubscriptionAccountAliases returns provider-qualified identities, including intentionally blank labels.
func (m *Manager) SubscriptionAccountAliases() (map[string]string, error) {
	aliases := make(map[string]string)
	if m == nil {
		return aliases, nil
	}
	rows, err := m.db.Query(`SELECT key, value FROM settings WHERE category = '` + subscriptionAliasCategory + `'`)
	if err != nil {
		return nil, fmt.Errorf("load subscription labels: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var key, alias string
		if err := rows.Scan(&key, &alias); err != nil {
			return nil, err
		}
		aliases[strings.TrimPrefix(key, subscriptionAliasPrefix)] = alias
	}
	return aliases, rows.Err()
}

func (m *Manager) SetSubscriptionAccountAlias(provider, accountID, alias string) error {
	if (provider != "codex" && provider != "claude") || strings.TrimSpace(accountID) == "" || len(accountID) > 256 {
		return fmt.Errorf("invalid subscription account")
	}
	alias = strings.TrimSpace(alias)
	if runes := []rune(alias); len(runes) > 64 {
		alias = string(runes[:64])
	}
	_, err := m.db.Exec(m.convertQuery(`INSERT INTO settings (key, value, category, updated_at)
 VALUES (?, ?, '`+subscriptionAliasCategory+`', CURRENT_TIMESTAMP)
 ON CONFLICT(key) DO UPDATE SET value = excluded.value, category = excluded.category, updated_at = CURRENT_TIMESTAMP`),
		subscriptionAliasPrefix+provider+":"+strings.TrimSpace(accountID), alias)
	if err != nil {
		return fmt.Errorf("save subscription label: %w", err)
	}
	if err := m.BroadcastSubscriptionQuota(provider, []any{}); err != nil {
		log.Printf("Failed to broadcast subscription label: %v", err)
	}
	m.NotifySubscriptionQuota(provider)
	return nil
}

// ImportLegacySubscriptionAliases records completion even for an empty import, so cleared labels stay cleared.
func (m *Manager) ImportLegacySubscriptionAliases(aliases map[string]string) error {
	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	result, err := tx.Exec(m.convertQuery(`INSERT INTO settings (key, value, category) VALUES (?, 'true', 'forward_proxy') ON CONFLICT(key) DO NOTHING`), subscriptionAliasImportKey)
	if err != nil {
		return err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return err
	}
	if count > 0 {
		for id, alias := range aliases {
			_, err = tx.Exec(m.convertQuery(`INSERT INTO settings (key, value, category) VALUES (?, ?, '`+subscriptionAliasCategory+`') ON CONFLICT(key) DO NOTHING`), subscriptionAliasPrefix+"codex:"+id, alias)
			if err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}

// SetSubscriptionAccountKey enriches a pending Claude row when response headers identify its organization.
func (m *Manager) SetSubscriptionAccountKey(id, key string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.db.Exec(m.convertQuery(`UPDATE request_logs SET subscription_account_key = ? WHERE id = ? AND channel_uid = ?`), key, id, ForwardProxyChannelUID)
	if err != nil {
		return err
	}
	if m.broadcaster.HasClients() {
		record, err := m.getCompleteRecordForSSE(id)
		if err != nil {
			return err
		}
		m.broadcaster.Broadcast(NewLogUpdatedEvent(id, record))
	}
	m.notifyOtherInstances("updated", id)
	return nil
}

// ReplaceSubscriptionAccountAliases keeps legacy config-map updates atomic with config persistence.
func (m *Manager) ReplaceSubscriptionAccountAliases(changes map[string]map[string]string, persistConfig func() error) error {
	for provider := range changes {
		if provider != "codex" && provider != "claude" {
			return fmt.Errorf("invalid subscription provider")
		}
	}
	tx, err := m.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	for provider, aliases := range changes {
		if _, err = tx.Exec(m.convertQuery(`DELETE FROM settings WHERE category = ? AND key LIKE ?`), subscriptionAliasCategory, subscriptionAliasPrefix+provider+":%"); err != nil {
			return err
		}
		for id, alias := range aliases {
			if _, err = tx.Exec(m.convertQuery(`INSERT INTO settings (key, value, category) VALUES (?, ?, ?)`), subscriptionAliasPrefix+provider+":"+id, alias, subscriptionAliasCategory); err != nil {
				return err
			}
		}
	}
	if persistConfig != nil {
		if err := persistConfig(); err != nil {
			return err
		}
	}
	if err = tx.Commit(); err != nil {
		return err
	}
	for provider := range changes {
		if err := m.BroadcastSubscriptionQuota(provider, []any{}); err != nil {
			log.Printf("Failed to broadcast subscription labels: %v", err)
		}
		m.NotifySubscriptionQuota(provider)
	}
	return nil
}
