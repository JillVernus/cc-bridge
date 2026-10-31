package handlers

import (
	"errors"
	"log"
	"net/http"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/forwardproxy"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gin-gonic/gin"
)

// GetForwardProxyConfig returns the current forward proxy configuration.
func GetForwardProxyConfig(fpServer *forwardproxy.Server, managers ...*requestlog.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var codexAliases, claudeAliases map[string]string
		if len(managers) > 0 && managers[0] != nil && managers[0].IsUsingSharedDB() {
			aliases, err := managers[0].SubscriptionAccountAliases()
			if err != nil {
				c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load account labels"})
				return
			}
			codexAliases, claudeAliases = forwardproxy.SplitSubscriptionAliases(aliases)
		}

		if fpServer == nil {
			if codexAliases == nil {
				codexAliases = map[string]string{}
				claudeAliases = map[string]string{}
			}
			c.JSON(http.StatusOK, gin.H{
				// available=false means FORWARD_PROXY_ENABLED=false, i.e. there is no proxy to
				// configure and no switch the UI can flip; the operator has to change the
				// environment and restart. It is what distinguishes that from forwarding being
				// switched off here, which reports available=true.
				"available": false,
				"enabled":   false,
				// No server at all, so forwarding is off in the only sense that matters: the
				// port was never bound.
				"forwardingEnabled":    false,
				"discoveryEnabled":     false,
				"interceptDomains":     []string{},
				"domainAliases":        map[string]string{},
				"codexAccountAliases":  codexAliases,
				"claudeAccountAliases": claudeAliases,
				"xInitiatorOverride": forwardproxy.XInitiatorOverrideConfig{
					Enabled:         false,
					Mode:            forwardproxy.XInitiatorOverrideModeFixedWindow,
					DurationSeconds: 300,
					OverrideTimes:   1,
					TotalCost:       1,
				},
				"xInitiatorOverrideRuntime": forwardproxy.XInitiatorOverrideRuntimeStatus{
					Enabled: false,
					Mode:    forwardproxy.XInitiatorOverrideModeFixedWindow,
				},
				"running": false,
			})
			return
		}
		snapshot := fpServer.GetConfigSnapshot()
		if codexAliases != nil {
			snapshot.Config.CodexAccountAliases = codexAliases
			snapshot.Config.ClaudeAccountAliases = claudeAliases
		}
		c.JSON(http.StatusOK, gin.H{
			"available":                 true,
			"enabled":                   snapshot.Config.Enabled,
			"forwardingEnabled":         snapshot.Config.ForwardingEnabled,
			"discoveryEnabled":          snapshot.Config.DiscoveryEnabled,
			"interceptDomains":          snapshot.Config.InterceptDomains,
			"domainAliases":             snapshot.Config.DomainAliases,
			"codexAccountAliases":       snapshot.Config.CodexAccountAliases,
			"claudeAccountAliases":      snapshot.Config.ClaudeAccountAliases,
			"xInitiatorOverride":        snapshot.Config.XInitiatorOverride,
			"xInitiatorOverrideRuntime": snapshot.Runtime,
			"running":                   snapshot.Running,
			"port":                      snapshot.Port,
		})
	}
}

