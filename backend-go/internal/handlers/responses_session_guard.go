package handlers

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"maps"
	"net/http"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/degradecheck"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/providers"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/tidwall/gjson"
)

const (
	contextKeySessionGuard = "responses_session_guard"
	contextKeySessionRoute = "responses_session_route" // of the last attempt of the request

	// checkedSessionMaxAge is when a check no longer says anything: the upstream may have forgotten
	// the session. Sessions in use are checked long before.
	checkedSessionMaxAge = time.Hour
	// sessionBusyWindow decides which conversations count as using a session now. Between requests a
	// working one pauses for less than a second as a rule, and one that comes back later can share.
	sessionBusyWindow = 2 * time.Minute
	// sessionSwitchGap is between the end of a request and the start of one from another conversation
	// in the same session, in case the upstream takes a moment to notice the end.
	sessionSwitchGap = time.Second
	// sessionWaitLimit is how long a conversation may wait for others in all before it gets a session
	// of its own. A search takes about as long. Codex requests take 5 seconds, 99% less than 18.
	sessionWaitLimit = 30 * time.Second
	// sessionMinimum is how many sessions to have: one in use and a spare, should it fail.
	sessionMinimum = 2
	// sessionAwayPause and sessionAwayChecks are for a session whose check reached another account and
	// failed there. One upstream sent two sessions to a bad account for some seconds or minutes and
	// then back. The pause is a little less than sessionKeepAliveCheck, which looks for due checks.
	sessionAwayPause  = 4 * time.Minute
	sessionAwayChecks = 3
	// sessionCheckTimeout is short because a request waits for the check.
	sessionCheckTimeout = 30 * time.Second
	// sessionRecheckPause is how long a session goes on without a check after one that got no answer.
	sessionRecheckPause = time.Minute

	// sessionSearchParallel is low because bursts may themselves get a client degraded accounts.
	sessionSearchParallel = 2
	// sessionSearchTimeout limits a whole search. Requests wait for it.
	sessionSearchTimeout = 90 * time.Second
	// sessionProbePasses is how many probes a new session must pass. Some accounts are good only now
	// and then: of 21 that passed once, 5 failed later, and 2 of those after a second pass.
	sessionProbePasses = 2
	// sessionSearchModel does the first of these probes, because it costs a quarter of gpt-6.3-astra.
	// Both models reached the same account in a session and agreed on it, 9 sessions of 9.
	sessionSearchModel = "gpt-6.2-sol"
	// sessionSearchRepeats is how many probes with one ID may land on accounts that already failed
	// before the ID is given up.
	sessionSearchRepeats = 3
	// sessionSharedIDs is how many new IDs must reach one failed account to take it for the shared one.
	sessionSharedIDs = 2
	// sessionOpenRequests is how many small requests may go into getting an ID off the account that new
	// sessions share. One upstream moves new IDs on once that account has had 20 requests in a minute;
	// more than 20 are needed when that minute ends in between.
	sessionOpenRequests = 40
	// sessionOpenModel sends them. The limit counts all models together, so the cheapest one will do.
	sessionOpenModel = "gpt-6-luna"
	// sessionOpenPause is how long no such attempt is made after one without success.
	sessionOpenPause = 10 * time.Minute
	// sessionSearchPause is how long requests do without a search after one that found nothing, and
	// how long an account that failed is not accepted.
	sessionSearchPause = 2 * time.Minute
	// sessionSearchDemand is how long after a request was turned away the searches go on by
	// themselves. An upstream may give out other accounts only by chance.
	sessionSearchDemand = 30 * time.Minute
)

// degradeCheckFailureStatus is what channel metrics record for a request that was stopped. The
// upstream itself reported no error.
const degradeCheckFailureStatus = http.StatusBadGateway

// SessionGuard sends conversations to upstream sessions whose account passed a check, and checks
// those again while they are in use. It is a cache of what the request log holds.
//
// Requests at the same time in one session may be spread over other accounts and stay there. So a
// session serves one request or check at a time and the others wait. Conversations may share a session
// that way, and get one of their own only once they have waited too long for each other.
type SessionGuard struct {
	mu    sync.Mutex
	pools map[string]*sessionPool // by channel, model and API key
}

