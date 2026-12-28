package main

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"log"
	"math/rand"
	"net/http"
	"net/url"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/JillVernus/cc-bridge/internal/aliases"
	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/database"
	"github.com/JillVernus/cc-bridge/internal/forwardproxy"
	"github.com/JillVernus/cc-bridge/internal/handlers"
	"github.com/JillVernus/cc-bridge/internal/invoice"
	"github.com/JillVernus/cc-bridge/internal/logger"
	"github.com/JillVernus/cc-bridge/internal/metrics"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/ratelimit"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/scheduler"
	"github.com/JillVernus/cc-bridge/internal/session"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/JillVernus/cc-bridge/internal/webauth"
	"github.com/gin-gonic/gin"
	"github.com/joho/godotenv"
)

//go:embed all:frontend/dist
var frontendFS embed.FS

func main() {
	rand.Seed(time.Now().UnixNano())

	if err := godotenv.Load(); err != nil {
		log.Println("No .env file found; using environment variables or defaults")
	}

	handlers.SetVersionInfo(Version, BuildTime, GitCommit)

	envCfg := config.NewEnvConfig()
	if err := envCfg.ValidateProductionSafety(); err != nil {
		log.Fatalf("🚨 Security error: %v", err)
	}
	if err := envCfg.ValidateArchiveConfig(); err != nil {
		log.Fatalf("🚨 Configuration error: %v", err)
	}

	rootCtx, stopSignals := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stopSignals()

	log.Printf(
		"🧭 Runtime storage profile: ENV=%s, STORAGE_BACKEND=%s, DATABASE_TYPE=%s",
		envCfg.Env,
		envCfg.StorageBackend,
		envCfg.DatabaseType,
	)
	if envCfg.IsDevelopment() && strings.EqualFold(envCfg.StorageBackend, "database") && strings.EqualFold(envCfg.DatabaseType, "postgresql") {
		log.Printf("🛠️ Development environment is using PostgreSQL")
	}

	if config.IsPlaceholderProxyAccessKey(envCfg.ProxyAccessKey) {
		if os.Getenv("ALLOW_INSECURE_DEFAULT_KEY") == "true" && envCfg.IsDevelopment() {
			log.Println("⚠️ Warning: Using a sample PROXY_ACCESS_KEY; local development only")
		} else {
			log.Fatal("🚨 Security error: PROXY_ACCESS_KEY is one of this repo's sample values and is publicly known. Set a strong key in .env, or set ALLOW_INSECURE_DEFAULT_KEY=true for development")
		}
	}
	if len(envCfg.ProxyAccessKey) < 16 {
		log.Fatal("🚨 Security error: PROXY_ACCESS_KEY must be at least 16 characters. Current length:", len(envCfg.ProxyAccessKey))
	}

	logCfg := &logger.Config{
		LogDir:     envCfg.LogDir,
		LogFile:    envCfg.LogFile,
		MaxSize:    envCfg.LogMaxSize,
		MaxBackups: envCfg.LogMaxBackups,
		MaxAge:     envCfg.LogMaxAge,
		Compress:   envCfg.LogCompress,
		Console:    envCfg.LogToConsole,
	}
	if err := logger.Setup(logCfg); err != nil {
		log.Fatalf("failed to initialize logger: %v", err)
	}

	cfgManager, err := config.NewConfigManager(".config/config.json")
	if err != nil {
		log.Fatalf("failed to initialize config manager: %v", err)
	}

	sessionManager := session.NewSessionManager(
		24*time.Hour,
		100,
		100000,
	)
	log.Printf("✅ session manager initialized")

	messagesMetricsManager := metrics.NewMetricsManager()
	responsesMetricsManager := metrics.NewMetricsManager()
	traceAffinityManager := session.NewTraceAffinityManager()
	channelScheduler := scheduler.NewChannelScheduler(cfgManager, messagesMetricsManager, responsesMetricsManager, traceAffinityManager)
	log.Printf("✅ multi-channel scheduler initialized (failure threshold: %.0f%%, sliding window: %d)",
		messagesMetricsManager.GetFailureThreshold()*100, messagesMetricsManager.GetWindowSize())

	failoverTracker := config.NewFailoverTracker()
	log.Printf("✅ failover threshold tracker initialized")

	// Initialize database storage if STORAGE_BACKEND=database
	// This is done early so we can use unified database for request logs and API keys
	dbStorageMgr := InitDBStorage(envCfg, cfgManager)
	if dbStorageMgr != nil {
		defer dbStorageMgr.Close()
	}

	var defaultStorageDB database.DB
	var webAuthDB database.DB
	if dbStorageMgr != nil {
		webAuthDB = dbStorageMgr.GetDB()
	} else {
		defaultStorageDB, err = database.New(database.Config{
			Type: database.DialectSQLite,
			URL:  ".config/request_logs.db",
		})
		if err != nil {
			log.Fatalf("failed to initialize default SQLite storage: %v", err)
		}
		if err := database.RunMigrations(defaultStorageDB); err != nil {
			_ = defaultStorageDB.Close()
			log.Fatalf("failed to run default SQLite migrations: %v", err)
		}
		defer defaultStorageDB.Close()
		webAuthDB = defaultStorageDB
		log.Printf("✅ default SQLite migrations applied")
	}

	var webAuthService *webauth.Service
	if envCfg.EnableWebUI {
		webAuthStore := webauth.NewStore(webAuthDB)
		webAuthService = webauth.NewService(webAuthStore)
		if err := webAuthService.BootstrapAdmin(context.Background(), envCfg, webAuthDB); err != nil {
			log.Fatalf("failed to bootstrap web portal admin: %v", err)
		}
		if dbStorageMgr != nil && dbStorageMgr.GetAPIKeyManager() != nil {
			if err := dbStorageMgr.GetAPIKeyManager().RefreshCache(); err != nil {
				log.Printf("⚠️ failed to refresh API key cache after web portal owner bootstrap: %v", err)
			}
		}
		log.Printf("✅ web portal auth service initialized")
	} else {
		log.Printf("✅ web portal auth service disabled (API-only mode)")
	}

	var creditService *credit.Service
	var invoiceService *invoice.Service
	if envCfg.EnableWebUI && webAuthService != nil && webAuthDB != nil {
		creditStore := credit.NewStore(webAuthDB)
		creditService = credit.NewService(creditStore, webAuthService.GetUserByID)
		invoiceService, err = invoice.NewServiceWithTemplateDir(webAuthDB, os.Getenv("INVOICE_TEMPLATE_DIR"))
		if err != nil {
			log.Fatalf("failed to initialize invoice service: %v", err)
		}
	}
	var creditChecker middleware.CreditChecker
	if creditService != nil {
		creditChecker = creditService
	}

	// When using unified database, get the manager from dbStorageMgr
	var reqLogManager *requestlog.Manager
	if dbStorageMgr != nil && dbStorageMgr.GetRequestLogManager() != nil {
		reqLogManager = dbStorageMgr.GetRequestLogManager()
		log.Printf("✅ request log manager initialized (using unified database)")
	} else if defaultStorageDB != nil {
		reqLogManager, err = requestlog.NewManagerWithDB(defaultStorageDB, "")
		if err != nil {
			log.Printf("⚠️ request log manager initialization failed: %v (logging will be disabled)", err)
			reqLogManager = nil
		} else {
			log.Printf("✅ request log manager initialized (using default SQLite database)")
		}
	}

	if reqLogManager != nil && creditService != nil {
		reqLogManager.SetCreditDebitRecorder(func(requestLogID string) {
			if err := creditService.DebitRequestLog(context.Background(), requestLogID); err != nil {
				log.Printf("credit debit failed for request_log_id=%s: %v", requestLogID, err)
			}
		})
	}

	if reqLogManager != nil {
		extractUpstreamDomain := func(rawBaseURL string) string {
			trimmed := strings.TrimSpace(rawBaseURL)
			if trimmed == "" {
				return ""
			}

			parsed, err := url.Parse(trimmed)
			if err == nil && parsed.Hostname() != "" {
				return strings.ToLower(parsed.Hostname())
			}

			if !strings.Contains(trimmed, "://") {
				parsed, err = url.Parse("https://" + trimmed)
				if err == nil && parsed.Hostname() != "" {
					return strings.ToLower(parsed.Hostname())
				}
			}

			return ""
		}

		// Prefer stable channel UID linkage for request logs.
		// This ensures reorders do not break restore and analytics.
		reqLogManager.SetChannelUIDResolver(func(endpoint string, index int, channelName string) string {
			cfg := cfgManager.GetConfig()

			findByName := func(upstreams []config.UpstreamConfig, normalizedName string) string {
				matches := 0
				resolvedUID := ""
				for _, upstream := range upstreams {
					if strings.ToLower(strings.TrimSpace(upstream.Name)) == normalizedName {
						channelUID := strings.TrimSpace(upstream.ID)
						if channelUID == "" {
							continue
						}
						matches++
						resolvedUID = channelUID
					}
				}
				if matches == 1 {
					return resolvedUID
				}
				return ""
			}

			normalizedName := strings.ToLower(strings.TrimSpace(channelName))
			if normalizedName != "" {
				switch endpoint {
				case "/v1/messages":
					if uid := findByName(cfg.Upstream, normalizedName); uid != "" {
						return uid
					}
				case "/v1/responses":
					if uid := findByName(cfg.ResponsesUpstream, normalizedName); uid != "" {
						return uid
					}
				case "/v1/gemini":
					if uid := findByName(cfg.GeminiUpstream, normalizedName); uid != "" {
						return uid
					}
				case "/v1/chat/completions":
					if uid := findByName(cfg.ChatUpstream, normalizedName); uid != "" {
						return uid
					}
				default:
					if uid := findByName(cfg.Upstream, normalizedName); uid != "" {
						return uid
					}
					if uid := findByName(cfg.ResponsesUpstream, normalizedName); uid != "" {
						return uid
					}
					if uid := findByName(cfg.GeminiUpstream, normalizedName); uid != "" {
						return uid
					}
					if uid := findByName(cfg.ChatUpstream, normalizedName); uid != "" {
						return uid
					}
				}
			}

			var upstreams []config.UpstreamConfig
			switch endpoint {
			case "/v1/messages":
				upstreams = cfg.Upstream
			case "/v1/responses":
				upstreams = cfg.ResponsesUpstream
			case "/v1/gemini":
				upstreams = cfg.GeminiUpstream
			case "/v1/chat/completions":
				upstreams = cfg.ChatUpstream
			default:
				return ""
			}
			if index >= 0 && index < len(upstreams) {
				return strings.TrimSpace(upstreams[index].ID)
			}
			return ""
		})

		reqLogManager.SetChannelDomainResolver(func(endpoint string, index int, channelUID string, channelName string) string {
			cfg := cfgManager.GetConfig()

			findByUID := func(upstreams []config.UpstreamConfig, normalizedUID string) string {
				for _, upstream := range upstreams {
					if strings.TrimSpace(upstream.ID) == normalizedUID {
						return extractUpstreamDomain(upstream.BaseURL)
					}
				}
				return ""
			}

			findByName := func(upstreams []config.UpstreamConfig, normalizedName string) string {
				matches := 0
				resolvedDomain := ""
				for _, upstream := range upstreams {
					if strings.ToLower(strings.TrimSpace(upstream.Name)) != normalizedName {
						continue
					}
					domain := extractUpstreamDomain(upstream.BaseURL)
					if domain == "" {
						continue
					}
					matches++
					resolvedDomain = domain
				}
				if matches == 1 {
					return resolvedDomain
				}
				return ""
			}

			findByIndex := func(upstreams []config.UpstreamConfig, idx int) string {
				if idx < 0 || idx >= len(upstreams) {
					return ""
				}
				return extractUpstreamDomain(upstreams[idx].BaseURL)
			}

			normalizedUID := strings.TrimSpace(channelUID)
			normalizedName := strings.ToLower(strings.TrimSpace(channelName))

			if normalizedUID != "" {
				switch endpoint {
				case "/v1/messages":
					if domain := findByUID(cfg.Upstream, normalizedUID); domain != "" {
						return domain
					}
				case "/v1/responses":
					if domain := findByUID(cfg.ResponsesUpstream, normalizedUID); domain != "" {
						return domain
					}
				case "/v1/gemini":
					if domain := findByUID(cfg.GeminiUpstream, normalizedUID); domain != "" {
						return domain
					}
				case "/v1/chat/completions":
					if domain := findByUID(cfg.ChatUpstream, normalizedUID); domain != "" {
						return domain
					}
				default:
					if domain := findByUID(cfg.Upstream, normalizedUID); domain != "" {
						return domain
					}
					if domain := findByUID(cfg.ResponsesUpstream, normalizedUID); domain != "" {
						return domain
					}
					if domain := findByUID(cfg.GeminiUpstream, normalizedUID); domain != "" {
						return domain
					}
					if domain := findByUID(cfg.ChatUpstream, normalizedUID); domain != "" {
						return domain
					}
				}
			}

			if normalizedName != "" {
				switch endpoint {
				case "/v1/messages":
					if domain := findByName(cfg.Upstream, normalizedName); domain != "" {
						return domain
					}
				case "/v1/responses":
					if domain := findByName(cfg.ResponsesUpstream, normalizedName); domain != "" {
						return domain
					}
				case "/v1/gemini":
					if domain := findByName(cfg.GeminiUpstream, normalizedName); domain != "" {
						return domain
					}
				case "/v1/chat/completions":
					if domain := findByName(cfg.ChatUpstream, normalizedName); domain != "" {
						return domain
					}
				default:
					if domain := findByName(cfg.Upstream, normalizedName); domain != "" {
						return domain
					}
					if domain := findByName(cfg.ResponsesUpstream, normalizedName); domain != "" {
						return domain
					}
					if domain := findByName(cfg.GeminiUpstream, normalizedName); domain != "" {
						return domain
					}
					if domain := findByName(cfg.ChatUpstream, normalizedName); domain != "" {
						return domain
					}
				}
			}

			switch endpoint {
			case "/v1/messages":
				return findByIndex(cfg.Upstream, index)
			case "/v1/responses":
				return findByIndex(cfg.ResponsesUpstream, index)
			case "/v1/gemini":
				return findByIndex(cfg.GeminiUpstream, index)
			case "/v1/chat/completions":
				return findByIndex(cfg.ChatUpstream, index)
			default:
				return ""
			}
		})

		// Restore recent API call slots from persisted request logs (for channel metrics UI).
		// Run immediately, then run a second pass after startup settles (DB/config polling)
		// to correct any temporary index/name mismatches caused by stale pre-poll config.
		seedRecentCallMetricsFromLogs(reqLogManager, channelScheduler, cfgManager, false)
		go func() {
			time.Sleep(8 * time.Second)
			seedRecentCallMetricsFromLogs(reqLogManager, channelScheduler, cfgManager, false)
		}()

		channelScheduler.SetSuspensionChecker(reqLogManager)

		quotaAdapter := quota.NewRequestLogAdapter(reqLogManager)
		quota.GetManager().SetPersister(quotaAdapter)

		go func() {
			if updated, err := reqLogManager.CleanupStalePending(300); err != nil {
				log.Printf("⚠️ failed to clean stale pending requests: %v", err)
			} else if updated > 0 {
				log.Printf("✅ cleaned at startup %d stale pending requests", updated)
			}

			if cleared, err := reqLogManager.ClearExpiredSuspensions(); err != nil {
				log.Printf("⚠️ failed to clean expired channel pauses: %v", err)
			} else if cleared > 0 {
				log.Printf("✅ cleaned at startup %d expired channel pause records", cleared)
			}

			ticker := time.NewTicker(60 * time.Second)
			defer ticker.Stop()
			for range ticker.C {
				if _, err := reqLogManager.CleanupStalePending(300); err != nil {
					log.Printf("⚠️ failed to clean stale pending requests: %v", err)
				}
				if _, err := reqLogManager.ClearExpiredSuspensions(); err != nil {
					log.Printf("⚠️ failed to clean expired channel pauses: %v", err)
				}
			}
		}()

		reqLogManager.StartDebugLogCleanupTwoTier(
			func() int {
				cfg := cfgManager.GetDebugLogConfig()
				return cfg.GetFullRetentionHours()
			},
			func() int {
				cfg := cfgManager.GetDebugLogConfig()
				return cfg.GetHeaderRetentionHours()
			},
		)
	}

	usageQuotaManager, err := quota.NewUsageManager(".config", cfgManager)
	if err != nil {
		log.Printf("⚠️ usage quota manager initialization failed: %v (quota tracking will be disabled)", err)
		usageQuotaManager = nil
	} else {
		log.Printf("✅ usage quota manager initialized")
	}

	// Enable database write-through for usage quota manager
	if dbStorageMgr != nil && usageQuotaManager != nil {
		usageQuotaManager.SetDBStorage(dbStorageMgr.GetUsageStorage())
		// Reload usage from database now that DB storage is connected
		usageQuotaManager.ReloadFromDB()
		log.Printf("✅ usage quota manager connected to database storage")
	}

	// When using unified database, get the manager from dbStorageMgr
	var apiKeyManager *apikey.Manager
	if dbStorageMgr != nil && dbStorageMgr.GetAPIKeyManager() != nil {
		apiKeyManager = dbStorageMgr.GetAPIKeyManager()
		log.Printf("✅ API key manager initialized (using unified database)")
	} else if defaultStorageDB != nil {
		apiKeyManager, err = apikey.NewManagerWithDB(defaultStorageDB)
		if err != nil {
			log.Printf("⚠️ API key manager initialization failed: %v (API key features will be disabled)", err)
			apiKeyManager = nil
		} else {
			log.Printf("✅ API key manager initialized (using default SQLite database)")
		}
	}

	// Set up channel ID resolver for migrating legacy channel index permissions to stable IDs
	if apiKeyManager != nil && cfgManager != nil {
		apiKeyManager.SetAssignmentChannelResolver(func(pool, id string) bool {
			cfg := cfgManager.GetConfig()
			channels := cfg.Upstream
			switch pool {
			case "responses":
				channels = cfg.ResponsesUpstream
			case "gemini":
				channels = cfg.GeminiUpstream
			case "chat":
				channels = cfg.ChatUpstream
			}
			for _, ch := range channels {
				if ch.ID == id {
					return !config.IsCompositeChannel(&ch)
				}
			}
			return false
		})
		apiKeyManager.SetChannelIDResolver(func(endpointType string, index int) string {
			cfg := cfgManager.GetConfig()
			var upstreams []config.UpstreamConfig
			switch endpointType {
			case "responses":
				upstreams = cfg.ResponsesUpstream
			case "gemini":
				upstreams = cfg.GeminiUpstream
			default: // "messages"
				upstreams = cfg.Upstream
			}
			if index >= 0 && index < len(upstreams) {
				return upstreams[index].ID
			}
			return ""
		})
		log.Printf("✅ Channel ID resolver configured for API key permission migration")
	}

	_, err = pricing.InitManager(".config/pricing.json")
	if err != nil {
		log.Printf("⚠️ pricing manager initialization failed: %v (default pricing will be used)", err)
	} else {
		log.Printf("✅ pricing manager initialized")
	}

	_, err = aliases.InitManager(".config/model-aliases.json")
	if err != nil {
		log.Printf("⚠️ model alias manager initialization failed: %v (default aliases will be used)", err)
	} else {
		log.Printf("✅ model alias manager initialized")
	}

	// Enable database write-through for pricing and aliases managers
	if dbStorageMgr != nil {
		if pricingMgr := pricing.GetManager(); pricingMgr != nil {
			dbStorageMgr.ConnectPricingManager(pricingMgr)
		}
		if aliasesMgr := aliases.GetManager(); aliasesMgr != nil {
			dbStorageMgr.ConnectAliasesManager(aliasesMgr)
		}
	}

	if reqLogManager != nil && envCfg.ArchiveDatabaseURL != "" {
		reqLogManager.ConfigureArchive(requestlog.ArchiveConfig{
			DatabaseURL:         envCfg.ArchiveDatabaseURL,
			Interval:            time.Duration(envCfg.ArchiveIntervalSeconds) * time.Second,
			BatchSize:           envCfg.ArchiveBatchSize,
			MaxBatchesPerPass:   envCfg.ArchiveMaxBatchesPerPass,
			PassByteBudgetBytes: int64(envCfg.ArchivePassByteBudgetMB) * 1024 * 1024,
			SelectorProvider: func() requestlog.ArchiveSelector {
				cfg := cfgManager.GetDebugLogConfig()
				return requestlog.ArchiveSelector{
					UserIDs:   cfg.ArchiveUserIDs,
					APIKeyIDs: cfg.ArchiveAPIKeyIDs,
				}
			},
			UserKeyResolver: func(ctx context.Context, userIDs []string) ([]int64, error) {
				if apiKeyManager == nil {
					return nil, nil
				}
				return apiKeyManager.ListIDsByOwnerUserIDs(ctx, userIDs)
			},
		})
		reqLogManager.StartArchiveWorker(rootCtx)
	}

	rateLimitCfgManager, err := ratelimit.InitManager(".config/ratelimit.json")
	if err != nil {
		log.Printf("⚠️ rate limit config manager initialization failed: %v (default config will be used)", err)
	} else {
		log.Printf("✅ rate limit config manager initialized")
	}

	var fpServer *forwardproxy.Server
	if envCfg.ForwardProxyEnabled {
		fpServer, err = forwardproxy.NewServer(forwardproxy.ServerConfig{
			Port:             envCfg.ForwardProxyPort,
			BindAddress:      envCfg.ForwardProxyBindAddress,
			CertDir:          envCfg.ForwardProxyCertDir,
			ConfigDir:        ".config",
			InterceptDomains: envCfg.ForwardProxyInterceptDomains,
			Enabled:          true,
			// Destinations on loopback, RFC1918 and link-local (cloud metadata) are refused
			// unless a deployment opts in, since the proxy has no client authentication.
			AllowPrivateDestinations: envCfg.ForwardProxyAllowPrivateDestinations,
			RequestLogManager:        reqLogManager,
			ConfigManager:            &fpConfigAdapter{cfgManager},
		})
		if err != nil {
			log.Printf("⚠️ Forward proxy initialization failed: %v", err)
			fpServer = nil
		} else {
			if envCfg.ForwardProxyAllowPrivateDestinations {
				log.Printf("⚠️ Forward proxy will relay to private and link-local addresses (FORWARD_PROXY_ALLOW_PRIVATE_DESTINATIONS=true); it has no client authentication, so restrict who can reach port %d", envCfg.ForwardProxyPort)
			}
			// The "listening" line belongs to the server: forwarding can be switched off in the
			// settings, in which case no port is bound and this goroutine returns at once.
			go func() {
				if err := fpServer.ListenAndServe(); err != nil {
					log.Printf("⚠️ Forward proxy error: %v", err)
				}
			}()
		}
	}

	if envCfg.IsProduction() {
		gin.SetMode(gin.ReleaseMode)
	}

	var apiRateLimiter, portalRateLimiter *middleware.RateLimiter
	var authFailureLimiter *middleware.AuthFailureRateLimiter
	channelRateLimiter := middleware.NewChannelRateLimiter()
	sessionGuard := handlers.NewSessionGuard()
	go sessionGuard.KeepAlive(rootCtx, cfgManager)
	channelRateLimiter.SetConcurrencyLimitLookup(cfgManager.ConcurrencyLimit)
	log.Printf("✅ channel rate limiter initialized")

	if rateLimitCfgManager != nil {
		cfg := rateLimitCfgManager.GetConfig()
		apiRateLimiter = middleware.NewRateLimiterWithConfig(cfg.API)
		portalRateLimiter = middleware.NewRateLimiterWithConfig(cfg.Portal)
		authFailureLimiter = middleware.NewAuthFailureRateLimiterWithConfig(cfg.AuthFailure)

		rateLimitCfgManager.SetOnChangeCallback(func(newCfg ratelimit.RateLimitConfig) {
			apiRateLimiter.UpdateConfig(newCfg.API)
			portalRateLimiter.UpdateConfig(newCfg.Portal)
			authFailureLimiter.UpdateConfig(newCfg.AuthFailure)
		})

		log.Printf("✅ rate limiter initialized (API: %d rpm, Portal: %d rpm)",
			cfg.API.RequestsPerMinute, cfg.Portal.RequestsPerMinute)
	} else {
		// Fallback to default config
		defaultCfg := ratelimit.GetDefaultConfig()
		apiRateLimiter = middleware.NewRateLimiterWithConfig(defaultCfg.API)
		portalRateLimiter = middleware.NewRateLimiterWithConfig(defaultCfg.Portal)
		authFailureLimiter = middleware.NewAuthFailureRateLimiterWithConfig(defaultCfg.AuthFailure)
		log.Printf("✅ rate limiter initialized (using default config)")
	}

	r := gin.New()
	r.Use(gin.Recovery())

	if len(envCfg.TrustedProxies) > 0 {
		if err := r.SetTrustedProxies(envCfg.TrustedProxies); err != nil {
			log.Printf("⚠️ failed to set trusted proxies: %v", err)
		} else {
			log.Printf("✅ trusted proxies configured: %v", envCfg.TrustedProxies)
		}
	} else if envCfg.IsProduction() {
		if err := r.SetTrustedProxies(nil); err != nil {
			log.Printf("⚠️ failed to disable trusted proxies: %v", err)
		} else {
			log.Printf("✅ production: proxy trust disabled (using direct IP)")
		}
	}

	r.Use(middleware.SecurityHeadersMiddleware())

	r.Use(middleware.CORSMiddleware(envCfg))
	r.Use(middleware.BlockPortalRoutesWhenWebUIDisabled(envCfg))

	r.Use(middleware.PortalRateLimitMiddleware(portalRateLimiter))

	apiKeyOnlyAuth := middleware.WebAuthMiddlewareWithAPIKeyAndFailureLimiter(envCfg, cfgManager, apiKeyManager, authFailureLimiter)

	r.GET(envCfg.HealthCheckPath, handlers.HealthCheck())

	r.POST("/admin/config/reload", apiKeyOnlyAuth, handlers.ReloadConfig(cfgManager))

	if envCfg.IsDevelopment() {
		r.GET("/admin/dev/info", apiKeyOnlyAuth, handlers.DevInfo(envCfg, cfgManager))
	}

	// 🔒 Deprecated endpoints toggle (insecure: puts API keys in URL path)
	// Only enable for backwards compatibility with legacy clients.
	allowDeprecatedKeyPathEndpoints := os.Getenv("ALLOW_INSECURE_DEPRECATED_KEY_PATH_ENDPOINTS") == "true"
	if allowDeprecatedKeyPathEndpoints {
		log.Printf("⚠️ insecure legacy API key path endpoints are enabled (keys in URL path); use only for temporary compatibility")
	}

	apiKeyIntegrationGroup := r.Group("/api")
	apiKeyIntegrationGroup.Use(apiKeyOnlyAuth)
	apiKeyIntegrationGroup.GET("/messages/channels/current", handlers.GetCurrentMessagesChannel(cfgManager))

	var reqLogHandler *handlers.RequestLogHandler
	if reqLogManager != nil {
		if envCfg.EnableWebUI {
			reqLogHandler = handlers.NewRequestLogHandlerWithPortalScope(reqLogManager, apiKeyManager, webAuthService, cfgManager)
		} else {
			reqLogHandler = handlers.NewRequestLogHandler(reqLogManager)
		}
		apiKeyIntegrationGroup.POST("/logs/hooks/anthropic", reqLogHandler.IngestAnthropicHookLog)
	}

	if envCfg.EnableWebUI {
		portalAPIGroup := r.Group("/api")
		authHandler := handlers.NewAuthHandler(webAuthService, envCfg)
		authHandler.SetFailureLimiter(authFailureLimiter)
		userHandler := handlers.NewUserHandler(webAuthService)
		if creditService != nil {
			userHandler = handlers.NewUserHandler(webAuthService, creditService)
		}
		var creditHandler *handlers.CreditHandler
		if creditService != nil {
			creditHandler = handlers.NewCreditHandler(creditService, webAuthService)
		}
		var invoiceHandler *handlers.InvoiceHandler
		if invoiceService != nil {
			invoiceHandler = handlers.NewInvoiceHandler(invoiceService)
		}

		portalAPIGroup.POST("/auth/login", authHandler.Login)

		webGroup := portalAPIGroup.Group("/")
		webGroup.Use(middleware.RequireWebAuth(webAuthService))
		webGroup.GET("/auth/me", authHandler.Me)
		webGroup.POST("/auth/logout", middleware.RequireCSRF(webAuthService), authHandler.Logout)
		webGroup.POST("/auth/change-password", middleware.RequireCSRF(webAuthService), authHandler.ChangePassword)
		registerPortalAPIKeyRoutes(webGroup, apiKeyManager, webAuthService)
		handlers.RegisterPortalInvoiceRoutes(webGroup, invoiceHandler, webAuthService)
		// Read-only, so it sits here rather than on the admin-only apiGroup below:
		// a normal user needs to see which models are priced and what they cost.
		webGroup.GET("/models/catalog", handlers.GetModelCatalog())

		if reqLogManager != nil {
			webGroup.GET("/logs", reqLogHandler.GetLogs)
			webGroup.GET("/logs/stats", reqLogHandler.GetStats)
			webGroup.GET("/logs/stats/daily", reqLogHandler.GetDailyStats)
			webGroup.GET("/logs/stats/history", reqLogHandler.GetStatsHistory)
			webGroup.GET("/logs/providers/stats/history", reqLogHandler.GetProviderStatsHistory)
			webGroup.GET("/logs/channels/:id/stats/history", reqLogHandler.GetChannelStatsHistory)
			webGroup.GET("/logs/sessions/active", reqLogHandler.GetActiveSessions)
			webGroup.GET("/logs/debug/stats", reqLogHandler.GetDebugLogStats)
			webGroup.GET("/logs/stream", middleware.EndWithWebSession(webAuthService, 5*time.Second), reqLogHandler.StreamLogs) // SSE real-time updates
			webGroup.GET("/logs/:id", reqLogHandler.GetLogByID)
			webGroup.GET("/logs/:id/debug", reqLogHandler.GetDebugLog)
			webGroup.DELETE("/logs", middleware.RequireCSRF(webAuthService), reqLogHandler.ClearLogs)
			webGroup.POST("/logs/cleanup", middleware.RequireCSRF(webAuthService), reqLogHandler.CleanupLogs)
			webGroup.DELETE("/logs/debug", middleware.RequireCSRF(webAuthService), reqLogHandler.PurgeDebugLogs)
			webGroup.DELETE("/logs/debug/headers", middleware.RequireCSRF(webAuthService), reqLogHandler.PurgeDebugLogHeaders)
		}

		apiGroup := portalAPIGroup.Group("/")
		apiGroup.Use(middleware.RequireAdminWebAuth(webAuthService))
		apiGroup.Use(middleware.RequireCSRF(webAuthService))
		apiGroup.GET("/users", userHandler.ListUsers)
		apiGroup.POST("/users", userHandler.CreateUser)
		apiGroup.POST("/users/:id/disable", userHandler.DisableUser)
		apiGroup.POST("/users/:id/enable", userHandler.EnableUser)
		apiGroup.PUT("/users/:id/role", userHandler.SetRole)
		apiGroup.PUT("/users/:id/permissions", userHandler.SetPermissions)
		apiGroup.PUT("/users/:id/billing", userHandler.SetBillingProfile)
		apiGroup.POST("/users/:id/reset-password", userHandler.ResetPassword)
		apiGroup.POST("/users/:id/revoke-sessions", userHandler.RevokeSessions)
		handlers.RegisterPortalCreditRoutes(webGroup, apiGroup, creditHandler)
		handlers.RegisterAdminInvoiceRoutes(apiGroup, invoiceHandler)
		{
			apiGroup.GET("/health/details", handlers.HealthCheckDetailed(envCfg, cfgManager))
			apiGroup.GET("/channels", handlers.GetUpstreams(cfgManager))
			apiGroup.POST("/channels", handlers.AddUpstream(cfgManager))
			apiGroup.PUT("/channels/:id", handlers.UpdateUpstream(cfgManager, channelScheduler))
			apiGroup.DELETE("/channels/:id", handlers.DeleteUpstream(cfgManager, channelRateLimiter))
			apiGroup.POST("/channels/:id/keys", handlers.AddApiKey(cfgManager))
			if allowDeprecatedKeyPathEndpoints {
				apiGroup.DELETE("/channels/:id/keys/:apiKey", handlers.DeleteApiKey(cfgManager))            // Deprecated: use index-based endpoint
				apiGroup.POST("/channels/:id/keys/:apiKey/top", handlers.MoveApiKeyToTop(cfgManager))       // Deprecated: use index-based endpoint
				apiGroup.POST("/channels/:id/keys/:apiKey/bottom", handlers.MoveApiKeyToBottom(cfgManager)) // Deprecated: use index-based endpoint
			}
			apiGroup.DELETE("/channels/:id/keys/index/:keyIndex", handlers.DeleteApiKeyByIndex(cfgManager)) // Secure: uses key index
			apiGroup.POST("/channels/:id/keys/index/:keyIndex/top", handlers.MoveApiKeyToTopByIndex(cfgManager))
			apiGroup.POST("/channels/:id/keys/index/:keyIndex/bottom", handlers.MoveApiKeyToBottomByIndex(cfgManager))

			apiGroup.POST("/channels/reorder", handlers.ReorderChannels(cfgManager))
			apiGroup.PATCH("/channels/:id/status", handlers.SetChannelStatus(cfgManager, channelScheduler))
			apiGroup.POST("/channels/:id/resume", handlers.ResumeChannel(channelScheduler, false))
			apiGroup.POST("/channels/:id/promotion", handlers.SetChannelPromotion(cfgManager))
			apiGroup.GET("/channels/:id/test-mapping", handlers.TestCompositeMapping(cfgManager))
			apiGroup.GET("/channels/:id/models", handlers.FetchUpstreamModels(cfgManager))
			apiGroup.GET("/channels/metrics", handlers.GetChannelMetrics(messagesMetricsManager, cfgManager))
			apiGroup.GET("/channels/scheduler/stats", handlers.GetSchedulerStats(channelScheduler))
			apiGroup.GET("/channels/concurrency", handlers.GetChannelConcurrency(cfgManager, channelRateLimiter))
			apiGroup.DELETE("/channels/scheduler/model-cooldowns", handlers.ClearModelCooldown(channelScheduler))
			if reqLogManager != nil {
				apiGroup.GET("/channels/suspensions", handlers.GetChannelSuspensions(reqLogManager))
				apiGroup.DELETE("/channels/suspensions", handlers.ClearChannelSuspension(reqLogManager))
			}

			apiGroup.GET("/responses/checked-sessions", handlers.GetCheckedSessions(cfgManager, sessionGuard))
			apiGroup.GET("/responses/channels", handlers.GetResponsesUpstreams(cfgManager))
			apiGroup.POST("/responses/channels", handlers.AddResponsesUpstream(cfgManager))
			apiGroup.PUT("/responses/channels/:id", handlers.UpdateResponsesUpstream(cfgManager, channelScheduler))
			apiGroup.DELETE("/responses/channels/:id", handlers.DeleteResponsesUpstream(cfgManager, channelRateLimiter))
			apiGroup.POST("/responses/channels/:id/keys", handlers.AddResponsesApiKey(cfgManager))
			if allowDeprecatedKeyPathEndpoints {
				apiGroup.DELETE("/responses/channels/:id/keys/:apiKey", handlers.DeleteResponsesApiKey(cfgManager))            // Deprecated: use index-based endpoint
				apiGroup.POST("/responses/channels/:id/keys/:apiKey/top", handlers.MoveResponsesApiKeyToTop(cfgManager))       // Deprecated: use index-based endpoint
				apiGroup.POST("/responses/channels/:id/keys/:apiKey/bottom", handlers.MoveResponsesApiKeyToBottom(cfgManager)) // Deprecated: use index-based endpoint
			}
			apiGroup.DELETE("/responses/channels/:id/keys/index/:keyIndex", handlers.DeleteResponsesApiKeyByIndex(cfgManager)) // Secure: uses key index
			apiGroup.POST("/responses/channels/:id/keys/index/:keyIndex/top", handlers.MoveResponsesApiKeyToTopByIndex(cfgManager))
			apiGroup.POST("/responses/channels/:id/keys/index/:keyIndex/bottom", handlers.MoveResponsesApiKeyToBottomByIndex(cfgManager))
			apiGroup.PUT("/responses/loadbalance", handlers.UpdateResponsesLoadBalance(cfgManager))

			apiGroup.POST("/responses/channels/reorder", handlers.ReorderResponsesChannels(cfgManager))
			apiGroup.PATCH("/responses/channels/:id/status", handlers.SetResponsesChannelStatus(cfgManager, channelScheduler))
			apiGroup.POST("/responses/channels/:id/resume", handlers.ResumeChannel(channelScheduler, true))
			apiGroup.POST("/responses/channels/:id/promotion", handlers.SetResponsesChannelPromotion(cfgManager))
			apiGroup.GET("/responses/channels/metrics", handlers.GetResponsesChannelMetrics(responsesMetricsManager, cfgManager))
			apiGroup.GET("/responses/channels/by-id/:channelID/oauth/status", handlers.GetResponsesChannelOAuthStatusByChannelID(cfgManager))
			apiGroup.POST("/responses/channels/by-id/:channelID/oauth/quota/refresh", handlers.RefreshResponsesChannelOAuthQuotaByChannelID(cfgManager))
			apiGroup.POST("/responses/channels/by-id/:channelID/oauth/quota/reset-credit", handlers.ResetResponsesChannelOAuthQuotaByChannelID(cfgManager))
			apiGroup.GET("/responses/channels/:id/oauth/status", handlers.GetResponsesChannelOAuthStatus(cfgManager))
			apiGroup.POST("/responses/channels/:id/oauth/quota/refresh", handlers.RefreshResponsesChannelOAuthQuota(cfgManager))
			apiGroup.POST("/responses/channels/:id/oauth/quota/reset-credit", handlers.ResetResponsesChannelOAuthQuota(cfgManager))
			apiGroup.GET("/responses/channels/:id/models", handlers.FetchResponsesUpstreamModels(cfgManager))
			apiGroup.GET("/responses/channels/:id/test-mapping", handlers.TestResponsesCompositeMapping(cfgManager))

			apiGroup.GET("/gemini/channels", handlers.GetGeminiUpstreams(cfgManager))
			apiGroup.POST("/gemini/channels", handlers.AddGeminiUpstream(cfgManager))
			apiGroup.PUT("/gemini/channels/:id", handlers.UpdateGeminiUpstream(cfgManager, channelScheduler))
			apiGroup.DELETE("/gemini/channels/:id", handlers.DeleteGeminiUpstream(cfgManager, channelRateLimiter))
			apiGroup.POST("/gemini/channels/:id/keys", handlers.AddGeminiApiKey(cfgManager))
			apiGroup.DELETE("/gemini/channels/:id/keys/index/:keyIndex", handlers.DeleteGeminiApiKeyByIndex(cfgManager))
			apiGroup.POST("/gemini/channels/reorder", handlers.ReorderGeminiChannels(cfgManager))
			apiGroup.PATCH("/gemini/channels/:id/status", handlers.SetGeminiChannelStatus(cfgManager))
			apiGroup.GET("/gemini/channels/metrics", handlers.GetGeminiChannelMetrics(channelScheduler.GetGeminiMetricsManager(), cfgManager))
			apiGroup.GET("/gemini/channels/:id/models", handlers.FetchGeminiUpstreamModels(cfgManager))
			apiGroup.PUT("/gemini/loadbalance", handlers.UpdateGeminiLoadBalance(cfgManager))

			apiGroup.GET("/chat/channels", handlers.GetChatUpstreams(cfgManager))
			apiGroup.POST("/chat/channels", handlers.AddChatUpstream(cfgManager))
			apiGroup.PUT("/chat/channels/:id", handlers.UpdateChatUpstream(cfgManager, channelScheduler))
			apiGroup.DELETE("/chat/channels/:id", handlers.DeleteChatUpstream(cfgManager, channelRateLimiter))
			apiGroup.POST("/chat/channels/:id/keys", handlers.AddChatApiKey(cfgManager))
			apiGroup.DELETE("/chat/channels/:id/keys/index/:keyIndex", handlers.DeleteChatApiKeyByIndex(cfgManager))
			apiGroup.POST("/chat/channels/reorder", handlers.ReorderChatChannels(cfgManager))
			apiGroup.PATCH("/chat/channels/:id/status", handlers.SetChatChannelStatus(cfgManager))
			apiGroup.GET("/chat/channels/metrics", handlers.GetChatChannelMetrics(cfgManager, channelScheduler))
			apiGroup.GET("/chat/channels/:id/models", handlers.FetchChatUpstreamModels(cfgManager))
			apiGroup.PUT("/chat/loadbalance", handlers.SetChatLoadBalance(cfgManager))

			apiGroup.PUT("/loadbalance", handlers.UpdateLoadBalance(cfgManager))

			apiGroup.GET("/ping/:id", handlers.PingChannel(cfgManager))
			apiGroup.GET("/ping", handlers.PingAllChannels(cfgManager))

			if reqLogManager != nil {
				apiGroup.GET("/aliases", reqLogHandler.GetAliases)
				apiGroup.PUT("/aliases/:userId", reqLogHandler.SetAlias)
				apiGroup.DELETE("/aliases/:userId", reqLogHandler.DeleteAlias)
				apiGroup.POST("/aliases/import", reqLogHandler.ImportAliases)
			}

			if usageQuotaManager != nil {
				usageQuotaHandler := handlers.NewUsageQuotaHandler(usageQuotaManager, reqLogManager)
				apiGroup.GET("/channels/usage", usageQuotaHandler.GetAllChannelUsageQuotas)
				apiGroup.GET("/channels/:id/usage", usageQuotaHandler.GetChannelUsageQuota)
				apiGroup.POST("/channels/:id/usage/reset", usageQuotaHandler.ResetChannelUsageQuota)
				apiGroup.GET("/responses/channels/usage", usageQuotaHandler.GetAllResponsesChannelUsageQuotas)
				apiGroup.GET("/responses/channels/:id/usage", usageQuotaHandler.GetResponsesChannelUsageQuota)
				apiGroup.POST("/responses/channels/:id/usage/reset", usageQuotaHandler.ResetResponsesChannelUsageQuota)
				apiGroup.GET("/gemini/channels/usage", usageQuotaHandler.GetAllGeminiChannelUsageQuotas)
				apiGroup.GET("/gemini/channels/:id/usage", usageQuotaHandler.GetGeminiChannelUsageQuota)
				apiGroup.POST("/gemini/channels/:id/usage/reset", usageQuotaHandler.ResetGeminiChannelUsageQuota)
			}

			apiGroup.GET("/pricing", handlers.GetPricing())
			apiGroup.PUT("/pricing", handlers.UpdatePricing())
			apiGroup.PUT("/pricing/models", handlers.AddModelPricing())
			apiGroup.DELETE("/pricing/models", handlers.DeleteModelPricing())
			// Legacy routes for backward compatibility (model name in URL path)
			apiGroup.PUT("/pricing/models/:model", handlers.AddModelPricingLegacy())
			apiGroup.DELETE("/pricing/models/:model", handlers.DeleteModelPricingLegacy())
			apiGroup.POST("/pricing/reset", handlers.ResetPricingToDefault())
			apiGroup.POST("/pricing/refresh", handlers.RefreshPricing())
			apiGroup.PUT("/pricing/base-rate-only", handlers.SetBaseRateOnly())
			apiGroup.PUT("/pricing/model-policy", handlers.SetPricingModelPolicy())

			apiGroup.GET("/model-aliases", handlers.GetAliases())
			apiGroup.PUT("/model-aliases", handlers.UpdateAliases())
			apiGroup.POST("/model-aliases/reset", handlers.ResetAliasesToDefault())

			apiGroup.GET("/ratelimit", handlers.GetRateLimitConfig())
			apiGroup.PUT("/ratelimit", handlers.UpdateRateLimitConfig())
			apiGroup.POST("/ratelimit/reset", handlers.ResetRateLimitConfig())

			debugLogDeps := handlers.DebugLogConfigDeps{
				StatusProvider: func(ctx context.Context) requestlog.ArchiveWorkerStatus {
					if reqLogManager == nil {
						return requestlog.ArchiveWorkerStatus{}
					}
					return reqLogManager.GetArchiveWorkerStatus(ctx)
				},
				UserExists: func(ctx context.Context, userID string) (bool, error) {
					if webAuthService == nil {
						return false, nil
					}
					user, err := webAuthService.GetUserByID(ctx, userID)
					if err != nil {
						if errors.Is(err, webauth.ErrNotFound) {
							return false, nil
						}
						return false, err
					}
					return user != nil, nil
				},
			}
			apiGroup.GET("/config/debug-log", handlers.GetDebugLogConfigWithDeps(cfgManager, debugLogDeps))
			apiGroup.PUT("/config/debug-log", handlers.UpdateDebugLogConfigWithDeps(cfgManager, debugLogDeps))

			apiGroup.GET("/config/responses-websocket", handlers.GetResponsesWebSocketConfig(cfgManager))
			apiGroup.PUT("/config/responses-websocket", handlers.UpdateResponsesWebSocketConfig(cfgManager))

			apiGroup.GET("/config/user-agent", handlers.GetUserAgentConfig(cfgManager))
			apiGroup.PUT("/config/user-agent", handlers.UpdateUserAgentConfig(cfgManager))

			apiGroup.GET("/config/outbound-header-policy", handlers.GetOutboundHeaderPolicy(cfgManager))
			apiGroup.PUT("/config/outbound-header-policy", handlers.UpdateOutboundHeaderPolicy(cfgManager))

			apiGroup.GET("/config/failover", handlers.GetFailoverConfig(cfgManager))
			apiGroup.PUT("/config/failover", handlers.UpdateFailoverConfig(cfgManager))
			apiGroup.POST("/config/failover/reset", handlers.ResetFailoverConfig(cfgManager))

			apiGroup.POST("/config/backup", handlers.CreateBackup(cfgManager))
			apiGroup.GET("/config/backups", handlers.ListBackups())
			apiGroup.POST("/config/restore/:filename", handlers.RestoreBackup(cfgManager))
			apiGroup.DELETE("/config/backups/:filename", handlers.DeleteBackup())

			apiGroup.GET("/forward-proxy/config", handlers.GetForwardProxyConfig(fpServer, reqLogManager))
			apiGroup.PUT("/forward-proxy/config", handlers.UpdateForwardProxyConfig(fpServer))
			apiGroup.GET("/forward-proxy/ca-cert", handlers.DownloadForwardProxyCACert(fpServer))
			apiGroup.GET("/forward-proxy/discovery", handlers.GetForwardProxyDiscovery(fpServer))
			apiGroup.DELETE("/forward-proxy/discovery", handlers.ClearForwardProxyDiscovery(fpServer))
			apiGroup.GET("/forward-proxy/codex-usage", handlers.GetForwardProxyCodexUsage(fpServer, reqLogManager))
			apiGroup.POST("/forward-proxy/subscription-quota/hide", handlers.HideForwardProxySubscriptionAccount(reqLogManager))
			apiGroup.PUT("/forward-proxy/subscription-accounts/alias", handlers.SetForwardProxySubscriptionAlias(reqLogManager))
		}
	}

	v1Group := r.Group("/v1")
	middleware.UseProxyAuthAndCreditMiddleware(v1Group, envCfg, apiKeyManager, creditChecker)
	v1Group.Use(middleware.APIRateLimitMiddleware(apiRateLimiter))
	{
		v1Group.GET("/models", handlers.GetModels())
		// Gemini-compatible base path (for clients expecting /v1/models/{model}:{action})
		// Examples:
		//   POST /v1/models/gemini-2.0-flash:generateContent
		//   POST /v1/models/gemini-2.0-flash:streamGenerateContent?alt=sse
		v1Group.POST("/models/*action", handlers.GeminiHandlerWithAPIKey(envCfg, cfgManager, channelScheduler, reqLogManager, apiKeyManager, usageQuotaManager, failoverTracker, channelRateLimiter))
		v1Group.POST("/messages", handlers.ProxyHandlerWithAPIKey(envCfg, cfgManager, channelScheduler, reqLogManager, apiKeyManager, usageQuotaManager, failoverTracker, channelRateLimiter))
		v1Group.POST("/responses", handlers.ResponsesHandlerWithAPIKey(envCfg, cfgManager, sessionManager, channelScheduler, reqLogManager, apiKeyManager, usageQuotaManager, failoverTracker, channelRateLimiter, sessionGuard))
		v1Group.GET("/responses", handlers.ResponsesWebSocketHandler(envCfg, cfgManager, channelScheduler, reqLogManager, apiKeyManager, failoverTracker, channelRateLimiter, creditChecker, apiRateLimiter))
		v1Group.POST("/chat/completions", handlers.ChatCompletionsHandlerWithAPIKey(envCfg, cfgManager, channelScheduler, reqLogManager, apiKeyManager, failoverTracker, channelRateLimiter))

		// Gemini incoming endpoint (passthrough mode)
		// Route: POST /v1/gemini/models/{model}:{action}
		// Examples:
		//   POST /v1/gemini/models/gemini-2.0-flash:generateContent
		//   POST /v1/gemini/models/gemini-2.0-flash:streamGenerateContent?alt=sse
		geminiGroup := v1Group.Group("/gemini")
		{
			geminiGroup.POST("/models/*action", handlers.GeminiHandlerWithAPIKey(envCfg, cfgManager, channelScheduler, reqLogManager, apiKeyManager, usageQuotaManager, failoverTracker, channelRateLimiter))
		}
	}

	// Gemini-compatible base path (for clients expecting /v1beta/models/{model}:{action})
	v1betaGroup := r.Group("/v1beta")
	middleware.UseProxyAuthAndCreditMiddleware(v1betaGroup, envCfg, apiKeyManager, creditChecker)
	v1betaGroup.Use(middleware.APIRateLimitMiddleware(apiRateLimiter))
	{
		v1betaGroup.POST("/models/*action", handlers.GeminiHandlerWithAPIKey(envCfg, cfgManager, channelScheduler, reqLogManager, apiKeyManager, usageQuotaManager, failoverTracker, channelRateLimiter))
	}

	// Gemini-compatible alpha base path (for clients expecting /v1alpha/models/{model}:{action})
	v1alphaGroup := r.Group("/v1alpha")
	middleware.UseProxyAuthAndCreditMiddleware(v1alphaGroup, envCfg, apiKeyManager, creditChecker)
	v1alphaGroup.Use(middleware.APIRateLimitMiddleware(apiRateLimiter))
	{
		v1alphaGroup.POST("/models/*action", handlers.GeminiHandlerWithAPIKey(envCfg, cfgManager, channelScheduler, reqLogManager, apiKeyManager, usageQuotaManager, failoverTracker, channelRateLimiter))
	}

	if envCfg.EnableWebUI {
		handlers.ServeFrontend(r, frontendFS, envCfg.WebUITitle)
	} else {
		r.GET("/", func(c *gin.Context) {
			c.JSON(200, gin.H{
				"name":    "CC-Bridge",
				"mode":    "API Only",
				"version": "1.0.0",
				"endpoints": gin.H{
					"health": envCfg.HealthCheckPath,
					"proxy":  "/v1/messages",
					"config": "/admin/config/reload",
				},
				"message": "Web UI is disabled; this server is running in API-only mode",
			})
		})
	}

	addr := fmt.Sprintf(":%d", envCfg.Port)
	fmt.Printf("\n🚀 CC-Bridge server started\n")
	fmt.Printf("📌 Version: %s\n", Version)
	if BuildTime != "unknown" {
		fmt.Printf("🕐 Build time: %s\n", BuildTime)
	}
	if GitCommit != "unknown" {
		fmt.Printf("🔖 Git commit: %s\n", GitCommit)
	}
	fmt.Printf("🌐 Management UI: http://localhost:%d\n", envCfg.Port)
	fmt.Printf("📍 API URL: http://localhost:%d/v1\n", envCfg.Port)
	fmt.Printf("📋 Claude Messages: POST /v1/messages\n")
	fmt.Printf("📋 Codex Responses: POST /v1/responses\n")
	fmt.Printf("💚 Health check: GET %s\n", envCfg.HealthCheckPath)
	fmt.Printf("📊 Environment: %s\n", envCfg.Env)
	if fpServer != nil {
		switch {
		case !fpServer.IsForwardingEnabled():
			fmt.Printf("🔀 Forward Proxy: switched off in the forward proxy settings (no port bound)\n")
		case fpServer.IsEnabled():
			fmt.Printf("🔀 Forward Proxy: http://localhost:%d (MITM intercept enabled)\n", envCfg.ForwardProxyPort)
		default:
			fmt.Printf("🔀 Forward Proxy: http://localhost:%d (forwarding only, intercept disabled)\n", envCfg.ForwardProxyPort)
		}
	}
	if envCfg.ProxyAccessKey == "your-proxy-access-key" {
		fmt.Printf("🔑 Access key: your-proxy-access-key (default value; change it via .env)\n")
	}
	fmt.Printf("\n")

	srv := &http.Server{
		Addr:    addr,
		Handler: r,
		// Omit WriteTimeout so SSE and streaming responses stay intact.
	}

	if err := serveWithGracefulShutdown(rootCtx, srv, 10*time.Second, func(shutdownCtx context.Context) {
		stopSignals()
		if reqLogManager != nil {
			reqLogManager.StopListener()
			reqLogManager.CloseArchive(shutdownCtx)
		}
	}); err != nil {
		log.Fatalf("server shutdown failed: %v", err)
	}
}

