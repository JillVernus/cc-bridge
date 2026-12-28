package handlers

import (
	"cmp"
	"context"
	"maps"
	"slices"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/degradecheck"
)

// An upstream forgets on which account a session is about an hour after its last use. So the sessions
// used last are checked once in a while when no client does it.
const (
	sessionKeepAliveAfter = 30 * time.Minute
	sessionKeepAliveCheck = 5 * time.Minute
	sessionKeepAliveCount = 2 // one in use and a spare
	// sessionKeepAliveFor is how long after the last request this goes on. It covers a meal or a
	// meeting; after a night a search costs less than keeping the sessions.
	sessionKeepAliveFor = 3 * time.Hour
)

// KeepAlive checks idle sessions until ctx ends.
func (g *SessionGuard) KeepAlive(ctx context.Context, cfgManager *config.ConfigManager) {
	ticker := time.NewTicker(sessionKeepAliveCheck)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case now := <-ticker.C:
			g.checkIdle(cfgManager.GetConfig().ResponsesUpstream, now)
		}
	}
}

// checkIdle starts the checks that are due. A session that fails is dropped, and none is searched
// until a client needs it.
func (g *SessionGuard) checkIdle(upstreams []config.UpstreamConfig, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, pool := range g.pools {
		i := slices.IndexFunc(upstreams, func(u config.UpstreamConfig) bool { return u.ID == pool.channelID })
		// The channel may have changed since the pool was used.
		if i < 0 || pool.prober == nil || now.Sub(pool.usedAt) > sessionKeepAliveFor || !slices.Contains(upstreams[i].APIKeys, pool.prober.apiKey) ||
			!upstreams[i].ShouldCheckDegrade(config.RedirectModel(pool.model, &upstreams[i])) {
			continue
		}
		pool.prune(now)
		for _, session := range pool.usedLast(sessionKeepAliveCount) {
			s := pool.sessions[session]
			if s.check != nil || s.inFlight > 0 || now.Before(s.nextCheck) || now.Sub(s.checkedAt) < sessionKeepAliveAfter {
				continue
			}
			p := pool.prober.detach()
			p.upstream, p.channelIndex, p.channelName = &upstreams[i], i, upstreams[i].Name
			g.startCheck(pool, p, session, "session keep-alive")
		}
	}
}

// usedLast returns up to n sessions, those that conversations used last first.
func (pool *sessionPool) usedLast(n int) []degradecheck.Session {
	used := make(map[degradecheck.Session]time.Time)
	for _, use := range pool.clients {
		if use.at.After(used[use.session]) {
			used[use.session] = use.at
		}
	}
	sessions := slices.SortedFunc(maps.Keys(pool.sessions), func(a, b degradecheck.Session) int {
		return cmp.Or(used[b].Compare(used[a]), pool.sessions[b].checkedAt.Compare(pool.sessions[a].checkedAt))
	})
	return sessions[:min(n, len(sessions))]
}