type sessionPool struct {
	channelID, model string
	sessions         map[degradecheck.Session]*checkedSession
	clients          map[string]*sessionUse // by the client's own session
	failed           map[string]time.Time   // accounts that failed a check
	search           *sessionSearch
	changed          chan struct{} // closed and replaced when a waiting request may go on
	// turnedAway is when a request last found no session.
	turnedAway time.Time
	usedAt     time.Time      // last request
	openFailed time.Time      // see sessionOpenPause
	prober     *sessionProber // of an earlier request, for the keep-alive
}

type checkedSession struct {
	account   string // that passed the check
	served    string // the account of the last response since then, if known
	checkedAt time.Time
	nextCheck time.Time // not before this
	checking  bool
	away      int // checks in a row that failed on another account. No request is sent meanwhile.

	busy       bool   // a request is being served
	client     string // the conversation of that request, or of the last one
	releasedAt time.Time
	queue      []*sessionTicket // requests that wait, first come first served
}

// accountChanged reports whether the upstream has moved the session since its check.
func (s *checkedSession) accountChanged() bool { return s.served != "" && s.served != s.account }

// due reports whether the session needs a check before the next request.
func (s *checkedSession) due(now time.Time, maxAge time.Duration) bool {
	return !s.busy && !now.Before(s.nextCheck) && (s.accountChanged() || now.Sub(s.checkedAt) >= maxAge)
}

type sessionUse struct {
	session degradecheck.Session
	since   time.Time // when the conversation came to it
	at      time.Time
	waited  time.Duration // in this session for other conversations
	// apiKeyID is the CC-Bridge API key of the last request, 0 for the master key.
	apiKeyID int64
}

// sessionTicket is a request that waits for a session.
type sessionTicket struct {
	session degradecheck.Session // whose queue it is in
	waited  time.Duration        // for other conversations
	blocked time.Time            // since when it waits for one now, or zero
	// home is the session of the conversation before a restart, if looked is set.
	home   degradecheck.Session
	looked bool
}

type sessionSearch struct {
	ended time.Time // zero while running
	// inconclusive: no probe got an answer, so nothing is known about the accounts.
	inconclusive bool
}

// NewSessionGuard returns a guard that knows no sessions yet.
func NewSessionGuard() *SessionGuard { return &SessionGuard{pools: make(map[string]*sessionPool)} }

func (g *SessionGuard) pool(p *sessionProber) *sessionPool {
	key := strings.Join([]string{p.upstream.ID, p.model, p.apiKey}, "\x00")
	pool := g.pools[key]
	if pool == nil {
		pool = &sessionPool{channelID: p.upstream.ID, model: p.model, sessions: make(map[degradecheck.Session]*checkedSession), clients: make(map[string]*sessionUse), failed: make(map[string]time.Time), changed: make(chan struct{})}
		g.pools[key] = pool
	}
	return pool
}

// prune forgets what is too old to matter.
func (pool *sessionPool) prune(now time.Time) {
	maps.DeleteFunc(pool.sessions, func(_ degradecheck.Session, s *checkedSession) bool {
		return !s.busy && now.Sub(s.checkedAt) > checkedSessionMaxAge
	})
	maps.DeleteFunc(pool.clients, func(_ string, use *sessionUse) bool { return now.Sub(use.at) > checkedSessionMaxAge })
	maps.DeleteFunc(pool.failed, func(_ string, at time.Time) bool { return now.Sub(at) > sessionSearchPause })
}

// users counts the conversations that use each session now.
func (pool *sessionPool) users(now time.Time) map[degradecheck.Session]int {
	count := make(map[degradecheck.Session]int)
	for session, keys := range pool.usedBy(now) {
		for _, n := range keys {
			count[session] += n
		}
	}
	return count
}

// usedBy counts them by API key.
func (pool *sessionPool) usedBy(now time.Time) map[degradecheck.Session]map[int64]int {
	count := make(map[degradecheck.Session]map[int64]int)
	for _, use := range pool.clients {
		if now.Sub(use.at) < sessionBusyWindow {
			if count[use.session] == nil {
				count[use.session] = make(map[int64]int)
			}
			count[use.session][use.apiKeyID]++
		}
	}
	return count
}

// signal lets waiting requests look again.
func (pool *sessionPool) signal() {
	close(pool.changed)
	pool.changed = make(chan struct{})
}

// usable counts the sessions that requests may be sent in.
func (pool *sessionPool) usable() (n int) {
	for _, s := range pool.sessions {
		if s.away == 0 {
			n++
		}
	}
	return n
}

