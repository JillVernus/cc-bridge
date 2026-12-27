package requestlog

import (
	"fmt"
	"slices"
	"time"

	"github.com/JillVernus/cc-bridge/internal/degradecheck"
)

const (
	// healthySessionStreak is how many checks in a row an upstream session must have passed, up to
	// its latest one, to be offered to other requests. New sessions share an account that passes
	// about 4 checks in 10, so a short streak says nothing.
	healthySessionStreak = 5
	healthySessionWindow = 24 * time.Hour
	// busySessionWindow decides which sessions count as using an upstream session now.
	busySessionWindow  = 10 * time.Minute
	healthySessionScan = 2000
)

// DegradeResult is what model degrade detection learned from one response. Empty fields keep the
// stored value.
type DegradeResult struct {
	Label   string
	Account string
	// Session is the upstream session the request was sent in.
	Session string
}

// SetDegradeCheck stores the result of model degrade detection. It is kept apart from Update, which
// writes the outcome of the request itself and leaves these columns alone.
func (m *Manager) SetDegradeCheck(id string, result DegradeResult) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	_, err := m.db.Exec(m.convertQuery(`UPDATE request_logs
		SET degrade_check = ?, upstream_account = COALESCE(NULLIF(?, ''), upstream_account),
			upstream_session = COALESCE(NULLIF(?, ''), upstream_session)
		WHERE id = ?`), result.Label, result.Account, result.Session, id)
	if err != nil {
		return fmt.Errorf("store degrade check of request %s: %w", id, err)
	}
	return nil
}

// LastPassedSession returns the upstream session in which a client session last passed the check on
// an upstream, or "". Staying there keeps the prompt cache.
func (m *Manager) LastPassedSession(upstreamName, model, sessionID string) (string, error) {
	if sessionID == "" {
		return "", nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows, err := m.db.Query(m.convertQuery(`SELECT upstream_session FROM request_logs
		WHERE session_id = ? AND provider_name = ? AND model = ? AND degrade_check = 'pass' AND upstream_session <> ''
		ORDER BY initial_time DESC LIMIT 1`), sessionID, upstreamName, model)
	if err != nil {
		return "", fmt.Errorf("find upstream session of %s: %w", sessionID, err)
	}
	defer rows.Close()
	var session string
	if rows.Next() {
		if err := rows.Scan(&session); err != nil {
			return "", fmt.Errorf("find upstream session of %s: %w", sessionID, err)
		}
	}
	return session, rows.Err()
}

// HealthySession returns an upstream session that keeps passing the check for a model, or "" when
// none is known. It prefers the one fewest client sessions are using, then the longest streak.
func (m *Manager) HealthySession(upstreamName, model string, exclude []string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	now := time.Now()
	rows, err := m.db.Query(m.convertQuery(`SELECT upstream_session, degrade_check, COALESCE(session_id, ''), initial_time FROM request_logs
		WHERE initial_time >= ? AND provider_name = ? AND model = ? AND upstream_session <> ''
			AND (degrade_check = 'pass' OR degrade_check = 'none' OR degrade_check LIKE 'wrong:%')
		ORDER BY initial_time DESC LIMIT ?`), now.Add(-healthySessionWindow), upstreamName, model, healthySessionScan)
	if err != nil {
		return "", fmt.Errorf("find healthy upstream session: %w", err)
	}
	defer rows.Close()

	type candidate struct {
		streak int // passes up to the latest check
		ended  bool
		users  map[string]bool
	}
	candidates := make(map[string]*candidate)
	var order []string // latest use first
	for rows.Next() {
		var session, result, user string
		var at time.Time
		if err := rows.Scan(&session, &result, &user, &at); err != nil {
			return "", fmt.Errorf("find healthy upstream session: %w", err)
		}
		c := candidates[session]
		if c == nil {
			c = &candidate{users: make(map[string]bool)}
			candidates[session] = c
			order = append(order, session)
		}
		if result == "pass" {
			if !c.ended {
				c.streak++
			}
		} else {
			c.ended = true
		}
		if user != "" && now.Sub(at) < busySessionWindow {
			c.users[user] = true
		}
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("find healthy upstream session: %w", err)
	}

	best := ""
	for _, session := range order {
		c := candidates[session]
		if c.streak < healthySessionStreak || slices.Contains(exclude, session) {
			continue
		}
		if best == "" || len(c.users) < len(candidates[best].users) ||
			len(c.users) == len(candidates[best].users) && c.streak > candidates[best].streak {
			best = session
		}
	}
	return best, nil
}

// SearchSeed returns the upstream session whose ID is most likely to open other accounts when paired
// with a new cache key, or "" when none is known. An upstream may keep new sessions on one shared
// account and move only some IDs on to its pool, so this is the latest session on the account that
// the fewest IDs have been on, if possible not the one that just failed.
func (m *Manager) SearchSeed(upstreamName, failedAccount string) (string, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows, err := m.db.Query(m.convertQuery(`SELECT upstream_session, upstream_account FROM request_logs
		WHERE initial_time >= ? AND provider_name = ? AND upstream_session <> '' AND upstream_account <> ''
		ORDER BY initial_time DESC LIMIT ?`), time.Now().Add(-healthySessionWindow), upstreamName, healthySessionScan)
	if err != nil {
		return "", fmt.Errorf("find search seed: %w", err)
	}
	defer rows.Close()

	type use struct{ session, account string }
	var latest []use // of each ID, latest first
	seen := make(map[string]bool)
	idsOn := make(map[string]map[string]bool)
	for rows.Next() {
		var u use
		if err := rows.Scan(&u.session, &u.account); err != nil {
			return "", fmt.Errorf("find search seed: %w", err)
		}
		id := degradecheck.ParseSession(u.session).ID
		if idsOn[u.account] == nil {
			idsOn[u.account] = make(map[string]bool)
		}
		idsOn[u.account][id] = true
		if !seen[id] {
			seen[id] = true
			latest = append(latest, u)
		}
	}
	if err := rows.Err(); err != nil {
		return "", fmt.Errorf("find search seed: %w", err)
	}
	if len(latest) == 0 {
		return "", nil
	}
	rank := func(u use) int {
		if u.account == failedAccount {
			return 2*len(idsOn[u.account]) + 1
		}
		return 2 * len(idsOn[u.account])
	}
	return slices.MinFunc(latest, func(a, b use) int { return rank(a) - rank(b) }).session, nil
}