// UpdateForwardProxyConfig updates the forward proxy configuration.
func UpdateForwardProxyConfig(fpServer *forwardproxy.Server) gin.HandlerFunc {
	return func(c *gin.Context) {
		if fpServer == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Forward proxy is not running. Set FORWARD_PROXY_ENABLED=true and restart."})
			return
		}

		var req struct {
			Enabled              *bool                                  `json:"enabled"`
			ForwardingEnabled    *bool                                  `json:"forwardingEnabled"`
			DiscoveryEnabled     *bool                                  `json:"discoveryEnabled"`
			InterceptDomains     []string                               `json:"interceptDomains"`
			DomainAliases        map[string]string                      `json:"domainAliases"`
			CodexAccountAliases  map[string]string                      `json:"codexAccountAliases"`
			ClaudeAccountAliases map[string]string                      `json:"claudeAccountAliases"`
			XInitiatorOverride   *forwardproxy.XInitiatorOverrideConfig `json:"xInitiatorOverride"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid request body: " + err.Error()})
			return
		}

		cfg := fpServer.GetConfig()
		if req.Enabled != nil {
			cfg.Enabled = *req.Enabled
		}
		if req.ForwardingEnabled != nil {
			cfg.ForwardingEnabled = *req.ForwardingEnabled
		}
		if req.DiscoveryEnabled != nil {
			cfg.DiscoveryEnabled = *req.DiscoveryEnabled
		}
		if req.InterceptDomains != nil {
			cfg.InterceptDomains = req.InterceptDomains
		}
		if req.DomainAliases != nil {
			cfg.DomainAliases = req.DomainAliases
		}
		if req.CodexAccountAliases != nil || fpServer.UsesDatabaseAccountAliases() {
			// Omitted labels must not write back a stale snapshot over an independent rename.
			cfg.CodexAccountAliases = req.CodexAccountAliases
		}
		if req.ClaudeAccountAliases != nil || fpServer.UsesDatabaseAccountAliases() {
			cfg.ClaudeAccountAliases = req.ClaudeAccountAliases
		}
		if req.XInitiatorOverride != nil {
			cfg.XInitiatorOverride = *req.XInitiatorOverride
		}

		if err := fpServer.UpdateConfig(cfg); err != nil {
			var validationErr *forwardproxy.ValidationError
			if errors.As(err, &validationErr) {
				c.JSON(http.StatusBadRequest, gin.H{"error": validationErr.Error()})
				return
			}
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save config: " + err.Error()})
			return
		}

		snapshot := fpServer.GetConfigSnapshot()
		c.JSON(http.StatusOK, gin.H{
			"message":                   "Forward proxy config updated",
			"available":                 true,
			"enabled":                   snapshot.Config.Enabled,
			"forwardingEnabled":         snapshot.Config.ForwardingEnabled,
			"discoveryEnabled":          snapshot.Config.DiscoveryEnabled,
			"interceptDomains":          snapshot.Config.InterceptDomains,
			"domainAliases":             snapshot.Config.DomainAliases,
			"codexAccountAliases":       snapshot.Config.CodexAccountAliases,
			"claudeAccountAliases":      snapshot.Config.ClaudeAccountAliases,
			"xInitiatorOverride":        snapshot.Config.XInitiatorOverride,
			"xInitiatorOverrideRuntime": snapshot.Runtime,
			"running":                   snapshot.Running,
			"port":                      snapshot.Port,
		})
	}
}

// DownloadForwardProxyCACert serves the CA certificate for download.
func DownloadForwardProxyCACert(fpServer *forwardproxy.Server) gin.HandlerFunc {
	return func(c *gin.Context) {
		if fpServer == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Forward proxy is not running"})
			return
		}

		certPEM, err := fpServer.GetCertManager().GetCACertPEM()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to read CA certificate: " + err.Error()})
			return
		}

		c.Header("Content-Disposition", "attachment; filename=ccbridge-ca.pem")
		c.Data(http.StatusOK, "application/x-pem-file", certPEM)
	}
}

// GetForwardProxyDiscovery returns aggregated forward proxy discovery entries.
func GetForwardProxyDiscovery(fpServer *forwardproxy.Server) gin.HandlerFunc {
	return func(c *gin.Context) {
		if fpServer == nil {
			c.JSON(http.StatusOK, gin.H{
				"entries":          []forwardproxy.DiscoveryEntry{},
				"discoveryEnabled": false,
				"running":          false,
			})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"entries":          fpServer.GetDiscoveryEntries(),
			"discoveryEnabled": fpServer.IsDiscoveryEnabled(),
			"running":          fpServer.IsRunning(),
		})
	}
}

// GetForwardProxyCodexUsage returns the subscription usage observed on forward-proxied traffic:
// `accounts` per ChatGPT account and `claudeAccounts` per Anthropic organization, each newest
// first.
//
// Both live on this route rather than one each. The two are read together on every refresh, and
// the caller is a toolbar that renders them as one row of chips; splitting them would double the
// round trips to draw a single line. The route keeps its Codex-era name so the URL stays stable.
//
// Unlike an OAuth channel there is nothing to poll here: the numbers only exist because a
// relayed request carried them, so an empty list means "no traffic seen yet", not an error.
func GetForwardProxyCodexUsage(fpServer *forwardproxy.Server, manager *requestlog.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		hidden, err := manager.SubscriptionQuotaHiddenAccounts()
		if err != nil {
			log.Printf("Failed to load hidden subscription accounts: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load hidden subscription accounts"})
			return
		}
		aliases, err := manager.SubscriptionAccountAliases()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load account labels"})
			return
		}
		if fpServer == nil {
			c.JSON(http.StatusOK, gin.H{
				"accounts":       []forwardproxy.InterceptedCodexQuota{},
				"claudeAccounts": []forwardproxy.InterceptedClaudeQuota{},
				"hiddenAccounts": hidden,
				"aliases":        aliases,
				"running":        false,
			})
			return
		}

		accounts := fpServer.InterceptedCodexQuotas()
		if accounts == nil {
			accounts = []forwardproxy.InterceptedCodexQuota{}
		}
		claudeAccounts := fpServer.InterceptedClaudeQuotas()
		if claudeAccounts == nil {
			claudeAccounts = []forwardproxy.InterceptedClaudeQuota{}
		}
		c.JSON(http.StatusOK, gin.H{
			"accounts":       accounts,
			"claudeAccounts": claudeAccounts,
			"hiddenAccounts": hidden,
			"aliases":        aliases,
			"running":        fpServer.IsRunning(),
		})
	}
}

func HideForwardProxySubscriptionAccount(manager *requestlog.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Provider  string `json:"provider" binding:"required,oneof=codex claude"`
			AccountID string `json:"accountId" binding:"required,max=256"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.AccountID) == "" || len(req.AccountID) > 256 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid subscription account"})
			return
		}
		hiddenAt, err := manager.HideSubscriptionQuotaAccount(req.Provider, req.AccountID)
		if err != nil {
			log.Printf("Failed to hide subscription account: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to hide subscription account"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"hiddenAccounts": map[string]string{req.Provider + ":" + req.AccountID: hiddenAt}})
	}
}

