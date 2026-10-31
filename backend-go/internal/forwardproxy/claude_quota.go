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

// claudeQuotaSettingsKey is the settings row holding every organization's snapshot, alongside the
// Codex one rather than merged into it: the two are keyed by different identifiers and arrive from
// different headers, and one map would have to carry a discriminator to say which.
const claudeQuotaSettingsKey = "forward_proxy_claude_quota"

// maxInterceptedClaudeQuotaAccounts bounds the snapshot set, as the Codex store does. The
// organization ID is reported by Anthropic rather than supplied by the client, so this is a
// sanity bound rather than a defence against a client inventing keys.
const maxInterceptedClaudeQuotaAccounts = 8

// InterceptedClaudeQuota is one Anthropic organization's last known subscription usage, as
// observed on traffic the forward proxy relayed.
//
// There is no plan, name or email here, unlike the Codex side: Claude Code authenticates with an
// opaque `sk-ant-oat…` bearer rather than a JWT, so the organization and workspace the response
// names are the only identity available.
type InterceptedClaudeQuota struct {
	OrganizationID       string `json:"organizationId"`
	MaskedOrganizationID string `json:"maskedOrganizationId"`
	WorkspaceID          string `json:"workspaceId,omitempty"`
	Domain               string `json:"domain,omitempty"`

	Quota     *quota.SubscriptionWindows `json:"quota,omitempty"`
	UpdatedAt time.Time                  `json:"updatedAt"`
}

// observeAnthropicQuotaHeaders records the windows carried by an intercepted Claude response.
//
// Called as soon as the response head is available, for the same reason the Codex observer is: a
// streamed reply can stay open for minutes, and waiting for it to finish would hold back numbers
// that have already arrived.
func (s *Server) observeAnthropicQuotaHeaders(responseHeader http.Header, hostOnly string) {
	if s == nil || responseHeader == nil {
		return
	}

	info := quota.ParseAnthropicQuotaHeaders(responseHeader)
	if info == nil {
		return
	}

	// Without an organization the reading cannot be attributed, and attributing it to a shared
	// key would average two subscriptions into numbers belonging to neither.
	organizationID := strings.TrimSpace(responseHeader.Get("Anthropic-Organization-Id"))
	if organizationID == "" {
		return
	}

	if info.UpdatedAt.IsZero() {
		info.UpdatedAt = time.Now()
	}

	entry := InterceptedClaudeQuota{
		OrganizationID:       organizationID,
		MaskedOrganizationID: maskCodexAccountID(organizationID),
		WorkspaceID:          strings.TrimSpace(responseHeader.Get("Anthropic-Workspace-Id")),
		Domain:               strings.TrimSpace(hostOnly),
		Quota:                info,
		UpdatedAt:            info.UpdatedAt,
	}

	s.claudeQuotaMu.Lock()
	if s.claudeQuota == nil {
		s.claudeQuota = make(map[string]InterceptedClaudeQuota)
	}
	// Every reading comes from the same source and carries both windows, so the newest wins
	// outright. Only the identity fields fall back, since a response may name the organization
	// without naming the workspace.
	if previous, ok := s.claudeQuota[organizationID]; ok {
		entry.WorkspaceID = firstNonEmptyString(entry.WorkspaceID, previous.WorkspaceID)
		entry.Domain = firstNonEmptyString(entry.Domain, previous.Domain)
	}
	s.claudeQuota[organizationID] = entry
	pruneInterceptedClaudeQuotas(s.claudeQuota)
	snapshot := cloneInterceptedClaudeQuotas(s.claudeQuota)
	s.claudeQuotaMu.Unlock()

	if s.requestLogManager != nil {
		if err := s.requestLogManager.BroadcastSubscriptionQuota("claude", s.InterceptedClaudeQuotas()); err != nil {
			log.Printf("[fwd-proxy] failed to broadcast Claude quota: %v", err)
		}
	}

	// Best effort: a persistence failure must not disturb proxied traffic.
	if err := s.saveInterceptedClaudeQuotas(snapshot); err != nil {
		log.Printf("[fwd-proxy] failed to persist Claude quota for %s: %v", entry.MaskedOrganizationID, err)
	}
}

// InterceptedClaudeQuotas returns every organization's snapshot, newest first.
func (s *Server) InterceptedClaudeQuotas() []InterceptedClaudeQuota {
	if s == nil {
		return nil
	}

	s.claudeQuotaMu.RLock()
	defer s.claudeQuotaMu.RUnlock()

	entries := make([]InterceptedClaudeQuota, 0, len(s.claudeQuota))
	for _, entry := range s.claudeQuota {
		entries = append(entries, entry)
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].UpdatedAt.Equal(entries[j].UpdatedAt) {
			return entries[i].OrganizationID < entries[j].OrganizationID
		}
		return entries[i].UpdatedAt.After(entries[j].UpdatedAt)
	})
	return entries
}

// pruneInterceptedClaudeQuotas drops the least recently observed organizations until the set fits
// the cap — the oldest snapshot is also the one whose numbers are most likely already stale.
func pruneInterceptedClaudeQuotas(entries map[string]InterceptedClaudeQuota) {
	for len(entries) > maxInterceptedClaudeQuotaAccounts {
		oldestID := ""
		var oldest time.Time
		for organizationID, entry := range entries {
			if oldestID == "" || entry.UpdatedAt.Before(oldest) {
				oldestID, oldest = organizationID, entry.UpdatedAt
			}
		}
		delete(entries, oldestID)
	}
}

func cloneInterceptedClaudeQuotas(entries map[string]InterceptedClaudeQuota) map[string]InterceptedClaudeQuota {
	cloned := make(map[string]InterceptedClaudeQuota, len(entries))
	maps.Copy(cloned, entries)
	return cloned
}

// loadInterceptedClaudeQuotas restores the persisted snapshots. Returns os.ErrNotExist when
// nothing has been stored yet, matching loadState's contract.
func (s *Server) loadInterceptedClaudeQuotas() error {
	if s == nil {
		return nil
	}
	if s.requestLogManager == nil {
		return fmt.Errorf("requestLogManager not initialized")
	}

	var raw string
	err := s.requestLogManager.GetDB().QueryRow(
		loadSettingsRowQuery(s.requestLogManager.Dialect()), claudeQuotaSettingsKey,
	).Scan(&raw)
	if err == sql.ErrNoRows {
		return os.ErrNotExist
	}
	if err != nil {
		return err
	}

	var entries map[string]InterceptedClaudeQuota
	if err := json.Unmarshal([]byte(raw), &entries); err != nil {
		return err
	}

	s.claudeQuotaMu.Lock()
	s.claudeQuota = make(map[string]InterceptedClaudeQuota, len(entries))
	for organizationID, entry := range entries {
		if strings.TrimSpace(organizationID) == "" {
			continue
		}
		s.claudeQuota[organizationID] = entry
	}
	pruneInterceptedClaudeQuotas(s.claudeQuota)
	s.claudeQuotaMu.Unlock()
	return nil
}

func (s *Server) saveInterceptedClaudeQuotas(entries map[string]InterceptedClaudeQuota) error {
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

	if err := s.saveSettingsRow(claudeQuotaSettingsKey, string(data)); err != nil {
		return err
	}
	s.requestLogManager.NotifySubscriptionQuota("claude")
	return nil
}