// ahead counts the requests that go before one in a session.
func (s *checkedSession) ahead(ticket *sessionTicket) int {
	n := slices.Index(s.queue, ticket)
	if n < 0 {
		n = len(s.queue)
	}
	if s.busy {
		n++
	}
	return n
}

// servesOnly reports whether all that goes before a request is one of its own conversation.
func (s *checkedSession) servesOnly(client string, ahead int) bool {
	return s.busy && s.client == client && client != "" && ahead == 1
}

// leave takes a request out of its queue.
func (pool *sessionPool) leave(ticket *sessionTicket) {
	if s := pool.sessions[ticket.session]; s != nil {
		if i := slices.Index(s.queue, ticket); i >= 0 {
			s.queue = slices.Delete(s.queue, i, i+1)
			pool.signal()
		}
	}
}

// best returns the usable session with the shortest queue, then the fewest conversations, then the
// one the request already waits for, then the one that other conversations left alone the longest,
// because they may come back, then the one checked last. free tells that no other conversation uses it.
func (pool *sessionPool) best(now time.Time, client string, ticket *sessionTicket) (best degradecheck.Session, free bool) {
	users := pool.users(now)
	if use := pool.clients[client]; use != nil && users[use.session] > 0 {
		users[use.session]--
	}
	lastUse := make(map[degradecheck.Session]time.Time)
	for other, use := range pool.clients {
		if other != client && use.at.After(lastUse[use.session]) {
			lastUse[use.session] = use.at
		}
	}
	for session, s := range pool.sessions {
		if s.away > 0 {
			continue
		}
		b := pool.sessions[best]
		if b == nil || cmp.Or(cmp.Compare(s.ahead(ticket), b.ahead(ticket)), cmp.Compare(users[session], users[best]),
			compareBool(best == ticket.session, session == ticket.session), lastUse[session].Compare(lastUse[best]), b.checkedAt.Compare(s.checkedAt)) < 0 {
			best = session
		}
	}
	s := pool.sessions[best]
	return best, s != nil && users[best] == 0 && s.ahead(ticket) == 0
}

// cameLater reports whether a conversation joined another one that still works in its session.
func (pool *sessionPool) cameLater(now time.Time, client string) bool {
	own := pool.clients[client]
	if own == nil {
		return false
	}
	for _, use := range pool.clients {
		if use.session == own.session && use.since.Before(own.since) && now.Sub(use.at) < sessionBusyWindow {
			return true
		}
	}
	return false
}

// compareBool orders false before true.
func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

// load adds the checked sessions in the request log, such as those from before a restart and those
// the keep-alive found.
func (g *SessionGuard) load(pool *sessionPool, p *sessionProber, now time.Time) {
	if p.reqLogManager == nil {
		return
	}
	stored, err := p.reqLogManager.CheckedSessions(p.upstream.Name, p.model, now.Add(-checkedSessionMaxAge))
	if err != nil {
		log.Printf("⚠️ [Degrade Check] %v", err)
	}
	for _, s := range stored {
		// The log does not tell the API key. Two pools with one session would use it at the same time.
		if session := degradecheck.ParseSession(s.Session); !g.holds(session) {
			pool.sessions[session] = &checkedSession{account: s.Account, checkedAt: s.CheckedAt}
		}
	}
}

// holds reports whether any pool has a session.
func (g *SessionGuard) holds(session degradecheck.Session) bool {
	for _, pool := range g.pools {
		if pool.sessions[session] != nil {
			return true
		}
	}
	return false
}

// acquire returns a checked session for a conversation. It waits for the requests before it, for a
// check that is due, and for a search when no session is known. It returns a zero Session and true
// when the upstream could not be checked at all, and false when no session passed.
func (g *SessionGuard) acquire(ctx context.Context, p *sessionProber, client string) (degradecheck.Session, bool) {
	ticket := &sessionTicket{}
	defer func() {
		g.mu.Lock()
		defer g.mu.Unlock()
		g.pool(p).leave(ticket)
	}()
	for {
		session, ok, wait := g.tryAcquire(p, client, ticket)
		if wait == nil {
			return session, ok
		}
		var timer <-chan time.Time
		if wait.limit > 0 {
			timer = time.After(wait.limit)
		}
		select {
		case <-wait.changed:
		case <-timer:
		case <-ctx.Done():
			return degradecheck.Session{}, false
		}
	}
}

