package handlers

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/JillVernus/cc-bridge/internal/continuethinking"
	"github.com/JillVernus/cc-bridge/internal/degradecheck"
	"github.com/JillVernus/cc-bridge/internal/providers"
	"github.com/JillVernus/cc-bridge/internal/quota"
	"github.com/JillVernus/cc-bridge/internal/requestlog"
	"github.com/JillVernus/cc-bridge/internal/types"
	"github.com/JillVernus/cc-bridge/internal/utils"
	"github.com/gin-gonic/gin"
	"github.com/tidwall/gjson"
)

// degradeCheckAttempts is how often one request is sent before a degraded answer stops it, and
// degradeCheckSwitchAttempts the same where a retry may move to another upstream session.
const (
	degradeCheckAttempts       = 2
	degradeCheckSwitchAttempts = 3
)

// degradeCheckFailureStatus is what channel metrics record for a request stopped by the check. The
// upstream itself reported success.
const degradeCheckFailureStatus = http.StatusBadGateway

// responsesDegradeCheck checks the responses to one client request on one channel.
type responsesDegradeCheck struct {
	c             *gin.Context
	envCfg        *config.EnvConfig
	cfgManager    *config.ConfigManager
	reqLogManager *requestlog.Manager
	usageManager  *quota.UsageManager
	provider      *providers.ResponsesProvider
	responsesReq  types.ResponsesRequest
	channelIndex  int
	channelName   string

	insertion     degradecheck.Insertion
	model         string
	attempts      int
	ownSession    degradecheck.Session
	switchSession bool
	failed        []string // upstream sessions that failed this request
}

// newResponsesDegradeCheck adds the question to body when the channel checks this model and effort.
// The check is nil when it does not, and body is then returned unchanged.
func newResponsesDegradeCheck(check responsesDegradeCheck, upstream *config.UpstreamConfig, body []byte) (*responsesDegradeCheck, []byte) {
	// The provider also serves the channel tried before this one.
	check.provider.UpstreamSession = degradecheck.Session{}
	model := config.RedirectModel(gjson.GetBytes(body, "model").String(), upstream)
	effort := utils.ExtractResponsesReasoningEffort(body, check.c.GetHeader("X-Codex-Turn-Metadata"))
	if !upstream.ShouldCheckDegrade(model, effort) {
		return nil, body
	}
	questioned, insertion, err := degradecheck.InsertQuestion(body)
	if err != nil {
		log.Printf("⚠️ [Degrade Check] question not added: %v", err)
	}
	check.insertion, check.model, check.attempts = insertion, model, degradeCheckAttempts
	check.ownSession = routedSession(check.c, body)
	if upstream.DegradeCheck.SwitchSession && check.reqLogManager != nil {
		check.switchSession, check.attempts = true, degradeCheckSwitchAttempts
		stored, err := check.reqLogManager.LastPassedSession(upstream.Name, check.responsesReq.Model, strings.TrimSpace(gjson.GetBytes(body, "prompt_cache_key").String()))
		if err != nil {
			log.Printf("⚠️ [Degrade Check] %v", err)
		}
		if session := degradecheck.ParseSession(stored); session != check.ownSession {
			check.provider.UpstreamSession = session
		}
	}
	return &check, questioned
}

// routedSession is the session an upstream sees when the request is sent unchanged.
func routedSession(c *gin.Context, body []byte) degradecheck.Session {
	key := strings.TrimSpace(gjson.GetBytes(body, "prompt_cache_key").String())
	id := c.GetHeader("session-id")
	if id == "" {
		id = key
	}
	if key == "" || strings.Contains(id+key, "/") {
		return degradecheck.Session{} // cannot be stored and sent again
	}
	return degradecheck.Session{ID: id, CacheKey: key}
}

func (d *responsesDegradeCheck) session() degradecheck.Session {
	if d.provider.UpstreamSession != (degradecheck.Session{}) {
		return d.provider.UpstreamSession
	}
	return d.ownSession
}

func (d *responsesDegradeCheck) hasFailed(session degradecheck.Session) bool {
	return slices.Contains(d.failed, session.String())
}

// moveSession sends the retry in a session that keeps passing, or in one found by a search. Without
// either the retry stays where it is and keeps the prompt cache. account is the one that just failed.
func (d *responsesDegradeCheck) moveSession(upstream *config.UpstreamConfig, apiKey, account string) {
	if !d.switchSession {
		return
	}
	d.failed = append(d.failed, d.session().String())
	healthy, err := d.reqLogManager.HealthySession(upstream.Name, d.responsesReq.Model, d.failed)
	if err != nil {
		log.Printf("⚠️ [Degrade Check] %v", err)
	}
	session := degradecheck.ParseSession(healthy)
	if healthy == "" {
		session = d.searchSession(upstream, apiKey, account)
	}
	if session != (degradecheck.Session{}) {
		log.Printf("🧪 [Degrade Check] channel '%s' model %s: retrying in upstream session %s", d.channelName, d.model, session)
		d.provider.UpstreamSession = session
	}
}

