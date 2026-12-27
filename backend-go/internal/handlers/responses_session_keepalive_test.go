package handlers

import (
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gin-gonic/gin"
)

func TestSessionKeepAlive(t *testing.T) {
	gin.SetMode(gin.TestMode)
	setProbeTestPricing(t)
	u := newSessionUpstream(t, func(id, key string) (bool, string) { return true, id + key })
	upstream := func(id, name string, check config.DegradeCheck) config.UpstreamConfig {
		check.Rules = []config.DegradeCheckRule{{Model: "gpt-6.3-astra"}}
		return config.UpstreamConfig{ID: id, Name: name, BaseURL: u.URL, ServiceType: "responses", Status: "active", APIKeys: []string{"sk"}, DegradeCheck: &check}
	}
	logs := newTestRequestLogManager(t)
	k := &SessionKeepAlive{EnvCfg: &config.EnvConfig{RequestTimeout: 30000}, ReqLogManager: logs, CfgManager: newTestConfigManagerWithConfig(t, config.Config{ResponsesUpstream: []config.UpstreamConfig{
		upstream("a", "on", config.DegradeCheck{Enabled: true}),
		upstream("b", "off", config.DegradeCheck{}),
	}})}
	now := time.Now()
	add := func(channel, session, account string, age time.Duration) {
		t.Helper()
		row := &requestlog.RequestLog{InitialTime: now.Add(-age), Type: "responses", ProviderName: channel, Model: "gpt-6.3-astra", Endpoint: "/v1/responses", ChannelName: channel}
		if err := logs.Add(row); err != nil {
			t.Fatal(err)
		}
		if err := logs.SetDegradeCheck(row.ID, requestlog.DegradeResult{Label: "pass", Account: account, Session: session}); err != nil {
			t.Fatal(err)
		}
	}
	for _, channel := range []string{"on", "off"} {
		add(channel, "old", "shared", 3*time.Hour)
		add(channel, "old", "pool-1", 45*time.Minute)
	}
	add("on", "single", "pool-2", 45*time.Minute)

	k.refresh(t.Context(), now)
	if probes := u.sent(true); len(probes) != 1 || !strings.HasPrefix(probes[0], "old/") || probes[0] == "old/old" {
		t.Fatalf("probed %q, want the known ID with a new cache key", probes)
	}
	recent, err := logs.GetRecent(&requestlog.RequestLogFilter{Limit: 1})
	if err != nil {
		t.Fatal(err)
	}
	if row := recent.Requests[0]; row.ClientID != "cc-bridge" || row.FailoverInfo != "session keep-alive" || row.Price == 0 || row.ChannelName != "on" || row.APIKeyID != nil {
		t.Errorf("logged %+v", row)
	}

	k.refresh(t.Context(), now.Add(30*time.Minute))
	if len(u.sent(true)) != 1 {
		t.Errorf("used again after 30 minutes")
	}
	k.refresh(t.Context(), now.Add(41*time.Minute))
	if len(u.sent(true)) != 2 {
		t.Errorf("%d probes after 41 minutes, want 2", len(u.sent(true)))
	}
}
