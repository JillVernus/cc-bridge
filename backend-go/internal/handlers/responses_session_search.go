package handlers

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/degradecheck"
	"github.com/JillVernus/cc-bridge/internal/providers"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
)

const (
	// sessionSearchParallel is low because bursts may themselves get a client degraded accounts.
	sessionSearchParallel = 2
	// sessionProbePasses is how many probes a session must pass. Some accounts are good only now and
	// then: of 21 that passed once, 5 failed later, and 2 of those after a second pass.
	sessionProbePasses   = 2
	sessionSearchTimeout = 60 * time.Second
	// sessionSearchRepeats is how many probes may land on accounts that already failed before the
	// upstream is taken to have no others to offer.
	sessionSearchRepeats = 3
	// sessionSearchReuse is how long a found session is given to other requests, and sessionSearchPause
	// how long they do without a search after one that found nothing.
	sessionSearchReuse = 10 * time.Minute
	sessionSearchPause = 2 * time.Minute

	contextKeySessionSearch = "responses_session_search"
)

// sessionSearch makes requests that need a new upstream session share one search per channel and
// model. The results that matter later are in the request log; losing this on a restart is harmless.
type sessionSearch struct {
	mu   sync.Mutex
	runs map[string]*sessionSearchRun
}

type sessionSearchRun struct {
	done  chan struct{}
	ended time.Time // zero while running
	found degradecheck.Session
}

func newSessionSearch() *sessionSearch {
	return &sessionSearch{runs: make(map[string]*sessionSearchRun)}
}

// find returns a session that usable accepts, from the current or a recent search or a new one. It
// returns a zero Session when there is none or ctx ends first.
func (s *sessionSearch) find(ctx context.Context, key string, usable func(degradecheck.Session) bool, search func() degradecheck.Session) degradecheck.Session {
	s.mu.Lock()
	run := s.runs[key]
	if run != nil && !run.ended.IsZero() {
		if run.found == (degradecheck.Session{}) {
			if time.Since(run.ended) > sessionSearchPause {
				run = nil
			}
		} else if time.Since(run.ended) > sessionSearchReuse || !usable(run.found) {
			run = nil
		}
	}
	if run == nil {
		run = &sessionSearchRun{done: make(chan struct{})}
		s.runs[key] = run
		go func() {
			found := search()
			s.mu.Lock()
			run.found, run.ended = found, time.Now()
			s.mu.Unlock()
			close(run.done)
		}()
	}
	s.mu.Unlock()

	select {
	case <-run.done:
		if usable(run.found) {
			return run.found
		}
	case <-ctx.Done():
	}
	return degradecheck.Session{}
}

// searchSession tries new upstream sessions with small probes, so the conversation itself is only
// sent again once one passes. An ID that has left the account new sessions share reaches another
// account with each new cache key. Where that keeps reaching failed accounts, or no such ID is known,
// each probe uses a new ID too. account is the one that just failed.
func (d *responsesDegradeCheck) searchSession(upstream *config.UpstreamConfig, apiKey, account string) degradecheck.Session {
	searcher, ok := d.c.Value(contextKeySessionSearch).(*sessionSearch)
	limit := upstream.DegradeCheck.SearchLimit
	if !ok || limit <= 0 {
		return degradecheck.Session{}
	}
	// The search outlives this request if the client leaves, since its result is shared.
	client := d.c.Copy()
	usable := func(s degradecheck.Session) bool { return s != degradecheck.Session{} && !d.hasFailed(s) }
	return searcher.find(d.c.Request.Context(), upstream.ID+"\x00"+d.model, usable, func() degradecheck.Session {
		ctx, cancel := context.WithTimeout(context.WithoutCancel(client.Request.Context()), sessionSearchTimeout)
		defer cancel()
		started := time.Now()
		seeds, err := d.reqLogManager.SearchSeeds(upstream.Name)
		if err != nil {
			log.Printf("⚠️ [Degrade Check] %v", err)
		}

		var mu sync.Mutex // guards the rest
		var found degradecheck.Session
		id, tried, repeats := searchID(seeds, account), 0, 0
		failed := map[string]bool{account: account != ""}
		next := func() (degradecheck.Session, bool) {
			mu.Lock()
			defer mu.Unlock()
			if ctx.Err() != nil || tried == limit || repeats >= sessionSearchRepeats {
				return degradecheck.Session{}, false
			}
			tried++
			candidate := degradecheck.Session{ID: id, CacheKey: uuid.NewString()}
			if id == "" {
				candidate.ID = candidate.CacheKey
			}
			return candidate, true
		}
		// accept judges a probe. An account that has failed is not accepted even when it passes now,
		// because it is good only now and then.
		accept := func(passed bool, account string) bool {
			mu.Lock()
			defer mu.Unlock()
			if failed[account] {
				if repeats++; repeats == sessionSearchRepeats && id != "" {
					id, repeats = "", 0
				}
				return false
			}
			if !passed && account != "" {
				failed[account] = true
			}
			return passed
		}

		var wg sync.WaitGroup
		for range sessionSearchParallel {
			wg.Go(func() {
				for candidate, ok := next(); ok; candidate, ok = next() {
					passes := 0
					for passes < sessionProbePasses && ctx.Err() == nil && accept(d.probe(ctx, client, upstream, apiKey, candidate, "session search")) {
						passes++
					}
					if passes == sessionProbePasses {
						mu.Lock()
						if found == (degradecheck.Session{}) {
							found = candidate
						}
						mu.Unlock()
						cancel()
					}
				}
			})
		}
		wg.Wait()
		log.Printf("🧪 [Degrade Check] channel '%s' model %s: session search took %v, tried %d, found %q", d.channelName, d.model, time.Since(started).Round(time.Second), tried, found)
		return found
	})
}