// verify returns the response to relay to the client, with the answer removed. It returns nil when
// the client has already been answered, because every attempt was degraded or the retry failed.
// upstream and body are those the response was requested with. requestLogID and startTime move on to
// the retry when there is one.
func (d *responsesDegradeCheck) verify(resp *http.Response, upstream *config.UpstreamConfig, apiKey string, body []byte, requestLogID *string, startTime *time.Time) *http.Response {
	if d.insertion != degradecheck.InsertedChecked {
		d.record(*requestLogID, "skipped", "")
		if d.insertion == degradecheck.InsertedUnchecked {
			// The model may answer although it did not have to.
			if d.responsesReq.Stream {
				d.relayStream(resp, degradecheck.StripStream(resp.Body), *requestLogID, "skipped")
			} else {
				d.inspect(resp, *requestLogID)
			}
		}
		return resp
	}

	for attempt := 1; ; attempt++ {
		verdict, account, held := d.inspect(resp, *requestLogID)
		d.record(*requestLogID, verdict.Label(), account)
		if !verdict.Degraded() {
			return resp
		}
		// Nothing more of this response is wanted, and the retry must not overlap it.
		resp.Body.Close()

		log.Printf("🧪 [Degrade Check] channel '%s' model %s attempt %d/%d: %s (account %q)",
			d.channelName, d.model, attempt, d.attempts, verdict.Label(), account)
		message := degradeMessage(d.model, verdict)
		retry := attempt < d.attempts && d.c.Request.Context().Err() == nil
		next := d.finishAttempt(resp, upstream, body, held, message, retry, *requestLogID, *startTime)
		if !retry {
			d.writeStop(message)
			return nil
		}
		if next != "" {
			*requestLogID = next
		}

		d.moveSession(upstream, apiKey, account)
		sentAt := time.Now()
		*startTime = sentAt
		retried, err := d.resend(upstream, apiKey, body)
		if err != nil {
			d.failRetry(upstream, *requestLogID, sentAt, http.StatusBadGateway, nil, err.Error())
			d.c.JSON(http.StatusBadGateway, gin.H{"error": "upstream request failed"})
			return nil
		}
		*startTime = upstreamRequestSentAtFromResponse(retried, sentAt)
		if retried.StatusCode < 200 || retried.StatusCode >= 300 {
			errorBody, _ := io.ReadAll(retried.Body)
			retried.Body.Close()
			errorBody = utils.DecompressGzipIfNeeded(retried, errorBody)
			d.failRetry(upstream, *requestLogID, *startTime, retried.StatusCode, errorBody, fmt.Sprintf("upstream returned status %d", retried.StatusCode))
			SaveDebugLog(d.c, d.cfgManager, d.reqLogManager, *requestLogID, retried.StatusCode, retried.Header, errorBody)
			writeUpstreamErrorResponse(d.c, retried.StatusCode, errorBody)
			return nil
		}
		resp = retried
	}
}

// inspect reads the verdict and leaves resp ready to relay. held is what was read for it.
func (d *responsesDegradeCheck) inspect(resp *http.Response, requestLogID string) (verdict degradecheck.Verdict, account string, held []byte) {
	if d.responsesReq.Stream {
		stream := degradecheck.CheckStream(resp.Body)
		d.relayStream(resp, stream, requestLogID, stream.Verdict.Label())
		return stream.Verdict, stream.Account(), stream.Held
	}

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		restoreResponseBody(resp, raw, failingReader{err})
		return degradecheck.Verdict{Outcome: degradecheck.Inconclusive}, "", raw
	}
	verdict, account, stripped := degradecheck.CheckBody(raw)
	restoreResponseBody(resp, stripped, bytes.NewReader(nil))
	return verdict, account, raw
}

type failingReader struct{ err error }

func (r failingReader) Read([]byte) (int, error) { return 0, r.err }

// relayStream makes resp read from the checked stream. Some upstreams name the account only in the
// last event, so it is stored once the stream has been relayed.
func (d *responsesDegradeCheck) relayStream(resp *http.Response, stream *degradecheck.Stream, requestLogID, label string) {
	known := stream.Account()
	resp.Body = &closeHookBody{ReadCloser: stream.Body, onClose: func() {
		if account := stream.Account(); account != known {
			d.record(requestLogID, label, account)
		}
	}}
	// The body no longer has the length the upstream announced.
	resp.Header.Del("Content-Length")
	resp.ContentLength = -1
}

