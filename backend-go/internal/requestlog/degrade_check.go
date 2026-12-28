package requestlog

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/JillVernus/cc-bridge/internal/degradecheck"
)

// Values of request_logs.degrade_check. Older rows also hold "wrong:<answer>", "none" and "skipped".
const (
	DegradePass         = "pass"         // a check passed
	DegradeFail         = "fail"         // a check failed
	DegradeInconclusive = "inconclusive" // a check got no answer
	DegradeRouted       = "routed"       // a client request sent in a checked session
	DegradeBlocked      = "blocked"      // a client request stopped because no session passed

	// DegradeCheckClient is the client ID of checks. Normal users do not see requests with it.
	DegradeCheckClient = "cc-bridge"

	// DegradeSearchFor starts the purpose of search requests that do not show whether a session is good
	// enough to use.
	DegradeSearchFor = "session search for "

	// DegradeStopMessage is the error of a request that was stopped. It is the only error text that
	// normal users see in full: it is written here and says nothing about the upstream.
	DegradeStopMessage = "model degrade detected, request abort"
)

const (
	searchSeedWindow = 24 * time.Hour
	searchSeedScan   = 2000
	// sharedAccountIDs is how many other IDs must have settled on an account to call it shared.
	sharedAccountIDs = 2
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

// LastRoutedSession returns the upstream session that requests of a client session were last sent in,
// or "". Staying there keeps the prompt cache.
func (m *Manager) LastRoutedSession(upstreamName, model, sessionID string) (string, error) {
	if sessionID == "" {
		return "", nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	var session string
	err := m.db.QueryRow(m.convertQuery(`SELECT upstream_session FROM request_logs
		WHERE session_id = ? AND provider_name = ? AND model = ? AND degrade_check = ? AND upstream_session <> ''
		ORDER BY initial_time DESC LIMIT 1`), sessionID, upstreamName, model, DegradeRouted).Scan(&session)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", fmt.Errorf("find upstream session of %s: %w", sessionID, err)
	}
	return session, nil
}

// CheckedSession is an upstream session that passed its latest check.
type CheckedSession struct {
	Session   string
	Account   string
	CheckedAt time.Time
}

// CheckedSessions returns the upstream sessions whose latest check since a time passed, latest first.
// It leaves out accounts that failed any check since then, because they are good only now and then.
func (m *Manager) CheckedSessions(upstreamName, model string, since time.Time) ([]CheckedSession, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows, err := m.db.Query(m.convertQuery(`SELECT upstream_session, COALESCE(upstream_account, ''), degrade_check, initial_time, COALESCE(failover_info, '') FROM request_logs
		WHERE initial_time >= ? AND client_id = ? AND provider_name = ? AND upstream_session <> '' AND degrade_check IN (?, ?)
			AND (model = ? AND COALESCE(failover_info, '') NOT LIKE ? OR failover_info = ?)
		ORDER BY initial_time DESC`), since, DegradeCheckClient, upstreamName, DegradePass, DegradeFail, model, DegradeSearchFor+"%", DegradeSearchFor+model)
	if err != nil {
		return nil, fmt.Errorf("find checked upstream sessions: %w", err)
	}
	defer rows.Close()
	var sessions []CheckedSession
	seen, failed := make(map[string]bool), make(map[string]bool)
	for rows.Next() {
		var s CheckedSession
		var label, purpose string
		if err := rows.Scan(&s.Session, &s.Account, &label, &s.CheckedAt, &purpose); err != nil {
			return nil, fmt.Errorf("find checked upstream sessions: %w", err)
		}
		// The first probe of a search is not enough to use a session, but its failure counts.
		if purpose != DegradeSearchFor+model {
			if !seen[s.Session] && label == DegradePass {
				sessions = append(sessions, s)
			}
			seen[s.Session] = true
		}
		if label == DegradeFail && s.Account != "" {
			failed[s.Account] = true
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find checked upstream sessions: %w", err)
	}
	return slices.DeleteFunc(sessions, func(s CheckedSession) bool { return failed[s.Account] }), nil
}

// SearchSeed is an upstream session whose ID can open other accounts when paired with a new cache key.
type SearchSeed struct {
	Session  string // the latest one with this ID
	Account  string // where that was
	Model    string // as the client named it
	LastUsed time.Time
	Accounts int // how many accounts the ID has been on
}

// SearchSeeds returns the known seeds of an upstream, best first. An upstream may keep new sessions
// on one shared account and move only some IDs on to its pool. An account is taken for the shared one
// when several other IDs have been there and nowhere else; an ID now on it is no seed. IDs seen on
// more accounts come first, then those used later.
func (m *Manager) SearchSeeds(upstreamName string) ([]SearchSeed, error) {
	m.mu.RLock()
	defer m.mu.RUnlock()
	rows, err := m.db.Query(m.convertQuery(`SELECT upstream_session, upstream_account, model, initial_time FROM request_logs
		WHERE initial_time >= ? AND provider_name = ? AND upstream_session <> '' AND upstream_account <> ''
		ORDER BY initial_time DESC LIMIT ?`), time.Now().Add(-searchSeedWindow), upstreamName, searchSeedScan)
	if err != nil {
		return nil, fmt.Errorf("find search seeds: %w", err)
	}
	defer rows.Close()

	type use struct {
		SearchSeed
		accounts map[string]bool
		others   int // IDs that have only been on that account
	}
	byID := make(map[string]*use)
	var uses []*use // latest first
	for rows.Next() {
		var seed SearchSeed
		if err := rows.Scan(&seed.Session, &seed.Account, &seed.Model, &seed.LastUsed); err != nil {
			return nil, fmt.Errorf("find search seeds: %w", err)
		}
		id := degradecheck.ParseSession(seed.Session).ID
		u := byID[id]
		if u == nil {
			u = &use{SearchSeed: seed, accounts: make(map[string]bool)}
			byID[id] = u
			uses = append(uses, u)
		}
		u.accounts[seed.Account] = true
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("find search seeds: %w", err)
	}

	settled := make(map[string]int) // IDs that have only been on this account
	for _, u := range uses {
		u.Accounts = len(u.accounts)
		if u.Accounts == 1 {
			settled[u.Account]++
		}
	}
	for _, u := range uses {
		u.others = settled[u.Account]
		if u.Accounts == 1 {
			u.others--
		}
	}
	uses = slices.DeleteFunc(uses, func(u *use) bool { return u.others >= sharedAccountIDs })
	slices.SortStableFunc(uses, func(a, b *use) int {
		return cmp.Or(cmp.Compare(a.others, b.others), cmp.Compare(b.Accounts, a.Accounts))
	})
	seeds := make([]SearchSeed, len(uses))
	for i, u := range uses {
		seeds[i] = u.SearchSeed
	}
	return seeds, nil
}
