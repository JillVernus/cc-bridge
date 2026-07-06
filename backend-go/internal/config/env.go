package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type EnvConfig struct {
	Port                 int
	Env                  string
	EnableWebUI          bool
	WebUITitle           string
	ProxyAccessKey       string
	LoadBalanceStrategy  string
	LogLevel             string
	EnableRequestLogs    bool
	EnableResponseLogs   bool
	RequestTimeout       int
	MaxConcurrentReqs    int
	MaxRequestBodyMB     int
	EnableCORS           bool
	CORSOrigin           string
	EnableRateLimit      bool
	RateLimitWindow      int
	RateLimitMaxRequests int
	HealthCheckEnabled   bool
	HealthCheckPath      string
	LogDir               string
	LogFile              string
	LogMaxSize           int
	LogMaxBackups        int
	LogMaxAge            int
	LogCompress          bool
	LogToConsole         bool
	TrustedProxies       []string
	StorageBackend       string // "json" (default) or "database"
	DatabaseType         string // "sqlite" or "postgresql"
	DatabaseURL          string // SQLite path or PostgreSQL connection string
	ConfigPollInterval   int    // Config polling interval in seconds (for database backend)
	SkipMigration        bool   // Skip data migration checks on startup (for faster restarts)
	AdminUsername        string
	AdminPassword        string
	AdminReset           bool
	AllowInsecureWebUI   bool
	// Forward proxy configuration
	ForwardProxyEnabled          bool     // FORWARD_PROXY_ENABLED, default: true (set "false" to disable)
	ForwardProxyPort             int      // FORWARD_PROXY_PORT, default: 3001
	ForwardProxyBindAddress      string   // FORWARD_PROXY_BIND, default: "0.0.0.0"
	ForwardProxyInterceptDomains []string // FORWARD_PROXY_INTERCEPT_DOMAINS, default: "api.anthropic.com"
	ForwardProxyCertDir          string   // FORWARD_PROXY_CERT_DIR, default: ".config/certs"
}

func NewEnvConfig() *EnvConfig {
	env := getEnv("ENV", "")
	if env == "" {
		env = getEnv("NODE_ENV", "development")
	}

	trustedProxies := parseTrustedProxies(getEnv("TRUSTED_PROXIES", ""))

	return &EnvConfig{
		Port:                 getEnvAsInt("PORT", 3000),
		Env:                  env,
		EnableWebUI:          getEnv("ENABLE_WEB_UI", "true") != "false",
		WebUITitle:           getEnv("WEB_UI_TITLE", "CC-Bridge"),
		ProxyAccessKey:       getEnv("PROXY_ACCESS_KEY", "your-proxy-access-key"),
		LoadBalanceStrategy:  getEnv("LOAD_BALANCE_STRATEGY", "failover"),
		LogLevel:             getEnv("LOG_LEVEL", "info"),
		EnableRequestLogs:    getEnv("ENABLE_REQUEST_LOGS", "true") != "false",
		EnableResponseLogs:   getEnv("ENABLE_RESPONSE_LOGS", "true") != "false",
		RequestTimeout:       getEnvAsInt("REQUEST_TIMEOUT", 300000),
		MaxConcurrentReqs:    getEnvAsInt("MAX_CONCURRENT_REQUESTS", 100),
		MaxRequestBodyMB:     getEnvAsInt("MAX_REQUEST_BODY_MB", 20),
		EnableCORS:           getEnv("ENABLE_CORS", "true") != "false",
		CORSOrigin:           getEnv("CORS_ORIGIN", ""),
		EnableRateLimit:      getEnv("ENABLE_RATE_LIMIT", "true") != "false",
		RateLimitWindow:      getEnvAsInt("RATE_LIMIT_WINDOW", 60000),
		RateLimitMaxRequests: getEnvAsInt("RATE_LIMIT_MAX_REQUESTS", 100),
		HealthCheckEnabled:   getEnv("HEALTH_CHECK_ENABLED", "true") != "false",
		HealthCheckPath:      getEnv("HEALTH_CHECK_PATH", "/health"),
		LogDir:               getEnv("LOG_DIR", "logs"),
		LogFile:              getEnv("LOG_FILE", "app.log"),
		LogMaxSize:           getEnvAsInt("LOG_MAX_SIZE", 100),
		LogMaxBackups:        getEnvAsInt("LOG_MAX_BACKUPS", 10),
		LogMaxAge:            getEnvAsInt("LOG_MAX_AGE", 30),
		LogCompress:          getEnv("LOG_COMPRESS", "true") != "false",
		LogToConsole:         getEnv("LOG_TO_CONSOLE", "true") != "false",
		TrustedProxies:       trustedProxies,
		StorageBackend:       getEnv("STORAGE_BACKEND", "json"),           // "json" or "database"
		DatabaseType:         getEnv("DATABASE_TYPE", "sqlite"),           // "sqlite" or "postgresql"
		DatabaseURL:          getEnv("DATABASE_URL", ""),                  // Connection string
		ConfigPollInterval:   getEnvAsInt("CONFIG_POLL_INTERVAL", 5),      // seconds
		SkipMigration:        getEnv("SKIP_MIGRATION", "false") == "true", // Skip migration checks
		AdminUsername:        strings.TrimSpace(getEnv("CC_BRIDGE_ADMIN_USERNAME", "")),
		AdminPassword:        getEnv("CC_BRIDGE_ADMIN_PASSWORD", ""),
		AdminReset:           getEnv("CC_BRIDGE_ADMIN_RESET", "false") == "true",
		AllowInsecureWebUI:   getEnv("ALLOW_INSECURE_WEB_UI", "false") == "true",
		// Forward proxy configuration
		ForwardProxyEnabled:          getEnv("FORWARD_PROXY_ENABLED", "true") != "false",
		ForwardProxyPort:             getEnvAsInt("FORWARD_PROXY_PORT", 3001),
		ForwardProxyBindAddress:      getEnv("FORWARD_PROXY_BIND", "0.0.0.0"),
		ForwardProxyInterceptDomains: parseCommaSeparated(getEnv("FORWARD_PROXY_INTERCEPT_DOMAINS", "api.anthropic.com")),
		ForwardProxyCertDir:          getEnv("FORWARD_PROXY_CERT_DIR", ".config/certs"),
	}
}

