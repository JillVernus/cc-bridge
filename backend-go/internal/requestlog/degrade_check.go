package requestlog

import "fmt"

// SetDegradeCheck stores the result of model degrade detection. It is kept apart from Update, which
// writes the outcome of the request itself and leaves these columns alone. An empty account keeps
// the stored one.
func (m *Manager) SetDegradeCheck(id, result, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.db.Exec(m.convertQuery(`UPDATE request_logs
		SET degrade_check = ?, upstream_account = COALESCE(NULLIF(?, ''), upstream_account)
		WHERE id = ?`), result, account, id)
	if err != nil {
		return fmt.Errorf("store degrade check of request %s: %w", id, err)
	}
	return nil
}