// sessionWait tells a request to look again when the pool changes, or after a time if limit is set.
type sessionWait struct {
	changed <-chan struct{}
	limit   time.Duration
}

// tryAcquire returns what to wait for when there is no answer yet. A session it returns is busy until
// release.
func (g *SessionGuard) tryAcquire(p *sessionProber, client string, ticket *sessionTicket) (session degradecheck.Session, ok bool, wait *sessionWait) {
	now := time.Now()
	g.mu.Lock()
	defer g.mu.Unlock()
	pool := g.pool(p)
	pool.prune(now)
	if len(pool.sessions) == 0 {
		g.load(pool, p, now)
	}
	pool.usedAt = now
	if pool.prober == nil {
		pool.prober = p.detach()
		pool.prober.apiKeyID = nil
	}
	if !ticket.blocked.IsZero() {
		ticket.waited, ticket.blocked = ticket.waited+now.Sub(ticket.blocked), time.Time{}
	}
	again := func(limit time.Duration) (degradecheck.Session, bool, *sessionWait) {
		return degradecheck.Session{}, false, &sessionWait{pool.changed, limit}
	}

	use, waited := pool.clients[client], ticket.waited
	if use != nil {
		session = use.session
		waited += use.waited
	} else if client != "" && len(pool.sessions) > 0 && p.reqLogManager != nil {
		if !ticket.looked {
			// A conversation from before a restart.
			stored, err := p.reqLogManager.LastRoutedSession(p.upstream.Name, p.clientModel, client)
			if err != nil {
				log.Printf("⚠️ [Degrade Check] %v", err)
			}
			ticket.home, ticket.looked = degradecheck.ParseSession(stored), true
		}
		session = ticket.home
	}
	best, free := pool.best(now, client, ticket)
	if s := pool.sessions[session]; s == nil || s.away > 0 {
		if best == (degradecheck.Session{}) {
			search := g.startSearch(pool, p, now)
			if search.ended.IsZero() {
				return again(0)
			}
			// It found nothing a moment ago.
			if !search.inconclusive {
				pool.turnedAway = now
			}
			return degradecheck.Session{}, search.inconclusive, nil
		}
		session = best
	} else if ahead := s.ahead(ticket); free && ahead > 0 && (waited >= sessionWaitLimit || !s.servesOnly(client, ahead) && pool.cameLater(now, client)) {
		// The prompt cache is lost once, but the waiting ends. The conversation that came later moves
		// at once, because it has the least to lose.
		session = best
	}

	s := pool.sessions[session]
	if !slices.Contains(s.queue, ticket) {
		pool.leave(ticket)
		ticket.session, s.queue = session, append(s.queue, ticket)
	}
	switch gap := sessionSwitchGap - now.Sub(s.releasedAt); {
	case s.ahead(ticket) > 0:
		if !s.servesOnly(client, s.ahead(ticket)) {
			ticket.blocked = now
		}
		if waited >= sessionWaitLimit {
			g.startSearch(pool, p, now)
			return again(0)
		}
		return again(sessionWaitLimit - waited)
	case s.checking:
		return again(0)
	case s.due(now, time.Duration(p.upstream.DegradeCheck.CheckMinutes)*time.Minute):
		g.startCheck(pool, p.detach(), session, "session check")
		return again(0)
	case gap > 0 && (client == "" || s.client != client):
		ticket.blocked = now
		return again(gap)
	}
	s.queue, s.busy, s.client = s.queue[1:], true, client
	if client != "" {
		moved := use == nil || use.session != session
		since := now
		if moved {
			waited = 0
		} else {
			since = use.since
		}
		pool.clients[client] = &sessionUse{session: session, since: since, at: now, waited: waited}
		if p.apiKeyID != nil {
			pool.clients[client].apiKeyID = *p.apiKeyID
		}
		if moved && pool.usable() < sessionMinimum {
			g.startSearch(pool, p, now)
		}
	}
	return session, true, nil
}

// release ends the request that tryAcquire let through.
func (g *SessionGuard) release(p *sessionProber, session degradecheck.Session) {
	g.mu.Lock()
	defer g.mu.Unlock()
	pool := g.pool(p)
	if s := pool.sessions[session]; s != nil {
		s.busy, s.releasedAt = false, time.Now()
	}
	pool.signal()
}

