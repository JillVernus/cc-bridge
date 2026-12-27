package degradecheck

import "strings"

// Session identifies a conversation to an upstream. Upstreams that spread conversations over
// accounts pick the account by both values together.
type Session struct {
	ID       string // session-id header
	CacheKey string // prompt_cache_key
}

// String is the form stored in the request log: one value when both are the same.
func (s Session) String() string {
	if s.ID == s.CacheKey {
		return s.ID
	}
	return s.ID + "/" + s.CacheKey
}

// ParseSession reads the stored form.
func ParseSession(stored string) Session {
	id, key, found := strings.Cut(stored, "/")
	if !found {
		key = id
	}
	return Session{ID: id, CacheKey: key}
}
