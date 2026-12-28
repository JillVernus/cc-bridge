package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/degradecheck"
	"github.com/gin-gonic/gin"
)

func TestGetCheckedSessions(t *testing.T) {
	gin.SetMode(gin.TestMode)
	upstream := func(id string, enabled bool) config.UpstreamConfig {
		return config.UpstreamConfig{ID: id, Name: "name-" + id, BaseURL: "http://localhost", ServiceType: "responses", Status: "active", APIKeys: []string{"sk"},
			DegradeCheck: &config.DegradeCheck{Enabled: enabled, CheckMinutes: 5, Rules: []config.DegradeCheckRule{{Model: "m"}}}}
	}
	cfgManager := newTestConfigManagerWithConfig(t, config.Config{ResponsesUpstream: []config.UpstreamConfig{upstream("a", true), upstream("off", false), upstream("idle", true)}})
	now := time.Now()
	guard := NewSessionGuard()
	session := func(key string) degradecheck.Session { return degradecheck.Session{ID: "id", CacheKey: key} }
	for _, channel := range []string{"a", "off"} {
		pool := guard.pool(&sessionProber{upstream: &config.UpstreamConfig{ID: channel}, model: "m", apiKey: "sk"})
		pool.sessions[session("spare")] = &checkedSession{account: "acc-spare", checkedAt: now.Add(-20 * time.Minute)}
		pool.sessions[session("used")] = &checkedSession{account: "acc-used", served: "acc-used", checkedAt: now.Add(-2 * time.Minute)}
		pool.sessions[session("moved")] = &checkedSession{account: "acc-old", served: "acc-new", checkedAt: now.Add(-3 * time.Minute)}
		pool.sessions[session("old")] = &checkedSession{account: "acc-x", checkedAt: now.Add(-2 * time.Hour)}
		for client, key := range map[string]int64{"one": 0, "two": 7, "three": 7} {
			pool.clients[client] = &sessionUse{session: session("used"), at: now.Add(-time.Minute), apiKeyID: key}
		}
		pool.clients["gone"] = &sessionUse{session: session("spare"), at: now.Add(-15 * time.Minute)}
		pool.search = &sessionSearch{}
	}

	router := gin.New()
	router.GET("/", GetCheckedSessions(cfgManager, guard))
	w := httptest.NewRecorder()
	router.ServeHTTP(w, httptest.NewRequest(http.MethodGet, "/", nil))
	var got struct{ Channels []checkedSessionsChannel }
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Channels) != 2 || got.Channels[0].Name != "name-a" || !got.Channels[0].Searching || got.Channels[1].Name != "name-idle" || got.Channels[1].Sessions == nil {
		t.Fatalf("got %s", w.Body)
	}
	near := func(got int, want time.Duration) bool {
		return got <= int(want.Seconds()) && got >= int(want.Seconds())-5
	}
	want := []struct {
		account         string
		conversations   int
		next, expiresIn time.Duration
	}{
		{"acc-used", 3, 3 * time.Minute, 58 * time.Minute},
		{"acc-old", 0, 0, 57 * time.Minute},
		{"acc-spare", 0, 0, 40 * time.Minute},
	}
	sessions := got.Channels[0].Sessions
	if len(sessions) != len(want) {
		t.Fatalf("got %+v", sessions)
	}
	if used, spare := sessions[0].UsedBy, sessions[2].UsedBy; !slices.Equal(used, []sessionUserView{{7, 2}, {0, 1}}) || spare == nil || len(spare) != 0 {
		t.Errorf("used by %+v, the spare by %+v", used, spare)
	}
	for i, w := range want {
		if s := sessions[i]; s.Account != w.account || s.Conversations != w.conversations || !near(s.NextCheckIn, w.next) && s.NextCheckIn != 0 || w.next > 0 && s.NextCheckIn == 0 || !near(s.ExpiresIn, w.expiresIn) {
			t.Errorf("session %d: %+v, want %+v", i, s, w)
		}
	}
}
