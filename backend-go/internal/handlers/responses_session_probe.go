package handlers

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"log"
	"net/http"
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

const sessionProbeTimeout = 60 * time.Second

// sessionProber checks upstream sessions of one channel with small requests of its own.
type sessionProber struct {
	envCfg        *config.EnvConfig
	cfgManager    *config.ConfigManager
	reqLogManager *requestlog.Manager
	usageManager  *quota.UsageManager
	upstream      *config.UpstreamConfig
	apiKey        string
	model         string // as the client named it
	channelIndex  int
	channelName   string
	// client is the request whose headers a probe copies. It must not be in use elsewhere.
	client *http.Request
}

type probeResult struct {
	label   string // DegradePass, DegradeFail or DegradeInconclusive
	account string
}

// probe checks a session and logs the request. purpose is shown in the log.
func (p *sessionProber) probe(ctx context.Context, session degradecheck.Session, purpose string) probeResult {
	started := time.Now()
	passed, account, raw, status, err := p.send(ctx, session)
	if err != nil && ctx.Err() == context.Canceled {
		return probeResult{label: requestlog.DegradeInconclusive} // the result is no longer wanted
	}
	result := probeResult{label: requestlog.DegradeFail, account: account}
	record := &requestlog.RequestLog{
		Status: requestlog.StatusCompleted, InitialTime: started, CompleteTime: time.Now(), DurationMs: time.Since(started).Milliseconds(),
		Type: p.upstream.ServiceType, ProviderName: p.upstream.Name, Model: p.model, ReasoningEffort: "low",
		Stream: true, Transport: responsesTransport(true), Endpoint: "/v1/responses", HTTPStatus: status,
		ChannelID: p.channelIndex, ChannelName: p.channelName, ClientID: requestlog.DegradeCheckClient, FailoverInfo: purpose,
	}
	if err != nil {
		record.Status, record.Error, result.label = requestlog.StatusError, err.Error(), requestlog.DegradeInconclusive
	} else if passed {
		result.label = requestlog.DegradePass
	}
	p.recordUsage(record, raw)
	trackResponsesUsage(p.usageManager, p.upstream, p.model, record.Price)
	if p.reqLogManager == nil {
		return result
	}
	if err := p.reqLogManager.Add(record); err != nil {
		log.Printf("⚠️ [Degrade Check] failed to log probe: %v", err)
	} else if err := p.reqLogManager.SetDegradeCheck(record.ID, requestlog.DegradeResult{Label: result.label, Account: account, Session: session.String()}); err != nil {
		log.Printf("⚠️ [Degrade Check] %v", err)
	}
	return result
}

func (p *sessionProber) send(ctx context.Context, session degradecheck.Session) (passed bool, account string, raw []byte, status int, err error) {
	body, err := degradecheck.ProbeRequest(p.model)
	if err != nil {
		return false, "", nil, 0, err
	}
	c := &gin.Context{Request: p.client.Clone(ctx)}
	c.Request.Body = io.NopCloser(bytes.NewReader(body))
	// These describe the client's own turn and can change the format of the response.
	for name := range c.Request.Header {
		if lower := strings.ToLower(name); strings.HasPrefix(lower, "x-codex-") || strings.HasPrefix(lower, "x-openai-") {
			c.Request.Header.Del(name)
		}
	}
	provider := &providers.ResponsesProvider{UpstreamSession: session}
	req, _, err := provider.ConvertToProviderRequest(c, p.upstream, p.apiKey)
	if err != nil {
		return false, "", nil, 0, err
	}
	applyResponsesUserAgentPolicy(c, p.cfgManager, p.upstream, req)
	ApplyOutboundHeaderPolicy(c, p.cfgManager, req)
	resp, err := sendResponsesRequest(req.WithContext(ctx), p.upstream, p.envCfg, true)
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
