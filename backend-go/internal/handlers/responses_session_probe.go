package handlers

import (
	"bytes"
	"context"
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
)

// sessionProber checks upstream sessions of one channel with small requests of its own.
type sessionProber struct {
	envCfg        *config.EnvConfig
	cfgManager    *config.ConfigManager
	reqLogManager *requestlog.Manager
	usageManager  *quota.UsageManager
	upstream      *config.UpstreamConfig
	apiKey        string
	model         string // before the model mapping of the channel
	clientModel   string // as the client named it: a composite channel sends another one
	channelIndex  int
	channelName   string
	// apiKeyID is the API key whose request needed the check, nil for a keep-alive. Its user pays.
	apiKeyID *int64
	// client is the request whose headers a probe copies. It must not be in use elsewhere.
	client *http.Request
}

type probeResult struct {
	label   string // DegradePass, DegradeFail or DegradeInconclusive; empty when only the account was asked for
	account string
}

// probe checks a session and logs the request. purpose is shown in the log.
func (p *sessionProber) probe(ctx context.Context, session degradecheck.Session, purpose string) probeResult {
	return p.ask(ctx, session, purpose, true)
}

// with returns a prober that sends exactly the model given: a mapping like gpt-6 to gpt-6.3-astra would
// make a cheap model an expensive one.
func (p *sessionProber) with(model string) *sessionProber {
	other, upstream := *p, *p.upstream
	upstream.ModelMapping = nil
	other.model, other.upstream = model, &upstream
	return &other
}

// current returns a prober with the settings that the channel has now, or nil when it no longer checks
// the model or has lost the API key.
func (p *sessionProber) current(upstreams []config.UpstreamConfig) *sessionProber {
	i := slices.IndexFunc(upstreams, func(u config.UpstreamConfig) bool { return u.ID == p.upstream.ID })
	if i < 0 || !slices.Contains(upstreams[i].APIKeys, p.apiKey) || !upstreams[i].ShouldCheckDegrade(config.RedirectModel(p.model, &upstreams[i])) {
		return nil
	}
	now := p.detach()
	now.upstream, now.channelIndex, now.channelName = &upstreams[i], i, upstreams[i].Name
	return now
}

// ask sends a probe, or without judge a smaller request that only shows the account.
func (p *sessionProber) ask(ctx context.Context, session degradecheck.Session, purpose string, judge bool) probeResult {
	request := degradecheck.ProbeRequest
	if !judge {
		request = degradecheck.AccountRequest
	}
	started := time.Now()
	reply, err := p.send(ctx, session, request)
	if err != nil && ctx.Err() == context.Canceled {
		return probeResult{label: requestlog.DegradeInconclusive} // the result is no longer wanted
	}
	result := probeResult{label: requestlog.DegradeFail, account: reply.account}
	record := &requestlog.RequestLog{
		Status: requestlog.StatusCompleted, InitialTime: started, CompleteTime: time.Now(), DurationMs: time.Since(started).Milliseconds(),
		Type: p.upstream.ServiceType, ProviderName: p.upstream.Name, Model: p.model, ReasoningEffort: "low",
		Stream: true, Transport: responsesTransport(true), Endpoint: "/v1/responses", HTTPStatus: reply.status, APIKeyID: p.apiKeyID,
		ChannelID: p.channelIndex, ChannelName: p.channelName, ClientID: requestlog.DegradeCheckClient, FailoverInfo: purpose,
	}
	if err != nil {
		record.Status, record.Error, result.label = requestlog.StatusError, err.Error(), requestlog.DegradeInconclusive
	} else if !judge {
		result.label = ""
	} else if reply.passed {
		result.label = requestlog.DegradePass
	}
	p.recordUsage(record, reply.body)
	trackResponsesUsage(p.usageManager, p.upstream, p.model, record.Price)
	if p.reqLogManager == nil {
		return result
	}
	if err := p.reqLogManager.Add(record); err != nil {
		log.Printf("⚠️ [Degrade Check] failed to log probe: %v", err)
		return result
	}
	SaveDebugLog(reply.context, p.cfgManager, p.reqLogManager, record.ID, reply.status, reply.header, reply.body)
	setDegradeResult(p.reqLogManager, record.ID, requestlog.DegradeResult{Label: result.label, Account: reply.account, Session: session.String()})
	// Only an update charges the user, and it shows the label in open log tables.
	if err := p.reqLogManager.Update(record.ID, record); err != nil {
		log.Printf("⚠️ [Degrade Check] failed to charge probe: %v", err)
	}
	return result
}