func registerPortalAPIKeyRoutes(group *gin.RouterGroup, apiKeyManager *apikey.Manager, webAuthService *webauth.Service) {
	if apiKeyManager == nil {
		return
	}

	apiKeyHandler := handlers.NewAPIKeyHandlerWithOwnerResolver(apiKeyManager, func(ctx context.Context, userID string) (*webauth.User, error) {
		return webAuthService.GetUserByID(ctx, userID)
	})

	keyGroup := group.Group("/keys")
	keyGroup.Use(middleware.RequireCSRF(webAuthService))
	keyGroup.GET("", apiKeyHandler.ListKeys)
	keyGroup.POST("", apiKeyHandler.CreateKey)
	keyGroup.GET("/:id", apiKeyHandler.GetKey)
	keyGroup.PUT("/:id", apiKeyHandler.UpdateKey)
	keyGroup.DELETE("/:id", apiKeyHandler.DeleteKey)
	keyGroup.POST("/:id/rotate", apiKeyHandler.RotateKey)
	keyGroup.POST("/:id/enable", apiKeyHandler.EnableKey)
	keyGroup.POST("/:id/disable", apiKeyHandler.DisableKey)
	keyGroup.POST("/:id/revoke", apiKeyHandler.RevokeKey)
}

// fpConfigAdapter adapts config.ConfigManager to forwardproxy.ConfigProvider.
type fpConfigAdapter struct {
	cm *config.ConfigManager
}

