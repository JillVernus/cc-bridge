package forwardproxy

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"log"
	"maps"
	"net/http"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/quota"
)

// codexRateLimitsEventType is the Responses WebSocket event carrying subscription limits.
//
// The two transports report the same numbers differently: the HTTP path sends X-Codex-*
// response headers, the WebSocket sends this frame, and the 101 handshake sends neither. So on
// a WebSocket — which is what Codex uses once responses_websockets_v2 is on — this frame is the
// only source that costs nothing.
const codexRateLimitsEventType = "codex.rate_limits"

// Where a snapshot came from, surfaced so the UI can distinguish a live observation from a
// manual refresh.
const (
	codexQuotaSourceWebSocket = "websocket"
	codexQuotaSourceHeaders   = "headers"
)

// codexQuotaSettingsKey is the settings row holding every account's snapshot, in the same
// category as forward_proxy_state.
const codexQuotaSettingsKey = "forward_proxy_codex_quota"

// maxCodexAccountAliasLength bounds an operator-supplied account label. Long enough for
// "Company (billing) — EU", short enough that it cannot bloat the config file.
const maxCodexAccountAliasLength = 64

// maxInterceptedCodexQuotaAccounts bounds the snapshot set. The account ID can come from a
// client-supplied Chatgpt-Account-Id header, so without a cap a client that varies it would
// grow this settings row without limit. A real setup switches between a handful of accounts.
const maxInterceptedCodexQuotaAccounts = 16

// InterceptedCodexQuota is one ChatGPT account's last known subscription usage, as observed on
// traffic the forward proxy relayed.
//
// Deliberately kept in the forward proxy's own store rather than quota.Manager: that manager is
// keyed by channel index and forward-proxied accounts are not channels. Passing channelID 0
// would let getOrCreateStatusForChannel (quota.go:493) adopt an existing status whose stable ID
// is empty — hijacking a real channel's quota row. The CodexQuotaInfo type and its parser are
// still reused; only the keying is ours.
type InterceptedCodexQuota struct {
	AccountID       string `json:"accountId"`
	MaskedAccountID string `json:"maskedAccountId"`
	// Alias is resolved from config when the snapshot is read, never stored with it, so
	// renaming an account takes effect immediately instead of at the next observation.
	Alias string `json:"alias,omitempty"`
	// MaskedEmail and Name come from the intercepted token's profile claim. The email is
	// already masked when it is read; the full address is never stored.
	MaskedEmail string                `json:"maskedEmail,omitempty"`
	Name        string                `json:"name,omitempty"`
	PlanType    string                `json:"planType,omitempty"`
	UserID      string                `json:"userId,omitempty"`
	Domain      string                `json:"domain,omitempty"`
	Source      string                `json:"source,omitempty"`
	Quota       *quota.CodexQuotaInfo `json:"quota,omitempty"`
	UpdatedAt   time.Time             `json:"updatedAt"`
}

// observeCodexRateLimitsFrame records the limits carried by one codex.rate_limits frame.
//
// The frame's body is the same shape ParseCodexUsagePayload already reads for the usage
// endpoint, so parsing is shared rather than reimplemented.
func (s *Server) observeCodexRateLimitsFrame(account interceptedCodexAccount, hostOnly string, payload []byte) {
	if s == nil || account.AccountID == "" {
		return
	}

	info, err := quota.ParseCodexUsagePayload(payload)
	if err != nil {
		log.Printf("[fwd-proxy] failed to parse %s frame for %s: %v", codexRateLimitsEventType, hostOnly, err)
		return
	}
	s.recordInterceptedCodexQuota(account, hostOnly, codexQuotaSourceWebSocket, info)
}

// observeCodexQuotaHeaders records the limits carried by an intercepted HTTP response.
//
// The HTTP transport reports usage in X-Codex-* response headers rather than in the body, so
// this is called as soon as the response head is available: an SSE stream can stay open for
// minutes, and waiting for it to end would hold back numbers that already arrived.
func (s *Server) observeCodexQuotaHeaders(requestHeader http.Header, responseHeader http.Header, hostOnly string) {
	if s == nil {
		return
	}

	info := quota.ParseCodexQuotaHeaders(responseHeader)
	if info == nil {
		return
	}
	account, ok := codexAccountFromRequestHeaders(requestHeader)
	if !ok {
		return
	}
	s.recordInterceptedCodexQuota(account, hostOnly, codexQuotaSourceHeaders, info)
}