type probeReply struct {
	context *gin.Context // of the probe, for the debug log
	passed  bool
	account string
	status  int
	header  http.Header
	body    []byte
}

func (p *sessionProber) send(ctx context.Context, session degradecheck.Session, request func(model string) ([]byte, error)) (probeReply, error) {
	c := &gin.Context{Request: p.client.Clone(ctx)}
	reply := probeReply{context: c}
	body, err := request(p.model)
	if err != nil {
		return reply, err
	}
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	// These describe the client's own turn and can change the format of the response.
	for name := range c.Request.Header {
		if lower := strings.ToLower(name); strings.HasPrefix(lower, "x-codex-") || strings.HasPrefix(lower, "x-openai-") {
			c.Request.Header.Del(name)
		}
	}
	c.Request.Header.Set("session-id", session.ID) // not the client's own, also in the debug log
	StoreDebugRequestData(c, body)
	provider := &providers.ResponsesProvider{UpstreamSession: session}
	req, _, err := provider.ConvertToProviderRequest(c, p.upstream, p.apiKey)
	if err != nil {
		return reply, err
	}
	applyResponsesUserAgentPolicy(c, p.cfgManager, p.upstream, req)
	ApplyOutboundHeaderPolicy(c, p.cfgManager, req)
	resp, err := sendResponsesRequest(req.WithContext(ctx), p.upstream, p.envCfg, true)
	if err != nil {
		reply.status = http.StatusBadGateway
		return reply, fmt.Errorf("send probe: %w", err)
	}
	defer resp.Body.Close()
	reply.status, reply.header = resp.StatusCode, resp.Header
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		reply.body, _ = io.ReadAll(io.LimitReader(resp.Body, 64<<10)) // for the debug log only
		return reply, fmt.Errorf("probe: upstream returned status %d", resp.StatusCode)
	}
	reply.passed, reply.account, reply.body, err = degradecheck.ReadProbe(resp.Body)
	return reply, err
}

// recordUsage adds the tokens and the price of a streamed response to its log row.
func (p *sessionProber) recordUsage(record *requestlog.RequestLog, raw []byte) {
	var usage *CodexUsage
	for _, line := range strings.Split(string(raw), "\n") {
		if found, model := extractCodexUsageFromSSE(strings.TrimSuffix(line, "\r")); found != nil {
			usage, record.ResponseModel = found, model
		}
	}
	if usage == nil {
		return
	}
	tokens := utils.NormalizeOpenAIInputTokens(usage.InputTokens, usage.CachedTokens, usage.CacheWriteTokens, record.ResponseModel, p.model)
	record.InputTokens, record.OutputTokens = tokens.InputTokens, usage.OutputTokens
	record.CacheCreationInputTokens, record.CacheReadInputTokens = tokens.CacheCreationInputTokens, tokens.CacheReadInputTokens
	round := continuethinking.RoundUsage{OutputTokens: usage.OutputTokens, ResponseModel: record.ResponseModel}
	if cost := computeContinueThinkingCost(p.upstream, &types.ResponsesRequest{Model: p.model}, round, tokens, ""); cost != nil {
		record.Price, record.InputCost, record.OutputCost = cost.TotalCost, cost.InputCost, cost.OutputCost
		record.CacheCreationCost, record.CacheReadCost = cost.CacheCreationCost, cost.CacheReadCost
	}
}