// startCheck checks a session again. It outlives the request, since others may wait for it too, so p
// must be detached. The caller holds g.mu.
func (g *SessionGuard) startCheck(pool *sessionPool, p *sessionProber, session degradecheck.Session, purpose string) {
	s := pool.sessions[session]
	s.checking = true
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), sessionCheckTimeout)
		defer cancel()
		result := p.probe(ctx, session, purpose)
		if result.label == requestlog.DegradeFail {
			// Even a good account answers wrong now and then.
			result = p.probe(ctx, session, purpose)
		}

		g.mu.Lock()
		defer g.mu.Unlock()
		switch {
		case result.label == requestlog.DegradeInconclusive:
			s.nextCheck = time.Now().Add(sessionRecheckPause)
		case result.label == requestlog.DegradeFail && s.account != "" && result.account != "" && result.account != s.account && s.away+1 < sessionAwayChecks:
			// This says nothing about the account of the session, which may be back there soon.
			log.Printf("🧪 [Degrade Check] channel '%s' model %s: session %s is away from its account, on %q", p.channelName, p.model, session, result.account)
			s.away++
			s.nextCheck, s.served = time.Now().Add(sessionAwayPause), ""
			pool.failed[result.account] = time.Now()
		case result.label == requestlog.DegradeFail:
			log.Printf("🧪 [Degrade Check] channel '%s' model %s: session %s failed its check (account %q)", p.channelName, p.model, session, result.account)
			delete(pool.sessions, session)
			pool.failed[result.account] = time.Now()
		case s.served != "" && s.served != result.account:
			// The conversation is on an account that the check did not reach.
			log.Printf("🧪 [Degrade Check] channel '%s' model %s: session %s moved to account %q", p.channelName, p.model, session, s.served)
			delete(pool.sessions, session)
		default:
			s.checkedAt, s.account, s.served, s.away = time.Now(), result.account, "", 0
		}
		s.checking = false
		pool.signal()
	}()
}

// startSearch returns the current search, one that found nothing a moment ago, or a new one. The
// caller holds g.mu.
func (g *SessionGuard) startSearch(pool *sessionPool, p *sessionProber, now time.Time) *sessionSearch {
	if search := pool.search; search != nil && (search.ended.IsZero() || now.Sub(search.ended) < sessionSearchPause) {
		return search
	}
	search := &sessionSearch{}
	pool.search = search
	hunt := &sessionHunt{prober: p.detach(), failed: maps.Clone(pool.failed), mayOpen: now.Sub(pool.openFailed) >= sessionOpenPause}
	// The search outlives the request, since its result is shared.
	go func() {
		started := time.Now()
		hunt.run()
		log.Printf("🧪 [Degrade Check] channel '%s' model %s: session search took %v, tried %d, found %q", p.channelName, p.model, time.Since(started).Round(time.Second), hunt.tried, hunt.found)

		g.mu.Lock()
		defer g.mu.Unlock()
		search.ended, search.inconclusive = time.Now(), !hunt.answered
		if hunt.openFailed {
			pool.openFailed = time.Now()
		}
		if hunt.found != (degradecheck.Session{}) {
			pool.sessions[hunt.found] = &checkedSession{account: hunt.account, checkedAt: time.Now()}
			pool.search = nil // the pause is for searches that found nothing
		} else {
			time.AfterFunc(sessionSearchPause, func() {
				g.mu.Lock()
				defer g.mu.Unlock()
				now := time.Now()
				if current := hunt.prober.current(p.cfgManager.GetConfig().ResponsesUpstream); current != nil && pool.usable() == 0 && now.Sub(pool.turnedAway) < sessionSearchDemand {
					g.startSearch(pool, current, now)
				}
			})
		}
		pool.signal()
	}()
	return search
}

// detach returns a prober that may be used after the request it came from.
func (p *sessionProber) detach() *sessionProber {
	detached := *p
	detached.client = p.client.Clone(context.Background())
	return &detached
}

// sessionHunt is the work of one search. An ID that has left the account new sessions share reaches
// another account with each new cache key, so what matters is to have such an ID.
type sessionHunt struct {
	prober  *sessionProber
	mayOpen bool

	mu         sync.Mutex           // guards the rest while try runs
	failed     map[string]time.Time // accounts
	tried      int
	answered   bool // whether any probe was
	shared     string
	found      degradecheck.Session
	account    string // of found
	openFailed bool
	noCheap    bool // the upstream did not answer sessionSearchModel
}

