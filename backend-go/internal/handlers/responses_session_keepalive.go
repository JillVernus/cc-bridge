package handlers

import (
	"context"
	"log"
	"net/http"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/degradecheck"
	"github.com/JillVernus/cc-bridge/internal/providers"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

// An upstream forgets that an ID has left the shared account about an hour after its last use, and a
// new ID leaves only by chance. So the best known IDs are used once in a while when no client does.
const (
	sessionKeepAliveAfter = 40 * time.Minute
	sessionKeepAliveCheck = 5 * time.Minute
	sessionKeepAliveIDs   = 2 // one more than a search needs
)

// SessionKeepAlive keeps the IDs that session searches start from usable.
type SessionKeepAlive struct {
	EnvCfg        *config.EnvConfig
	CfgManager    *config.ConfigManager
	ReqLogManager *requestlog.Manager
	UsageManager  *quota.UsageManager
}

// Run works until ctx ends.
func (k *SessionKeepAlive) Run(ctx context.Context) {
	ticker := time.NewTicker(sessionKeepAliveCheck)
	defer ticker.Stop()
	for {
		k.refresh(ctx, time.Now())
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

// refresh includes channels in the reserve pool, because composite channels use them.
func (k *SessionKeepAlive) refresh(ctx context.Context, now time.Time) {
	upstreams := k.CfgManager.GetConfig().ResponsesUpstream
	for i := range upstreams {
		upstream := &upstreams[i]
		check := upstream.DegradeCheck
		if check == nil || !check.Enabled || !check.SwitchSession || check.SearchLimit <= 0 {
			continue
		}
		seeds, err := k.ReqLogManager.SearchSeeds(upstream.Name)
		if err != nil {
			log.Printf("⚠️ [Degrade Check] %v", err)
			continue
		}
		kept := 0
		for _, seed := range seeds {
			// An ID seen on one account only has not shown that it opens others.
			if kept == sessionKeepAliveIDs || ctx.Err() != nil {
				break
			}
			if seed.Accounts < 2 {
				continue
			}
			kept++
			if now.Sub(seed.LastUsed) < sessionKeepAliveAfter {
				continue
			}
			k.use(ctx, upstream, i, seed)
		}
	}
}

func (k *SessionKeepAlive) use(ctx context.Context, upstream *config.UpstreamConfig, index int, seed requestlog.SearchSeed) {
	apiKey, err := k.CfgManager.GetNextResponsesAPIKey(upstream, nil)
	if err != nil {
		log.Printf("⚠️ [Degrade Check] channel '%s': session keep-alive: %v", upstream.Name, err)
		return
	}
	ctx, cancel := context.WithTimeout(ctx, sessionSearchTimeout)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/responses", http.NoBody)
	if err != nil {
		log.Printf("⚠️ [Degrade Check] session keep-alive: %v", err)
		return
	}
	d := &responsesDegradeCheck{
		envCfg: k.EnvCfg, cfgManager: k.CfgManager, reqLogManager: k.ReqLogManager, usageManager: k.UsageManager,
		provider: &providers.ResponsesProvider{}, responsesReq: types.ResponsesRequest{Model: seed.Model, Stream: true},
		channelIndex: index, channelName: upstream.Name,
	}
	session := degradecheck.Session{ID: degradecheck.ParseSession(seed.Session).ID, CacheKey: uuid.NewString()}
	d.probe(ctx, &gin.Context{Request: request}, upstream, apiKey, session, "session keep-alive")
}