// recordInterceptedCodexQuota stores one account's snapshot and persists the set.
//
// An unresolved account is dropped rather than recorded under a shared key: two accounts do
// run through this proxy at once, and merging their windows would report numbers that belong
// to neither.
func (s *Server) recordInterceptedCodexQuota(account interceptedCodexAccount, hostOnly string, source string, info *quota.CodexQuotaInfo) {
	if s == nil || info == nil || account.AccountID == "" {
		return
	}
	if info.UpdatedAt.IsZero() {
		info.UpdatedAt = time.Now()
	}

	entry := InterceptedCodexQuota{
		AccountID:       account.AccountID,
		MaskedAccountID: maskCodexAccountID(account.AccountID),
		// The frame reports the plan too; prefer it, since the token's copy can predate a
		// plan change while the frame is always current.
		PlanType:    firstNonEmptyString(strings.TrimSpace(info.PlanType), account.PlanType),
		UserID:      account.UserID,
		MaskedEmail: account.Email,
		Name:        account.Name,
		Domain:      strings.TrimSpace(hostOnly),
		Source:      source,
		Quota:       info,
		UpdatedAt:   info.UpdatedAt,
	}

	s.codexQuotaMu.Lock()
	if s.codexQuota == nil {
		s.codexQuota = make(map[string]InterceptedCodexQuota)
	}
	// Merge rather than replace: each source is partial in its own way, and a WS frame arriving
	// after a usage-endpoint read would otherwise wipe the banked resets only that endpoint
	// reports. Keep the identity fields that the newer observation actually knows.
	if previous, ok := s.codexQuota[account.AccountID]; ok {
		entry.Quota = quota.MergeCodexQuotaSnapshots(previous.Quota, entry.Quota)
		entry.PlanType = firstNonEmptyString(entry.PlanType, previous.PlanType)
		entry.MaskedEmail = firstNonEmptyString(entry.MaskedEmail, previous.MaskedEmail)
		entry.Name = firstNonEmptyString(entry.Name, previous.Name)
		entry.UserID = firstNonEmptyString(entry.UserID, previous.UserID)
		entry.Domain = firstNonEmptyString(entry.Domain, previous.Domain)
	}
	s.codexQuota[account.AccountID] = entry
	pruneInterceptedCodexQuotas(s.codexQuota)
	snapshot := cloneInterceptedCodexQuotas(s.codexQuota)
	s.codexQuotaMu.Unlock()

	// Best effort: a persistence failure must not disturb proxied traffic.
	if err := s.saveInterceptedCodexQuotas(snapshot); err != nil {
		log.Printf("[fwd-proxy] failed to persist Codex quota for %s: %v", entry.MaskedAccountID, err)
	}
}

// InterceptedCodexQuotas returns every account's snapshot, newest first, with the operator's
// alias filled in.
func (s *Server) InterceptedCodexQuotas() []InterceptedCodexQuota {
	if s == nil {
		return nil
	}

	aliases := s.codexAccountAliasMap()

	s.codexQuotaMu.RLock()
	defer s.codexQuotaMu.RUnlock()

	entries := make([]InterceptedCodexQuota, 0, len(s.codexQuota))
	for accountID, entry := range s.codexQuota {
		entry.Alias = aliases[accountID]
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].UpdatedAt.Equal(entries[j].UpdatedAt) {
			return entries[i].AccountID < entries[j].AccountID
		}
		return entries[i].UpdatedAt.After(entries[j].UpdatedAt)
	})
	return entries
}

// pruneInterceptedCodexQuotas drops the least recently observed accounts until the set fits the
// cap. Recency is the right thing to evict on: the oldest snapshot is also the one whose
// numbers are most likely already stale.
func pruneInterceptedCodexQuotas(entries map[string]InterceptedCodexQuota) {
	for len(entries) > maxInterceptedCodexQuotaAccounts {
		oldestID := ""
		var oldest time.Time
		for accountID, entry := range entries {
			if oldestID == "" || entry.UpdatedAt.Before(oldest) {
				oldestID, oldest = accountID, entry.UpdatedAt
			}
		}
		delete(entries, oldestID)
	}
}

// codexAccountAliasMap snapshots the configured labels under the config lock, so the quota
// lock is never held while waiting on it.
func (s *Server) codexAccountAliasMap() map[string]string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return cloneAliasMap(s.codexAccountAliases)
}

func cloneInterceptedCodexQuotas(entries map[string]InterceptedCodexQuota) map[string]InterceptedCodexQuota {
	cloned := make(map[string]InterceptedCodexQuota, len(entries))
	maps.Copy(cloned, entries)
	return cloned
}

// loadInterceptedCodexQuotas restores the persisted snapshots. Returns os.ErrNotExist when
// nothing has been stored yet, matching loadState's contract.
func (s *Server) loadInterceptedCodexQuotas() error {
	if s == nil {
		return nil
	}
	if s.requestLogManager == nil {
		return fmt.Errorf("requestLogManager not initialized")
	}

	var raw string
	err := s.requestLogManager.GetDB().QueryRow(
		`SELECT value FROM settings WHERE key = '` + codexQuotaSettingsKey + `' AND category = 'forward_proxy'`,
	).Scan(&raw)
	if err == sql.ErrNoRows {
		return os.ErrNotExist
	}
	if err != nil {
		return err
	}

	var entries map[string]InterceptedCodexQuota
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return err
	}

	s.codexQuotaMu.Lock()
	s.codexQuota = make(map[string]InterceptedCodexQuota, len(entries))
	for accountID, entry := range entries {
		if strings.TrimSpace(accountID) == "" {
			continue
		}
		s.codexQuota[accountID] = entry
	}
	// A row written before the cap existed, or by a newer build, is trimmed on the way in.
	pruneInterceptedCodexQuotas(s.codexQuota)
	s.codexQuotaMu.Unlock()
	return nil
}

func (s *Server) saveInterceptedCodexQuotas(entries map[string]InterceptedCodexQuota) error {
	if s == nil {
		return nil
	}
	if s.requestLogManager == nil {
		return fmt.Errorf("requestLogManager not initialized")
	}

	data, err := json.Marshal(entries)
	if err != nil {
		return err
	}

	// Same statement shape as saveState in server.go, including its SQLite-only
	// ON CONFLICT syntax.
	_, err = s.requestLogManager.GetDB().Exec(`
		INSERT INTO settings (key, value, category, updated_at)
		VALUES ('`+codexQuotaSettingsKey+`', ?, 'forward_proxy', CURRENT_TIMESTAMP)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value, updated_at = CURRENT_TIMESTAMP
	`, string(data))
	return err
}

// maskCodexAccountID shortens an account ID for display, matching the format the OAuth status
// view already uses (internal/auth/codex/jwt.go) so the two read alike.
func maskCodexAccountID(accountID string) string {
	accountID = strings.TrimSpace(accountID)
	if len(accountID) <= 12 {
		return accountID
	}
	return accountID[:8] + "..." + accountID[len(accountID)-4:]
}
