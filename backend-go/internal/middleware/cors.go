package middleware

import (
	"net/url"
	"strings"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gin-gonic/gin"
)

func CORSMiddleware(envCfg *config.EnvConfig) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !envCfg.EnableCORS {
			if c.Request.Method == "OPTIONS" {
				c.AbortWithStatus(204)
				return
			}
			c.Next()
			return
		}

		origin := c.GetHeader("Origin")

		if origin != "" {
			if allowedOrigin, credentialed := AllowedCORSOrigin(envCfg, origin); allowedOrigin != "" {
				c.Header("Access-Control-Allow-Origin", allowedOrigin)
				if allowedOrigin != "*" {
					c.Header("Vary", "Origin")
				}
				if credentialed {
					c.Header("Access-Control-Allow-Credentials", "true")
				}
			}
		}

		c.Header("Access-Control-Allow-Methods", "GET, POST, PUT, PATCH, DELETE, OPTIONS")
		c.Header("Access-Control-Allow-Headers", "Content-Type, Authorization, X-CSRF-Token, x-api-key, x-goog-api-key")

		if c.Request.Method == "OPTIONS" {
			c.AbortWithStatus(204)
			return
		}

		c.Next()
	}
}

func AllowedCORSOrigin(envCfg *config.EnvConfig, origin string) (string, bool) {
	if envCfg == nil || !envCfg.EnableCORS || strings.TrimSpace(origin) == "" {
		return "", false
	}
	if envCfg.IsDevelopment() {
		if isAllowedDevOrigin(origin) {
			return origin, true
		}
		return "", false
	}

	corsOrigin := strings.TrimSpace(envCfg.CORSOrigin)
	if corsOrigin == "*" {
		return "*", false
	}
	for _, part := range strings.Split(corsOrigin, ",") {
		if strings.TrimSpace(part) == origin {
			return origin, true
		}
	}
	return "", false
}

func isAllowedDevOrigin(origin string) bool {
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return false
	}

	switch u.Hostname() {
	case "localhost", "127.0.0.1", "::1":
		return true
	default:
		return false
	}
}