// searchID picks the ID a search starts from, or "" when none is known. An ID that has been on one
// account only may be stuck there, so it had better not be the one that just failed.
func searchID(seeds []requestlog.SearchSeed, failedAccount string) string {
	if len(seeds) == 0 {
		return ""
	}
	best := seeds[0]
	if best.Accounts < 2 {
		for _, seed := range seeds {
			if seed.Account != failedAccount {
				best = seed
				break
			}
		}
	}
	return degradecheck.ParseSession(best.Session).ID
}

// probe reports whether a session answers well and on which account, and logs the request under no
// client. purpose is shown in the log.
func (d *responsesDegradeCheck) probe(ctx context.Context, client *gin.Context, upstream *config.UpstreamConfig, apiKey string, session degradecheck.Session, purpose string) (bool, string) {
	started := time.Now()
	passed, account, raw, status, err := d.sendProbe(ctx, client, upstream, apiKey, session)
	if ctx.Err() != nil && err != nil {
		return false, "" // another candidate was found first, or time is up
	}
	record := d.logRecord(upstream, started, time.Now(), status, "")
	record.InitialTime, record.Model, record.Endpoint = started, d.responsesReq.Model, "/v1/responses"
	record.ReasoningEffort, record.Stream, record.Transport = "low", true, responsesTransport(true)
	record.ClientID, record.FailoverInfo = "cc-bridge", purpose
	label := "pass"
	switch {
	case err != nil:
		record.Error, label = err.Error(), "inconclusive"
	case !passed:
		label = "wrong:unknown"
	}
	if err == nil {
		record.Status = requestlog.StatusCompleted
	}
	if usage, responseModel := heldUsage(raw, true); usage != nil {
		d.recordUsage(record, upstream, usage, responseModel, "")
	}
	trackResponsesUsage(d.usageManager, upstream, d.responsesReq.Model, record.Price)
	if logErr := d.reqLogManager.Add(record); logErr != nil {
		log.Printf("⚠️ [Degrade Check] failed to log probe: %v", logErr)
	} else if logErr := d.reqLogManager.SetDegradeCheck(record.ID, requestlog.DegradeResult{Label: label, Account: account, Session: session.String()}); logErr != nil {
		log.Printf("⚠️ [Degrade Check] %v", logErr)
	}
	return passed && err == nil, account
}

func (d *responsesDegradeCheck) sendProbe(ctx context.Context, client *gin.Context, upstream *config.UpstreamConfig, apiKey string, session degradecheck.Session) (passed bool, account string, raw []byte, status int, err error) {
	body, err := degradecheck.ProbeRequest(d.responsesReq.Model)
	if err != nil {
		return false, "", nil, 0, err
	}
	c := client.Copy()
	c.Request = client.Request.Clone(ctx)
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	// These describe the client's own turn and can change the format of the response.
	for name := range c.Request.Header {
		if lower := strings.ToLower(name); strings.HasPrefix(lower, "x-codex-") || strings.HasPrefix(lower, "x-openai-") {
			c.Request.Header.Del(name)
		}
	}
	provider := &providers.ResponsesProvider{SessionManager: d.provider.SessionManager, UpstreamSession: session}
	req, _, err := provider.ConvertToProviderRequest(c, upstream, apiKey)
	if err != nil {
		return false, "", nil, 0, err
	}
	applyResponsesUserAgentPolicy(c, d.cfgManager, upstream, req)
	ApplyOutboundHeaderPolicy(c, d.cfgManager, req)
	resp, err := sendResponsesRequest(req.WithContext(ctx), upstream, d.envCfg, true)
	if err != nil {
		return false, "", nil, http.StatusBadGateway, fmt.Errorf("send probe: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return false, "", nil, resp.StatusCode, fmt.Errorf("probe: upstream returned status %d", resp.StatusCode)
	}
	passed, account, raw, err = degradecheck.ReadProbe(resp.Body)
	return passed, account, raw, resp.StatusCode, err
}
