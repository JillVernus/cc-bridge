package requestlog

import (
	"encoding/json"
	"time"
)

// Event type constants
const (
	EventLogCreated   = "log:created"
	EventLogUpdated   = "log:updated"
	EventLogDebugData = "log:debugdata"
	EventLogStats     = "log:stats"
	EventHeartbeat    = "heartbeat"
)

// LogEvent represents an SSE event to be sent to clients
type LogEvent struct {
	Type      string      `json:"type"`
	Data      interface{} `json:"data"`
	Timestamp time.Time   `json:"timestamp"`
}

// LogCreatedPayload contains data for log:created events
type LogCreatedPayload struct {
	ID                       string     `json:"id"`
	Status                   string     `json:"status"`
	FirstTokenTime           *time.Time `json:"firstTokenTime,omitempty"`
	FirstTokenDurationMs     int64      `json:"firstTokenDurationMs"`
	DurationMs               int64      `json:"durationMs"`
	HTTPStatus               int        `json:"httpStatus"`
	Type                     string     `json:"type"` // claude, openai, gemini
	ProviderName             string     `json:"providerName"`
	Model                    string     `json:"model"`
	ResponseModel            string     `json:"responseModel,omitempty"`
	ServiceTier              string     `json:"serviceTier,omitempty"`
	ServiceTierOverridden    bool       `json:"serviceTierOverridden,omitempty"`
	PricedByTargetModel      bool       `json:"pricedByTargetModel,omitempty"`
	OriginalXInitiator       string     `json:"originalXInitiator,omitempty"`
	EffectiveXInitiator      string     `json:"effectiveXInitiator,omitempty"`
	ChannelID                int        `json:"channelId"`
	ChannelUID               string     `json:"channelUid,omitempty"`
	ChannelName              string     `json:"channelName"`
	Endpoint                 string     `json:"endpoint"`
	Domain                   string     `json:"domain,omitempty"`
	Stream                   bool       `json:"stream"`
	Transport                string     `json:"transport,omitempty"`
	InputTokens              int        `json:"inputTokens"`
	OutputTokens             int        `json:"outputTokens"`
	CacheCreationInputTokens int        `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int        `json:"cacheReadInputTokens"`
	TotalTokens              int        `json:"totalTokens"`
	Price                    float64    `json:"price"`
	InputCost                float64    `json:"inputCost"`
	OutputCost               float64    `json:"outputCost"`
	CacheCreationCost        float64    `json:"cacheCreationCost"`
	CacheReadCost            float64    `json:"cacheReadCost"`
	APIKeyID                 *int64     `json:"apiKeyId"`
	HasDebugData             bool       `json:"hasDebugData"`
	ClientID                 string     `json:"clientId,omitempty"`
	SessionID                string     `json:"sessionId,omitempty"`
	ReasoningEffort          string     `json:"reasoningEffort,omitempty"`
	Error                    string     `json:"error,omitempty"`
	UpstreamError            string     `json:"upstreamError,omitempty"`
	FailoverInfo             string     `json:"failoverInfo,omitempty"`
	InitialTime              time.Time  `json:"initialTime"`
	CompleteTime             time.Time  `json:"completeTime"`
}

// LogUpdatedPayload contains data for log:updated events
type LogUpdatedPayload struct {
	ID                       string     `json:"id"`
	Status                   string     `json:"status"`
	FirstTokenTime           *time.Time `json:"firstTokenTime,omitempty"`
	FirstTokenDurationMs     int64      `json:"firstTokenDurationMs"`
	DurationMs               int64      `json:"durationMs"`
	HTTPStatus               int        `json:"httpStatus"`
	Type                     string     `json:"type"`         // claude, openai, gemini
	ProviderName             string     `json:"providerName"` // channel name
	ChannelID                int        `json:"channelId"`
	ChannelUID               string     `json:"channelUid,omitempty"`
	ChannelName              string     `json:"channelName"`
	Endpoint                 string     `json:"endpoint,omitempty"`
	Domain                   string     `json:"domain,omitempty"`
	Transport                string     `json:"transport,omitempty"`
	InputTokens              int        `json:"inputTokens"`
	OutputTokens             int        `json:"outputTokens"`
	CacheCreationInputTokens int        `json:"cacheCreationInputTokens"`
	CacheReadInputTokens     int        `json:"cacheReadInputTokens"`
	TotalTokens              int        `json:"totalTokens"`
	Price                    float64    `json:"price"`
	// Cost breakdown
	InputCost         float64 `json:"inputCost"`
	OutputCost        float64 `json:"outputCost"`
	CacheCreationCost float64 `json:"cacheCreationCost"`
	CacheReadCost     float64 `json:"cacheReadCost"`
	// Other fields
	APIKeyID              *int64    `json:"apiKeyId"`
	HasDebugData          bool      `json:"hasDebugData"`
	Error                 string    `json:"error,omitempty"`
	UpstreamError         string    `json:"upstreamError,omitempty"`
	FailoverInfo          string    `json:"failoverInfo,omitempty"`
	ResponseModel         string    `json:"responseModel,omitempty"`
	ReasoningEffort       string    `json:"reasoningEffort,omitempty"`
	ServiceTier           *string   `json:"serviceTier,omitempty"`
	ServiceTierOverridden bool      `json:"serviceTierOverridden,omitempty"`
	PricedByTargetModel   bool      `json:"pricedByTargetModel,omitempty"`
	OriginalXInitiator    string    `json:"originalXInitiator,omitempty"`
	EffectiveXInitiator   string    `json:"effectiveXInitiator,omitempty"`
	CompleteTime          time.Time `json:"completeTime"`
}

func updatedEventServiceTier(record *RequestLog) *string {
	if record == nil {
		return nil
	}
	if record.ServiceTierOverridden || record.ServiceTier != "" {
		serviceTier := record.ServiceTier
		return &serviceTier
	}
	return nil
}

// StatsPayload contains data for log:stats events
type StatsPayload struct {
	TotalRequests  int64                    `json:"totalRequests"`
	TotalCost      float64                  `json:"totalCost"`
	ActiveSessions []ActiveSession          `json:"activeSessions"`
	ByProvider     map[string]ProviderStats `json:"byProvider,omitempty"`
}

// NewLogCreatedEvent creates an event for a new request log
func NewLogCreatedEvent(record *RequestLog) *LogEvent {
	return &LogEvent{
		Type: EventLogCreated,
		Data: LogCreatedPayload{
			ID:                       record.ID,
			Status:                   record.Status,
			FirstTokenTime:           record.FirstTokenTime,
			FirstTokenDurationMs:     record.FirstTokenDurationMs,
			DurationMs:               record.DurationMs,
			HTTPStatus:               record.HTTPStatus,
			Type:                     record.Type,
			ProviderName:             record.ProviderName,
			Model:                    record.Model,
			ResponseModel:            record.ResponseModel,
			ServiceTier:              record.ServiceTier,
			ServiceTierOverridden:    record.ServiceTierOverridden,
			PricedByTargetModel:      record.PricedByTargetModel,
			OriginalXInitiator:       record.OriginalXInitiator,
			EffectiveXInitiator:      record.EffectiveXInitiator,
			ChannelID:                record.ChannelID,
			ChannelUID:               record.ChannelUID,
			ChannelName:              record.ChannelName,
			Endpoint:                 record.Endpoint,
			Domain:                   record.Domain,
			Stream:                   record.Stream,
			Transport:                record.Transport,
			InputTokens:              record.InputTokens,
			OutputTokens:             record.OutputTokens,
			CacheCreationInputTokens: record.CacheCreationInputTokens,
			CacheReadInputTokens:     record.CacheReadInputTokens,
			TotalTokens:              record.TotalTokens,
			Price:                    record.Price,
			InputCost:                record.InputCost,
			OutputCost:               record.OutputCost,
			CacheCreationCost:        record.CacheCreationCost,
			CacheReadCost:            record.CacheReadCost,
			APIKeyID:                 record.APIKeyID,
			HasDebugData:             record.HasDebugData,
			ClientID:                 record.ClientID,
			SessionID:                record.SessionID,
			ReasoningEffort:          record.ReasoningEffort,
			Error:                    record.Error,
			UpstreamError:            record.UpstreamError,
			FailoverInfo:             record.FailoverInfo,
			InitialTime:              record.InitialTime,
			CompleteTime:             record.CompleteTime,
		},
		Timestamp: time.Now(),
	}
}

// NewLogUpdatedEvent creates an event for an updated request log
func NewLogUpdatedEvent(id string, record *RequestLog) *LogEvent {
	return &LogEvent{
		Type: EventLogUpdated,
		Data: LogUpdatedPayload{
			ID:                       id,
			Status:                   record.Status,
			FirstTokenTime:           record.FirstTokenTime,
			FirstTokenDurationMs:     record.FirstTokenDurationMs,
			DurationMs:               record.DurationMs,
			HTTPStatus:               record.HTTPStatus,
			Type:                     record.Type,
			ProviderName:             record.ProviderName,
			ChannelID:                record.ChannelID,
			ChannelUID:               record.ChannelUID,
			ChannelName:              record.ChannelName,
			Endpoint:                 record.Endpoint,
			Domain:                   record.Domain,
			Transport:                record.Transport,
			InputTokens:              record.InputTokens,
			OutputTokens:             record.OutputTokens,
			CacheCreationInputTokens: record.CacheCreationInputTokens,
			CacheReadInputTokens:     record.CacheReadInputTokens,
			TotalTokens:              record.TotalTokens,
			Price:                    record.Price,
			InputCost:                record.InputCost,
			OutputCost:               record.OutputCost,
			CacheCreationCost:        record.CacheCreationCost,
			CacheReadCost:            record.CacheReadCost,
			APIKeyID:                 record.APIKeyID,
			HasDebugData:             record.HasDebugData,
			Error:                    record.Error,
			UpstreamError:            record.UpstreamError,
			FailoverInfo:             record.FailoverInfo,
			ResponseModel:            record.ResponseModel,
			ReasoningEffort:          record.ReasoningEffort,
			ServiceTier:              updatedEventServiceTier(record),
			ServiceTierOverridden:    record.ServiceTierOverridden,
			PricedByTargetModel:      record.PricedByTargetModel,
			OriginalXInitiator:       record.OriginalXInitiator,
			EffectiveXInitiator:      record.EffectiveXInitiator,
			CompleteTime:             record.CompleteTime,
		},
		Timestamp: time.Now(),
	}
}

// NewStatsEvent creates an event for periodic stats update
func NewStatsEvent(totalRequests int64, totalCost float64, activeSessions []ActiveSession, byProvider map[string]ProviderStats) *LogEvent {
	return &LogEvent{
		Type: EventLogStats,
		Data: StatsPayload{
			TotalRequests:  totalRequests,
			TotalCost:      totalCost,
			ActiveSessions: activeSessions,
			ByProvider:     byProvider,
		},
		Timestamp: time.Now(),
	}
}

// NewHeartbeatEvent creates a heartbeat event
func NewHeartbeatEvent() *LogEvent {
	return &LogEvent{
		Type:      EventHeartbeat,
		Data:      nil,
		Timestamp: time.Now(),
	}
}

// LogDebugDataPayload contains data for log:debugdata events
type LogDebugDataPayload struct {
	ID           string `json:"id"`
	HasDebugData bool   `json:"hasDebugData"`
}

// NewLogDebugDataEvent creates an event to notify that debug data is available
func NewLogDebugDataEvent(id string) *LogEvent {
	return &LogEvent{
		Type: EventLogDebugData,
		Data: LogDebugDataPayload{
			ID:           id,
			HasDebugData: true,
		},
		Timestamp: time.Now(),
	}
}

// EventAPIKeyID returns the API key identity carried by request-log SSE events.
func EventAPIKeyID(event *LogEvent) (*int64, bool) {
	if event == nil {
		return nil, false
	}
	switch payload := event.Data.(type) {
	case LogCreatedPayload:
		return payload.APIKeyID, true
	case *LogCreatedPayload:
		return payload.APIKeyID, true
	case LogUpdatedPayload:
		return payload.APIKeyID, true
	case *LogUpdatedPayload:
		return payload.APIKeyID, true
	default:
		return nil, false
	}
}

// EventDebugLogID returns the request log ID carried by debug-data SSE events.
func EventDebugLogID(event *LogEvent) (string, bool) {
	if event == nil || event.Type != EventLogDebugData {
		return "", false
	}
	switch payload := event.Data.(type) {
	case LogDebugDataPayload:
		return payload.ID, payload.ID != ""
	case *LogDebugDataPayload:
		return payload.ID, payload.ID != ""
	default:
		return "", false
	}
}

// RedactEventForScope returns an SSE event safe for a redacted request-log scope.
func RedactEventForScope(event *LogEvent, filter *RequestLogFilter) *LogEvent {
	if event == nil || filter == nil || !filter.RedactChannel {
		return event
	}

	redacted := *event
	switch payload := event.Data.(type) {
	case LogCreatedPayload:
		redactLogCreatedPayloadTextFields(&payload)
		payload.ProviderName = GenericProviderLabel(payload.Type, payload.Endpoint)
		payload.ChannelID = 0
		payload.ChannelUID = ""
		payload.ChannelName = ""
		payload.Domain = ""
		redacted.Data = payload
	case *LogCreatedPayload:
		cloned := *payload
		redactLogCreatedPayloadTextFields(&cloned)
		cloned.ProviderName = GenericProviderLabel(cloned.Type, cloned.Endpoint)
		cloned.ChannelID = 0
		cloned.ChannelUID = ""
		cloned.ChannelName = ""
		cloned.Domain = ""
		redacted.Data = &cloned
	case LogUpdatedPayload:
		redactLogUpdatedPayloadTextFields(&payload)
		payload.ProviderName = GenericProviderLabel(payload.Type, payload.Endpoint)
		payload.ChannelID = 0
		payload.ChannelUID = ""
		payload.ChannelName = ""
		payload.Domain = ""
		redacted.Data = payload
	case *LogUpdatedPayload:
		cloned := *payload
		redactLogUpdatedPayloadTextFields(&cloned)
		cloned.ProviderName = GenericProviderLabel(cloned.Type, cloned.Endpoint)
		cloned.ChannelID = 0
		cloned.ChannelUID = ""
		cloned.ChannelName = ""
		cloned.Domain = ""
		redacted.Data = &cloned
	case StatsPayload:
		payload.ByProvider = map[string]ProviderStats{}
		redacted.Data = payload
	case *StatsPayload:
		cloned := *payload
		cloned.ByProvider = map[string]ProviderStats{}
		redacted.Data = &cloned
	}
	return &redacted
}

func redactLogCreatedPayloadTextFields(payload *LogCreatedPayload) {
	if payload == nil {
		return
	}
	replacements := requestLogSensitiveTextReplacements(&RequestLog{
		ProviderName: payload.ProviderName,
		ChannelUID:   payload.ChannelUID,
		ChannelName:  payload.ChannelName,
		Domain:       payload.Domain,
	})
	payload.Error = replaceSensitiveTextValues(payload.Error, replacements)
	payload.UpstreamError = replaceSensitiveTextValues(payload.UpstreamError, replacements)
	payload.FailoverInfo = replaceSensitiveTextValues(payload.FailoverInfo, replacements)
}

func redactLogUpdatedPayloadTextFields(payload *LogUpdatedPayload) {
	if payload == nil {
		return
	}
	replacements := requestLogSensitiveTextReplacements(&RequestLog{
		ProviderName: payload.ProviderName,
		ChannelUID:   payload.ChannelUID,
		ChannelName:  payload.ChannelName,
		Domain:       payload.Domain,
	})
	payload.Error = replaceSensitiveTextValues(payload.Error, replacements)
	payload.UpstreamError = replaceSensitiveTextValues(payload.UpstreamError, replacements)
	payload.FailoverInfo = replaceSensitiveTextValues(payload.FailoverInfo, replacements)
}

// ToSSE formats the event as an SSE message
func (e *LogEvent) ToSSE() (string, error) {
	data, err := json.Marshal(e)
	if err != nil {
		return "", err
	}
	return "event: " + e.Type + "\ndata: " + string(data) + "\n\n", nil
}