// run tries a known ID, then new ones. When those share an account that fails, it gets an ID off that
// account and tries it.
func (h *sessionHunt) run() {
	ctx, cancel := context.WithTimeout(context.Background(), sessionSearchTimeout)
	defer cancel()
	p := h.prober
	limit := p.upstream.DegradeCheck.SearchLimit
	if p.reqLogManager != nil {
		seeds, err := p.reqLogManager.SearchSeeds(p.upstream.Name)
		if err != nil {
			log.Printf("⚠️ [Degrade Check] %v", err)
		}
		if id := searchID(seeds, h.failed, time.Now()); id != "" {
			h.try(ctx, id, limit)
		}
	}
	if h.found == (degradecheck.Session{}) {
		h.try(ctx, "", max(limit, h.tried+sessionSharedIDs)) // enough to recognize the shared account
	}
	if h.found != (degradecheck.Session{}) || h.shared == "" || !h.mayOpen {
		return
	}
	if id := p.openID(ctx, h.shared); id != "" {
		h.try(ctx, id, h.tried+limit)
	} else if ctx.Err() == nil {
		h.openFailed = true
	}
}

// try probes sessions with an ID, or with a new ID each when it is empty, until one passes, limit
// sessions have been tried in all, or they keep reaching failed accounts.
func (h *sessionHunt) try(ctx context.Context, id string, limit int) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	repeats, landed := 0, make(map[string]int) // failed probes by account
	next := func() (degradecheck.Session, bool) {
		h.mu.Lock()
		defer h.mu.Unlock()
		if ctx.Err() != nil || h.tried >= limit || repeats >= sessionSearchRepeats || h.shared != "" && id == "" {
			return degradecheck.Session{}, false
		}
		h.tried++
		candidate := degradecheck.Session{ID: id, CacheKey: uuid.NewString()}
		if id == "" {
			candidate.ID = candidate.CacheKey
		}
		return candidate, true
	}
	// accept judges a probe. An account that has failed is not accepted even when it passes now,
	// because it is good only now and then.
	accept := func(result probeResult) bool {
		h.mu.Lock()
		defer h.mu.Unlock()
		if result.label == requestlog.DegradeInconclusive {
			return false
		}
		h.answered = true
		_, bad := h.failed[result.account]
		bad = bad && result.account != ""
		if !bad && result.label == requestlog.DegradePass {
			return true
		}
		if bad {
			repeats++
		} else {
			h.failed[result.account] = time.Now()
		}
		if landed[result.account]++; id == "" && result.account != "" && landed[result.account] == sessionSharedIDs {
			h.shared = result.account
		}
		return false
	}

	var wg sync.WaitGroup
	for range sessionSearchParallel {
		wg.Go(func() {
			for candidate, ok := next(); ok; candidate, ok = next() {
				var last probeResult
				passes := 0
				for passes < sessionProbePasses && ctx.Err() == nil {
					if last = h.probe(ctx, candidate, passes); !accept(last) {
						break
					}
					passes++
				}
				if passes == sessionProbePasses {
					h.mu.Lock()
					if h.found == (degradecheck.Session{}) {
						h.found, h.account = candidate, last.account
					}
					h.mu.Unlock()
					cancel()
				}
			}
		})
	}
	wg.Wait()
}

// probe checks a candidate that has passed some probes: first with the cheap model, then with the one
// that the conversation uses, which also stands in when the upstream does not offer the cheap one.
func (h *sessionHunt) probe(ctx context.Context, candidate degradecheck.Session, passes int) probeResult {
	h.mu.Lock()
	cheap := passes == 0 && !h.noCheap && h.prober.model != sessionSearchModel
	h.mu.Unlock()
	if cheap {
		// The purpose keeps these out of requestlog.CheckedSessions: one probe is not enough.
		result := h.prober.with(sessionSearchModel).probe(ctx, candidate, requestlog.DegradeSearchFor+h.prober.model)
		if result.label != requestlog.DegradeInconclusive || ctx.Err() != nil {
			return result
		}
		h.mu.Lock()
		h.noCheap = true
		h.mu.Unlock()
	}
	return h.prober.probe(ctx, candidate, "session search")
}