func (a *fpConfigAdapter) IsDebugLogEnabled() bool {
	return a.cm.GetDebugLogConfig().Enabled
}

func (a *fpConfigAdapter) GetDebugLogMaxBodySize() int {
	cfg := a.cm.GetDebugLogConfig()
	return cfg.GetMaxBodySize()
}

func (a *fpConfigAdapter) GetOutboundHeaderPolicy() utils.OutboundHeaderPolicy {
	return a.cm.GetOutboundHeaderPolicy()
}

func seedRecentCallMetricsFromLogs(reqLogManager *requestlog.Manager, channelScheduler *scheduler.ChannelScheduler, cfgManager *config.ConfigManager, onlyFillEmpty bool) {
	if reqLogManager == nil || channelScheduler == nil {
		return
	}

	recentCalls, err := reqLogManager.GetRecentChannelCalls(20)
	if err != nil {
		log.Printf("⚠️ failed to restore recent API call slots: %v", err)
		return
	}
	if len(recentCalls) == 0 {
		return
	}

	messagesSeed := make(map[int][]metrics.RecentCall)
	responsesSeed := make(map[int][]metrics.RecentCall)
	geminiSeed := make(map[int][]metrics.RecentCall)
	chatSeed := make(map[int][]metrics.RecentCall)
	uidRemapped := 0
	nameRemapped := 0

	var cfg config.Config
	var messagesUpstreams []config.UpstreamConfig
	var responsesUpstreams []config.UpstreamConfig
	var geminiUpstreams []config.UpstreamConfig
	var chatUpstreams []config.UpstreamConfig
	var messagesIDToIndex map[string]int
	var responsesIDToIndex map[string]int
	var geminiIDToIndex map[string]int
	var chatIDToIndex map[string]int
	var messagesNameToIndex map[string]int
	var responsesNameToIndex map[string]int
	var geminiNameToIndex map[string]int
	var chatNameToIndex map[string]int
	messagesCount := 0
	responsesCount := 0
	geminiCount := 0
	chatCount := 0
	if cfgManager != nil {
		cfg = cfgManager.GetConfig()
		messagesUpstreams = cfg.Upstream
		responsesUpstreams = cfg.ResponsesUpstream
		geminiUpstreams = cfg.GeminiUpstream
		chatUpstreams = cfg.ChatUpstream
		messagesIDToIndex = buildChannelIDIndex(messagesUpstreams)
		responsesIDToIndex = buildChannelIDIndex(responsesUpstreams)
		geminiIDToIndex = buildChannelIDIndex(geminiUpstreams)
		chatIDToIndex = buildChannelIDIndex(chatUpstreams)
		messagesNameToIndex = buildUniqueChannelNameIndex(messagesUpstreams)
		responsesNameToIndex = buildUniqueChannelNameIndex(responsesUpstreams)
		geminiNameToIndex = buildUniqueChannelNameIndex(geminiUpstreams)
		chatNameToIndex = buildUniqueChannelNameIndex(chatUpstreams)
		messagesCount = len(messagesUpstreams)
		responsesCount = len(responsesUpstreams)
		geminiCount = len(geminiUpstreams)
		chatCount = len(chatUpstreams)
	}

	for _, call := range recentCalls {
		targetIndex := -1
		mappedBy := ""
		switch call.Endpoint {
		case "/v1/messages":
			targetIndex, mappedBy = resolveSeedTargetIndex(call.ChannelUID, call.ChannelID, call.ChannelName, messagesIDToIndex, messagesNameToIndex, messagesCount)
		case "/v1/responses":
			targetIndex, mappedBy = resolveSeedTargetIndex(call.ChannelUID, call.ChannelID, call.ChannelName, responsesIDToIndex, responsesNameToIndex, responsesCount)
		case "/v1/gemini":
			targetIndex, mappedBy = resolveSeedTargetIndex(call.ChannelUID, call.ChannelID, call.ChannelName, geminiIDToIndex, geminiNameToIndex, geminiCount)
		case "/v1/chat/completions":
			targetIndex, mappedBy = resolveSeedTargetIndex(call.ChannelUID, call.ChannelID, call.ChannelName, chatIDToIndex, chatNameToIndex, chatCount)
		}
		if targetIndex < 0 {
			continue
		}
		if targetIndex != call.ChannelID {
			if mappedBy == "uid" {
				uidRemapped++
			} else if mappedBy == "name" {
				nameRemapped++
			}
		}

		restored := metrics.RecentCall{
			Success:     call.Success,
			StatusCode:  call.HTTPStatus,
			Timestamp:   call.Timestamp,
			Model:       call.Model,
			ChannelName: call.ChannelName,
		}
		if mappedBy == "uid" || mappedBy == "name" {
			switch call.Endpoint {
			case "/v1/messages":
				if targetIndex >= 0 && targetIndex < len(messagesUpstreams) {
					restored.ChannelName = strings.TrimSpace(messagesUpstreams[targetIndex].Name)
				}
			case "/v1/responses":
				if targetIndex >= 0 && targetIndex < len(responsesUpstreams) {
					restored.ChannelName = strings.TrimSpace(responsesUpstreams[targetIndex].Name)
				}
			case "/v1/gemini":
				if targetIndex >= 0 && targetIndex < len(geminiUpstreams) {
					restored.ChannelName = strings.TrimSpace(geminiUpstreams[targetIndex].Name)
				}
			case "/v1/chat/completions":
				if targetIndex >= 0 && targetIndex < len(chatUpstreams) {
					restored.ChannelName = strings.TrimSpace(chatUpstreams[targetIndex].Name)
				}
			}
		}
		switch call.Endpoint {
		case "/v1/messages":
			messagesSeed[targetIndex] = append(messagesSeed[targetIndex], restored)
		case "/v1/responses":
			responsesSeed[targetIndex] = append(responsesSeed[targetIndex], restored)
		case "/v1/gemini":
			geminiSeed[targetIndex] = append(geminiSeed[targetIndex], restored)
		case "/v1/chat/completions":
			chatSeed[targetIndex] = append(chatSeed[targetIndex], restored)
		}
	}

	seedMetrics := func(manager *metrics.MetricsManager, upstreams []config.UpstreamConfig, data map[int][]metrics.RecentCall) int {
		seeded := 0
		for channelIndex, calls := range data {
			if onlyFillEmpty {
				existing := manager.GetMetrics(channelIndex)
				if existing != nil && len(existing.RecentCalls) > 0 {
					continue
				}
			}
			channelUID := ""
			channelName := ""
			if channelIndex >= 0 && channelIndex < len(upstreams) {
				channelUID = strings.TrimSpace(upstreams[channelIndex].ID)
				channelName = strings.TrimSpace(upstreams[channelIndex].Name)
			}
			manager.SeedRecentCallsByIdentity(channelIndex, channelUID, channelName, calls)
			seeded++
		}
		return seeded
	}

	messagesSeeded := seedMetrics(channelScheduler.GetMessagesMetricsManager(), messagesUpstreams, messagesSeed)
	responsesSeeded := seedMetrics(channelScheduler.GetResponsesMetricsManager(), responsesUpstreams, responsesSeed)
	geminiSeeded := seedMetrics(channelScheduler.GetGeminiMetricsManager(), geminiUpstreams, geminiSeed)
	chatSeeded := seedMetrics(channelScheduler.GetChatMetricsManager(), chatUpstreams, chatSeed)

	if messagesSeeded > 0 || responsesSeeded > 0 || geminiSeeded > 0 || chatSeeded > 0 {
		log.Printf("✅ restored recent API call slots (messages: %d, responses: %d, gemini: %d, chat: %d)",
			messagesSeeded, responsesSeeded, geminiSeeded, chatSeeded)
		if uidRemapped > 0 || nameRemapped > 0 {
			log.Printf("🔁 recent API call slot remapping complete (by channelUid: %d, by channelName: %d)", uidRemapped, nameRemapped)
		}
	}
}

