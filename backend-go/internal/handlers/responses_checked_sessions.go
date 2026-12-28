package handlers

import (
	"cmp"
	"net/http"
	"slices"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gin-gonic/gin"
)

// checkedSessionsChannel is a channel with model degrade detection and what is known about it now.
type checkedSessionsChannel struct {
	ChannelID    string               `json:"channelId"`
	Name         string               `json:"name"`
	CheckMinutes int                  `json:"checkMinutes"`
	Searching    bool                 `json:"searching"`
	Sessions     []checkedSessionView `json:"sessions"`
}

// checkedSessionView gives times in seconds from now, so that the clock of the browser does not matter.
type checkedSessionView struct {
	Session string `json:"session"`
	Account string `json:"account"`
	Model   string `json:"model"`
	// Conversations is how many used the session in the last minutes. None makes it a spare.
	Conversations int `json:"conversations"`
	// UsedBy tells whose they are, those with the most first.
	UsedBy     []sessionUserView `json:"usedBy"`
	Checking   bool              `json:"checking"`
	CheckedAgo int               `json:"checkedAgo"`
	// NextCheckIn is when the next request in this session waits for a check, 0 if it would now.
	NextCheckIn int `json:"nextCheckIn"`
	// ExpiresIn is when the session is forgotten unless a check passes before.
	ExpiresIn int `json:"expiresIn"`
}

// sessionUserView is a CC-Bridge API key, 0 for the master key, and how many conversations it has.
type sessionUserView struct {
	APIKeyID      int64 `json:"apiKeyId"`
	Conversations int   `json:"conversations"`
}

// GetCheckedSessions lists the upstream sessions that passed a check, by channel. Admin-only: it
// names channels and upstream accounts.
func GetCheckedSessions(cfgManager *config.ConfigManager, guard *SessionGuard) gin.HandlerFunc {
	return func(c *gin.Context) {
		channels := []*checkedSessionsChannel{}
		upstreams := cfgManager.GetConfig().ResponsesUpstream
		for i := range upstreams {
			if check := upstreams[i].DegradeCheck; check != nil && check.Enabled {
				channels = append(channels, &checkedSessionsChannel{ChannelID: upstreams[i].ID, Name: upstreams[i].Name, CheckMinutes: check.CheckMinutes, Sessions: []checkedSessionView{}})
			}
		}
		guard.describe(channels, time.Now())
		c.JSON(http.StatusOK, gin.H{"channels": channels})
	}
}

// describe adds the current sessions to their channels, those in use first.
func (g *SessionGuard) describe(channels []*checkedSessionsChannel, now time.Time) {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, pool := range g.pools {
		i := slices.IndexFunc(channels, func(c *checkedSessionsChannel) bool { return c.ChannelID == pool.channelID })
		if i < 0 {
			continue
		}
		channel := channels[i]
		channel.Searching = channel.Searching || pool.search != nil && pool.search.ended.IsZero()
		users, usedBy := pool.users(now), pool.usedBy(now)
		for session, s := range pool.sessions {
			age := now.Sub(s.checkedAt)
			if age > checkedSessionMaxAge || s.away > 0 {
				continue
			}
			next := s.checkedAt.Add(time.Duration(channel.CheckMinutes) * time.Minute)
			if s.accountChanged() {
				next = now
			}
			if next.Before(s.nextCheck) {
				next = s.nextCheck
			}
			keys := []sessionUserView{}
			for id, n := range usedBy[session] {
				keys = append(keys, sessionUserView{id, n})
			}
			slices.SortFunc(keys, func(a, b sessionUserView) int {
				return cmp.Or(cmp.Compare(b.Conversations, a.Conversations), cmp.Compare(a.APIKeyID, b.APIKeyID))
			})
			channel.Sessions = append(channel.Sessions, checkedSessionView{
				Session: session.String(), Account: s.account, Model: pool.model, Conversations: users[session], UsedBy: keys, Checking: s.checking,
				CheckedAgo: int(age.Seconds()), NextCheckIn: int(max(next.Sub(now), 0).Seconds()), ExpiresIn: int((checkedSessionMaxAge - age).Seconds()),
			})
		}
	}
	for _, channel := range channels {
		slices.SortFunc(channel.Sessions, func(a, b checkedSessionView) int {
			return cmp.Or(cmp.Compare(a.Model, b.Model), cmp.Compare(b.Conversations, a.Conversations), cmp.Compare(a.CheckedAgo, b.CheckedAgo), cmp.Compare(a.Session, b.Session))
		})
	}
}