// ClearForwardProxyDiscovery clears persisted forward proxy discovery entries.
func ClearForwardProxyDiscovery(fpServer *forwardproxy.Server) gin.HandlerFunc {
	return func(c *gin.Context) {
		if fpServer == nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Forward proxy is not running"})
			return
		}
		if err := fpServer.ClearDiscoveryEntries(); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to clear discovery entries: " + err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{
			"message":          "Forward proxy discovery cleared",
			"entries":          []forwardproxy.DiscoveryEntry{},
			"discoveryEnabled": fpServer.IsDiscoveryEnabled(),
			"running":          fpServer.IsRunning(),
		})
	}
}

// SetForwardProxySubscriptionAlias saves only the account label, independently of proxy switches.
func SetForwardProxySubscriptionAlias(manager *requestlog.Manager) gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			Provider  string `json:"provider" binding:"required,oneof=codex claude"`
			AccountID string `json:"accountId" binding:"required,max=256"`
			Alias     string `json:"alias"`
		}
		if err := c.ShouldBindJSON(&req); err != nil || strings.TrimSpace(req.AccountID) == "" || len(req.AccountID) > 256 {
			c.JSON(http.StatusBadRequest, gin.H{"error": "Invalid subscription account"})
			return
		}
		if err := manager.SetSubscriptionAccountAlias(req.Provider, req.AccountID, req.Alias); err != nil {
			log.Printf("Failed to save account label: %v", err)
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save account label"})
			return
		}
		aliases, err := manager.SubscriptionAccountAliases()
		if err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to load account labels"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"aliases": aliases})
	}
}