type closeHookBody struct {
	io.ReadCloser
	onClose func()
}

func (b *closeHookBody) Close() error {
	err := b.ReadCloser.Close()
	if b.onClose != nil {
		b.onClose()
		b.onClose = nil
	}
	return err
}

func (d *responsesDegradeCheck) record(requestLogID, label, account string) {
	if d.reqLogManager == nil || requestLogID == "" {
		return
	}
	if err := d.reqLogManager.SetDegradeCheck(requestLogID, requestlog.DegradeResult{Label: label, Account: account, Session: d.session().String()}); err != nil {
		log.Printf("⚠️ [Degrade Check] %v", err)
	}
}

func (d *responsesDegradeCheck) resend(upstream *config.UpstreamConfig, apiKey string, body []byte) (*http.Response, error) {
	d.c.Request.Body = io.NopCloser(bytes.NewReader(body))
	req, _, err := d.provider.ConvertToProviderRequest(d.c, upstream, apiKey)
	if err != nil {
		return nil, err
	}
	applyResponsesUserAgentPolicy(d.c, d.cfgManager, upstream, req)
	ApplyOutboundHeaderPolicy(d.c, d.cfgManager, req)
	return sendResponsesRequest(req, upstream, d.envCfg, d.responsesReq.Stream)
}

// finishAttempt logs a discarded response and, for a retry, opens the log row of the next attempt
// and returns its ID. The client did not get this response, but the upstream charges for it.
func (d *responsesDegradeCheck) finishAttempt(resp *http.Response, upstream *config.UpstreamConfig, body, held []byte, message string, retry bool, requestLogID string, startTime time.Time) string {
	usage, responseModel := heldUsage(held, d.responsesReq.Stream)
	if usage == nil {
		// The stream was closed before it reported any.
		var output utils.OutputEstimator
		output.ObserveSSE(string(held))
		usage = &CodexUsage{InputTokens: utils.EstimateRequestTokens(body), OutputTokens: output.Tokens()}
	}
	if d.reqLogManager == nil || requestLogID == "" {
		var unlogged requestlog.RequestLog
		d.recordUsage(&unlogged, upstream, usage, responseModel, "")
		trackResponsesUsage(d.usageManager, upstream, d.responsesReq.Model, unlogged.Price)
		return ""
	}
	row, err := d.reqLogManager.GetByID(requestLogID)
	if err != nil || row == nil {
		log.Printf("⚠️ [Degrade Check] failed to load request log %s: %v", requestLogID, err)
		row = &requestlog.RequestLog{Model: d.responsesReq.Model, Endpoint: "/v1/responses"}
	}

	now := time.Now()
	record := d.logRecord(upstream, startTime, now, resp.StatusCode, message)
	action := requestlog.FailoverActionReturnErr
	if retry {
		record.Status, action = requestlog.StatusRetryWait, requestlog.FailoverActionRetryWait
	}
	record.FailoverInfo = requestlog.FormatFailoverInfo(resp.StatusCode, "model_degraded", action, "")
	d.recordUsage(record, upstream, usage, responseModel, row.ServiceTier)
	trackResponsesUsage(d.usageManager, upstream, d.responsesReq.Model, record.Price)
	if err := d.reqLogManager.Update(requestLogID, record); err != nil {
		log.Printf("⚠️ [Degrade Check] failed to update request log %s: %v", requestLogID, err)
	}
	SaveDebugLog(d.c, d.cfgManager, d.reqLogManager, requestLogID, resp.StatusCode, resp.Header, held)
	if !retry {
		return ""
	}

	next := &requestlog.RequestLog{
		Status:                requestlog.StatusPending,
		InitialTime:           now,
		Model:                 row.Model,
		ReasoningEffort:       row.ReasoningEffort,
		ServiceTier:           row.ServiceTier,
		ServiceTierOverridden: row.ServiceTierOverridden,
		Stream:                d.responsesReq.Stream,
		Transport:             responsesTransport(d.responsesReq.Stream),
		Endpoint:              row.Endpoint,
		ChannelID:             d.channelIndex,
		ChannelName:           d.channelName,
		ClientID:              row.ClientID,
		SessionID:             row.SessionID,
		APIKeyID:              row.APIKeyID,
	}
	if err := d.reqLogManager.Add(next); err != nil {
		log.Printf("⚠️ [Degrade Check] failed to create retry log: %v", err)
		return ""
	}
	return next.ID
}