// openID returns a new ID that the upstream did not put on the shared account, or "". It uses up what
// that account serves in a minute, after which the upstream sends new IDs elsewhere and keeps them there.
func (p *sessionProber) openID(ctx context.Context, shared string) string {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	var (
		cheap      = p.with(sessionOpenModel)
		mu         sync.Mutex // guards the rest
		cheapWorks bool
		opened     string
		sent       int
		errs       int
	)
	next := func() *sessionProber {
		mu.Lock()
		defer mu.Unlock()
		if sent++; ctx.Err() != nil || sent > sessionOpenRequests || errs >= sessionSearchRepeats {
			return nil
		}
		if errs > 0 && !cheapWorks {
			return p // the upstream may not offer the cheap model
		}
		return cheap
	}
	var wg sync.WaitGroup
	for range sessionSearchParallel {
		wg.Go(func() {
			for with := next(); with != nil; with = next() {
				id := uuid.NewString()
				result := with.ask(ctx, degradecheck.Session{ID: id, CacheKey: id}, requestlog.DegradeSearchFor+"a new ID", false)
				mu.Lock()
				if result.account == "" {
					errs++
				} else {
					cheapWorks = cheapWorks || with == cheap
					if result.account != shared && opened == "" {
						opened = id
						cancel()
					}
				}
				mu.Unlock()
			}
		})
	}
	wg.Wait()
	return opened
}

// searchID picks the ID a search starts from, or "" when none is known that the upstream can still
// remember. An ID that has been on one account only may be stuck there, so it had better not be one
// that just failed.
func searchID(seeds []requestlog.SearchSeed, failed map[string]time.Time, now time.Time) string {
	seeds = slices.DeleteFunc(seeds, func(seed requestlog.SearchSeed) bool { return now.Sub(seed.LastUsed) > checkedSessionMaxAge })
	if len(seeds) == 0 {
		return ""
	}
	best := seeds[0]
	if best.Accounts < 2 {
		for _, seed := range seeds {
			if _, bad := failed[seed.Account]; !bad {
				best = seed
				break
			}
		}
	}
	return degradecheck.ParseSession(best.Session).ID
}

// sessionRoute is the checked session one client request is sent in.
type sessionRoute struct {
	guard     *SessionGuard
	prober    *sessionProber
	session   degradecheck.Session
	requestID string
	release   func()
}

// isTitleRequest recognizes the request with which Codex names a new conversation. It is sent beside
// the first turn with a cache key of its own, so it would take a session and start a search of its
// own, and Codex gives up on it after 30 seconds. A weaker model can name a conversation too.
func isTitleRequest(body []byte) bool {
	properties := gjson.GetBytes(body, "text.format.schema.properties").Map()
	return len(properties) == 1 && properties["title"].Exists()
}

// routeResponsesSession makes the provider send a request in a checked session when the channel asks
// for it. It returns false when no session passed; the request must not be sent then. The route is
// nil when the request goes out as it is.
func routeResponsesSession(c *gin.Context, provider *providers.ResponsesProvider, prober *sessionProber, body []byte, requestID string) (*sessionRoute, bool) {
	// The provider also serves the attempt before this one, which is over.
	provider.UpstreamSession = degradecheck.Session{}
	if before, ok := c.Value(contextKeySessionRoute).(*sessionRoute); ok {
		before.release()
	}
	guard, ok := c.Value(contextKeySessionGuard).(*SessionGuard)
	if !ok || isTitleRequest(body) || !prober.upstream.ShouldCheckDegrade(config.RedirectModel(gjson.GetBytes(body, "model").String(), prober.upstream)) {
		return nil, true
	}
	prober.clientModel, prober.model = prober.model, gjson.GetBytes(body, "model").String()
	prober.client = c.Request
	if id, ok := c.Value(middleware.ContextKeyAPIKeyID).(int64); ok {
		prober.apiKeyID = &id
	}
	session, ok := guard.acquire(c.Request.Context(), prober, strings.TrimSpace(gjson.GetBytes(body, "prompt_cache_key").String()))
	if !ok || session == (degradecheck.Session{}) {
		return nil, ok
	}
	provider.UpstreamSession = session
	route := &sessionRoute{guard: guard, prober: prober.detach(), session: session, requestID: requestID}
	route.release = sync.OnceFunc(func() { guard.release(route.prober, session) })
	context.AfterFunc(c.Request.Context(), route.release) // for requests that get no response
	c.Set(contextKeySessionRoute, route)
	route.record("")
	return route, true
}

