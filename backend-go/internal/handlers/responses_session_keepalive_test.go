package handlers

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/degradecheck"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gin-gonic/gin"
)

func TestSessionKeepAlive(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setProbeTestPricing(t)
	session := func(name string) degradecheck.Session { return degradecheck.Session{ID: "id", CacheKey: name} }
	tests := []struct {
		name    string
		change  func(upstream *config.UpstreamConfig, pool *sessionPool)
		healthy bool
		probes  []string
		left    int // sessions after it
	}{
		{"checks the two used last", nil, true, []string{"id/spare", "id/used"}, 3},
		{"drops a session that fails twice", nil, false, []string{"id/spare", "id/spare", "id/used", "id/used"}, 1},
		{"waits for 30 minutes", func(_ *config.UpstreamConfig, pool *sessionPool) {
			pool.sessions[session("used")].checkedAt = time.Now().Add(-28 * time.Minute)
		}, true, []string{"id/spare"}, 3},
		{"leaves a session with a running request alone", func(_ *config.UpstreamConfig, pool *sessionPool) {
			pool.sessions[session("used")].inFlight = 1
		}, true, []string{"id/spare"}, 3},
		{"stops 3 hours after the last request", func(_ *config.UpstreamConfig, pool *sessionPool) { pool.usedAt = time.Now().Add(-181 * time.Minute) }, true, nil, 3},
		{"stops with the detection", func(u *config.UpstreamConfig, _ *sessionPool) { u.DegradeCheck.Enabled = false }, true, nil, 3},
		{"stops when the model is no longer checked", func(u *config.UpstreamConfig, _ *sessionPool) { u.DegradeCheck.Rules[0].Model = "other" }, true, nil, 3},
		{"stops when the key is gone", func(u *config.UpstreamConfig, _ *sessionPool) { u.APIKeys = []string{"new"} }, true, nil, 3},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			u := newSessionUpstream(t, func(_, key string) (bool, string) { return tt.healthy, key })
			upstream := config.UpstreamConfig{ID: "a", Name: "on", BaseURL: u.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk"},
				DegradeCheck: &config.DegradeCheck{Enabled: true, CheckMinutes: 5, SearchLimit: 8, Rules: []config.DegradeCheckRule{{Model: "gpt-6.3-astra"}}}}
			logs := newTestRequestLogManager(t)
			guard, now := NewSessionGuard(), time.Now()
			prober := &sessionProber{envCfg: &config.EnvConfig{RequestTimeout: 30000}, cfgManager: newTestConfigManagerWithConfig(t, config.Config{}), reqLogManager: logs,
				upstream: &upstream, apiKey: "sk", model: "gpt-6.3-astra", client: httptest.NewRequest(http.MethodPost, "/v1/responses", nil)}
			pool := guard.pool(prober)
			pool.prober, pool.usedAt = prober, now.Add(-35*time.Minute)
			for name, age := range map[string]time.Duration{"used": 40 * time.Minute, "spare": 31 * time.Minute, "other": 45 * time.Minute} {
				pool.sessions[session(name)] = &checkedSession{account: name, checkedAt: now.Add(-age)}
			}
			pool.clients["one"] = &sessionUse{session: session("used"), at: now.Add(-35 * time.Minute)}
			if tt.change != nil {
				tt.change(&upstream, pool)
			}

			guard.checkIdle([]config.UpstreamConfig{upstream}, now)
			eventually(t, "the checks to end", func() bool {
				guard.mu.Lock()
				defer guard.mu.Unlock()
				for _, s := range pool.sessions {
					if s.check != nil {
						return false
					}
				}
				return true
			})
			probes := u.sent(true)
			slices.Sort(probes)
			if !slices.Equal(probes, tt.probes) && len(probes)+len(tt.probes) > 0 {
				t.Errorf("probed %q, want %q", probes, tt.probes)
			}
			if len(pool.sessions) != tt.left {
				t.Errorf("%d sessions left, want %d", len(pool.sessions), tt.left)
			}
			recent, err := logs.GetRecent(&requestlog.RequestLogFilter{Limit: 10})
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range recent.Requests {
				if row.ClientID != "cc-bridge" || row.FailoverInfo != "session keep-alive" || row.Price == 0 || row.ChannelName != "on" || row.APIKeyID != nil {
					t.Errorf("logged %+v", row)
				}
			}
			if !tt.healthy {
				return // the third session takes the place of a dropped one
			}
			guard.checkIdle([]config.UpstreamConfig{upstream}, now.Add(time.Minute))
			time.Sleep(20 * time.Millisecond)
			if again := u.sent(true); len(again) != len(probes) {
				t.Errorf("checked again after a minute: %q", again)
			}
		})
	}
}
