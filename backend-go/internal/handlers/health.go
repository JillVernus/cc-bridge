package handlers

import (
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gin-gonic/gin"
)

func HealthCheck() gin.HandlerFunc {
	return func(c *gin.Context) {
		c.JSON(200, gin.H{
			"status": "healthy",
		})
	}
}

func HealthCheckDetailed(envCfg *config.EnvConfig, cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := cfgManager.GetConfig()

		healthData := gin.H{
			"status":    "healthy",
			"timestamp": time.Now().Format(time.RFC3339),
			"uptime":    time.Since(startTime).Seconds(),
			"mode":      envCfg.Env,
			"version":   getVersion(),
			"config": gin.H{
				"upstreamCount":          len(cfg.Upstream),
				"responsesUpstreamCount": len(cfg.ResponsesUpstream),
				"loadBalance":            cfg.LoadBalance,
				"responsesLoadBalance":   cfg.ResponsesLoadBalance,
			},
		}

		c.JSON(200, healthData)
	}
}

func getVersion() gin.H {
	return gin.H{
		"version":   getVersionString(),
		"buildTime": getBuildTime(),
		"gitCommit": getGitCommit(),
	}
}

var (
	versionString = "v0.0.0-dev"
	buildTime     = "unknown"
	gitCommit     = "unknown"
)

func getVersionString() string { return versionString }
func getBuildTime() string     { return buildTime }
func getGitCommit() string     { return gitCommit }

func SetVersionInfo(version, build, commit string) {
	versionString = version
	buildTime = build
	gitCommit = commit
}

func ReloadConfig(cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		if err := cfgManager.ReloadConfig(); err != nil {
			c.JSON(500, gin.H{
				"status":    "error",
				"message":   "Config reload failed",
				"error":     err.Error(),
				"timestamp": time.Now().Format(time.RFC3339),
			})
			return
		}

		config := cfgManager.GetConfig()
		c.JSON(200, gin.H{
			"status":    "success",
			"message":   "Config reloaded",
			"timestamp": time.Now().Format(time.RFC3339),
			"config": gin.H{
				"upstreamCount":        len(config.Upstream),
				"loadBalance":          config.LoadBalance,
				"responsesLoadBalance": config.ResponsesLoadBalance,
			},
		})
	}
}

func DevInfo(envCfg *config.EnvConfig, cfgManager *config.ConfigManager) gin.HandlerFunc {
	return func(c *gin.Context) {
		cfg := cfgManager.GetConfig()

		c.JSON(200, gin.H{
			"status":    "development",
			"timestamp": time.Now().Format(time.RFC3339),
			"config": gin.H{
				"upstreamCount":          len(cfg.Upstream),
				"responsesUpstreamCount": len(cfg.ResponsesUpstream),
				"loadBalance":            cfg.LoadBalance,
				"responsesLoadBalance":   cfg.ResponsesLoadBalance,
			},
			"environment": gin.H{
				"env":             envCfg.Env,
				"port":            envCfg.Port,
				"enableWebUI":     envCfg.EnableWebUI,
				"enableCORS":      envCfg.EnableCORS,
				"enableRateLimit": envCfg.EnableRateLimit,
				"logLevel":        envCfg.LogLevel,
			},
		})
	}
}

var startTime = time.Now()