func (r *sessionRoute) record(account string) {
	setDegradeResult(r.prober.reqLogManager, r.requestID, requestlog.DegradeResult{Label: requestlog.DegradeRouted, Account: account, Session: r.session.String()})
}

func setDegradeResult(logs *requestlog.Manager, requestID string, result requestlog.DegradeResult) {
	if logs == nil || requestID == "" {
		return
	}
	if err := logs.SetDegradeCheck(requestID, result); err != nil {
		log.Printf("⚠️ [Degrade Check] %v", err)
	}
}

// watch notes the account that serves the response, and when the response ends. The upstream may move
// a session to another account, which then needs a check of its own.
func (r *sessionRoute) watch(resp *http.Response) {
	if r == nil || resp == nil || resp.Body == nil {
		return
	}
	resp.Body = &accountReader{ReadCloser: resp.Body, ended: r.release, found: func(account string) {
		r.record(account)
		r.guard.mu.Lock()
		defer r.guard.mu.Unlock()
		if s := r.guard.pool(r.prober).sessions[r.session]; s != nil {
			s.served = account
		}
	}}
}

var accountField = regexp.MustCompile(`"safety_identifier"\s*:\s*"([^"\\]{1,200})"`)

// accountReader passes a response through and reports the account it names, once, and its end. A
// quote inside model output is escaped, so it cannot look like the field.
type accountReader struct {
	io.ReadCloser
	found func(account string)
	ended func() // may be called more than once
	tail  []byte
}

func (r *accountReader) Close() error {
	defer r.ended()
	return r.ReadCloser.Close()
}

func (r *accountReader) Read(buffer []byte) (int, error) {
	n, err := r.ReadCloser.Read(buffer)
	if err != nil {
		defer r.ended()
	}
	if r.found == nil || n == 0 {
		return n, err
	}
	r.tail = append(r.tail, buffer[:n]...)
	if match := accountField.FindSubmatch(r.tail); match != nil {
		r.found(string(match[1]))
		r.found, r.tail = nil, nil
	} else if keep := 256; len(r.tail) > keep {
		r.tail = append(r.tail[:0], r.tail[len(r.tail)-keep:]...)
	}
	return n, err
}

// stopDegradedRequest answers a request that was not sent because no session passed. The error code
// is one that clients do not retry. It returns the status for the channel metrics.
func stopDegradedRequest(c *gin.Context, logs *requestlog.Manager, upstream *config.UpstreamConfig, request *types.ResponsesRequest, requestID string, started time.Time, channelIndex int, channelName string) int {
	status := degradeCheckFailureStatus
	message := requestlog.DegradeStopMessage
	if c.Request.Context().Err() != nil {
		status, message = 499, "client disconnected during the search for an upstream session"
	}
	if logs != nil && requestID != "" {
		now := time.Now()
		if err := logs.Update(requestID, &requestlog.RequestLog{
			Status: requestlog.StatusError, CompleteTime: now, DurationMs: durationMsFromStart(started, now), Type: upstream.ServiceType,
			ProviderName: upstream.Name, HTTPStatus: status, Transport: responsesTransport(request.Stream),
			ChannelID: channelIndex, ChannelName: channelName, Error: message,
		}); err != nil {
			log.Printf("⚠️ [Degrade Check] failed to update request log %s: %v", requestID, err)
		}
		setDegradeResult(logs, requestID, requestlog.DegradeResult{Label: requestlog.DegradeBlocked})
	}

	if !request.Stream {
		c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{"message": message, "type": "invalid_request_error", "code": "model_degraded"}})
		return status
	}
	response := map[string]any{"id": "resp_degrade_check", "object": "response", "model": request.Model, "status": "in_progress", "output": []any{}}
	var stream bytes.Buffer
	write := func(eventType string) {
		data, err := json.Marshal(map[string]any{"type": eventType, "response": response})
		if err != nil {
			log.Printf("⚠️ [Degrade Check] encode %s: %v", eventType, err)
			return
		}
		fmt.Fprintf(&stream, "event: %s\ndata: %s\n\n", eventType, data)
	}
	write("response.created")
	response["status"], response["error"] = "failed", map[string]string{"code": "invalid_prompt", "message": message}
	write("response.failed")
	c.Header("Cache-Control", "no-cache")
	c.Data(http.StatusOK, "text/event-stream", stream.Bytes())
	return status
}