func (d *responsesDegradeCheck) failRetry(upstream *config.UpstreamConfig, requestLogID string, startTime time.Time, status int, upstreamError []byte, message string) {
	if d.reqLogManager == nil || requestLogID == "" {
		return
	}
	record := d.logRecord(upstream, startTime, time.Now(), status, message)
	record.UpstreamError = string(upstreamError)
	if err := d.reqLogManager.Update(requestLogID, record); err != nil {
		log.Printf("⚠️ [Degrade Check] failed to update request log %s: %v", requestLogID, err)
	}
}

func (d *responsesDegradeCheck) logRecord(upstream *config.UpstreamConfig, startTime, completeTime time.Time, status int, message string) *requestlog.RequestLog {
	return &requestlog.RequestLog{
		Status:       requestlog.StatusError,
		CompleteTime: completeTime,
		DurationMs:   durationMsFromStart(startTime, completeTime),
		Type:         upstream.ServiceType,
		ProviderName: upstream.Name,
		HTTPStatus:   status,
		Transport:    responsesTransport(d.responsesReq.Stream),
		ChannelID:    d.channelIndex,
		ChannelName:  d.channelName,
		Error:        message,
	}
}

// recordUsage adds the tokens and the price of a response to its log row.
func (d *responsesDegradeCheck) recordUsage(record *requestlog.RequestLog, upstream *config.UpstreamConfig, usage *CodexUsage, responseModel, serviceTier string) {
	tokens := utils.NormalizeOpenAIInputTokens(usage.InputTokens, usage.CachedTokens, usage.CacheWriteTokens, responseModel, d.responsesReq.Model)
	record.ResponseModel = responseModel
	record.InputTokens, record.OutputTokens = tokens.InputTokens, usage.OutputTokens
	record.CacheCreationInputTokens, record.CacheReadInputTokens = tokens.CacheCreationInputTokens, tokens.CacheReadInputTokens
	round := continuethinking.RoundUsage{OutputTokens: usage.OutputTokens, ResponseModel: responseModel}
	if cost := computeContinueThinkingCost(upstream, &d.responsesReq, round, tokens, serviceTier); cost != nil {
		record.Price, record.InputCost, record.OutputCost = cost.TotalCost, cost.InputCost, cost.OutputCost
		record.CacheCreationCost, record.CacheReadCost = cost.CacheCreationCost, cost.CacheReadCost
	}
}

// heldUsage returns the usage a discarded response reported, or nil.
func heldUsage(held []byte, stream bool) (*CodexUsage, string) {
	if !stream {
		return extractCodexUsageFromJSON(held)
	}
	var usage *CodexUsage
	var model string
	for _, line := range strings.Split(string(held), "\n") {
		if found, name := extractCodexUsageFromSSE(strings.TrimSuffix(line, "\r")); found != nil {
			usage, model = found, name
		}
	}
	return usage, model
}

func degradeMessage(model string, verdict degradecheck.Verdict) string {
	if verdict.Outcome == degradecheck.WrongAnswer {
		return fmt.Sprintf("model degrade detected: %s gave a wrong answer (%q)", model, verdict.Answer)
	}
	return fmt.Sprintf("model degrade detected: %s did not answer the check question", model)
}

// writeStop ends the client's turn. Codex shows the message of an invalid_prompt failure and stops;
// it retries on most other errors, which would repeat the degraded request.
func (d *responsesDegradeCheck) writeStop(message string) {
	if !d.responsesReq.Stream {
		d.c.JSON(http.StatusBadRequest, gin.H{"error": gin.H{
			"message": message, "type": "invalid_request_error", "code": "model_degraded",
		}})
		return
	}
	response := map[string]any{
		"id": "resp_degrade_check", "object": "response", "model": d.responsesReq.Model, "status": "in_progress", "output": []any{},
	}
	d.c.Header("Content-Type", "text/event-stream")
	d.c.Header("Cache-Control", "no-cache")
	d.c.Status(http.StatusOK)
	d.writeEvent("response.created", response)
	response["status"] = "failed"
	response["error"] = map[string]string{"code": "invalid_prompt", "message": message}
	d.writeEvent("response.failed", response)
	d.c.Writer.Flush()
}

func (d *responsesDegradeCheck) writeEvent(eventType string, response map[string]any) {
	data, err := json.Marshal(map[string]any{"type": eventType, "response": response})
	if err == nil {
		_, err = fmt.Fprintf(d.c.Writer, "event: %s\ndata: %s\n\n", eventType, data)
	}
	if err != nil {
		log.Printf("⚠️ [Degrade Check] failed to write %s: %v", eventType, err)
	}
}