func buildChannelIDIndex(upstreams []config.UpstreamConfig) map[string]int {
	idToIndex := make(map[string]int, len(upstreams))
	for i, up := range upstreams {
		channelID := strings.TrimSpace(up.ID)
		if channelID == "" {
			continue
		}
		idToIndex[channelID] = i
	}
	return idToIndex
}

func buildUniqueChannelNameIndex(upstreams []config.UpstreamConfig) map[string]int {
	nameCount := make(map[string]int, len(upstreams))
	for _, up := range upstreams {
		name := strings.ToLower(strings.TrimSpace(up.Name))
		if name == "" {
			continue
		}
		nameCount[name]++
	}

	nameToIndex := make(map[string]int, len(upstreams))
	for i, up := range upstreams {
		name := strings.ToLower(strings.TrimSpace(up.Name))
		if name == "" || nameCount[name] != 1 {
			continue
		}
		nameToIndex[name] = i
	}
	return nameToIndex
}

// resolveSeedTargetIndex resolves historical channel index to current config index.
// It prefers stable channel UID, then unique channel name.
// Index fallback is intentionally disabled to avoid cross-channel pollution after reorder/rename.
// Returns (index, mappedBy) where mappedBy is one of: "uid", "name", "".
func resolveSeedTargetIndex(channelUID string, channelID int, channelName string, idToIndex map[string]int, nameToIndex map[string]int, channelCount int) (int, string) {
	uid := strings.TrimSpace(channelUID)
	if uid != "" {
		if idx, ok := idToIndex[uid]; ok {
			return idx, "uid"
		}
	}

	name := strings.ToLower(strings.TrimSpace(channelName))
	if name != "" {
		if idx, ok := nameToIndex[name]; ok {
			return idx, "name"
		}
	}
	return -1, ""
}