func (c *EnvConfig) IsDevelopment() bool {
	return c.Env == "development"
}

func (c *EnvConfig) IsProduction() bool {
	return c.Env == "production"
}

func (c *EnvConfig) ValidateProductionSafety() error {
	if c == nil {
		return nil
	}
	if !c.EnableWebUI || c.IsProduction() || c.AllowInsecureWebUI {
		return nil
	}
	return fmt.Errorf("web UI requires ENV=production for public-safe cookies, proxy trust, and CORS behavior; set ALLOW_INSECURE_WEB_UI=true only for local development")
}

// UseDatabaseStorage returns true if database storage backend is enabled
func (c *EnvConfig) UseDatabaseStorage() bool {
	return c.StorageBackend == "database"
}

// UseJSONStorage returns true if JSON file storage backend is enabled (default)
func (c *EnvConfig) UseJSONStorage() bool {
	return c.StorageBackend != "database"
}

func (c *EnvConfig) ShouldLog(level string) bool {
	levels := map[string]int{
		"error": 0,
		"warn":  1,
		"info":  2,
		"debug": 3,
	}

	currentLevel, ok := levels[c.LogLevel]
	if !ok {
		currentLevel = 2
	}

	requestLevel, ok := levels[level]
	if !ok {
		return false
	}

	return requestLevel <= currentLevel
}

func getEnv(key, defaultValue string) string {
	if value := os.Getenv(key); value != "" {
		return value
	}
	return defaultValue
}

func getEnvAsInt(key string, defaultValue int) int {
	if value := os.Getenv(key); value != "" {
		if intValue, err := strconv.Atoi(value); err == nil {
			return intValue
		}
	}
	return defaultValue
}

func parseTrustedProxies(value string) []string {
	if value == "" {
		return nil
	}

	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}

	if len(result) == 0 {
		return nil
	}
	return result
}

// parseCommaSeparated parses a comma-separated string into a slice of trimmed non-empty strings.
func parseCommaSeparated(value string) []string {
	if value == "" {
		return nil
	}
	parts := strings.Split(value, ",")
	result := make([]string, 0, len(parts))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed != "" {
			result = append(result, trimmed)
		}
	}
	if len(result) == 0 {
		return nil
	}
	return result
}
