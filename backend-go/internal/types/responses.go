package types

type ResponsesRequest struct {
	Model              string      `json:"model"`
	Instructions       string      `json:"instructions,omitempty"`
	Input              interface{} `json:"input"`
	PromptCacheKey     string      `json:"prompt_cache_key,omitempty"`
	PreviousResponseID string      `json:"previous_response_id,omitempty"`
	Store              *bool       `json:"store,omitempty"`
	MaxTokens          int         `json:"max_tokens,omitempty"`
	Temperature        float64     `json:"temperature,omitempty"`
	TopP               float64     `json:"top_p,omitempty"`
	FrequencyPenalty   float64     `json:"frequency_penalty,omitempty"`
	PresencePenalty    float64     `json:"presence_penalty,omitempty"`
	Stream             bool        `json:"stream,omitempty"`
	Stop               interface{} `json:"stop,omitempty"`
	User               string      `json:"user,omitempty"`
	StreamOptions      interface{} `json:"stream_options,omitempty"`
}

type ResponsesItem struct {
	Type    string      `json:"type"` // message, text, tool_call, tool_result
	Role    string      `json:"role,omitempty"`
	Content interface{} `json:"content"`
	ToolUse *ToolUse    `json:"tool_use,omitempty"`
}

type ContentBlock struct {
	Type string `json:"type"` // input_text, output_text
	Text string `json:"text"`
}

type ToolUse struct {
	ID    string      `json:"id"`
	Name  string      `json:"name"`
	Input interface{} `json:"input"`
}

type ResponsesResponse struct {
	ID         string          `json:"id"`
	Model      string          `json:"model"`
	Output     []ResponsesItem `json:"output"`
	Status     string          `json:"status"` // completed, failed
	PreviousID string          `json:"previous_id,omitempty"`
	Usage      ResponsesUsage  `json:"usage"`
	Created    int64           `json:"created,omitempty"`
}

type ResponsesUsage struct {
	PromptTokens     int `json:"prompt_tokens"`
	CompletionTokens int `json:"completion_tokens"`
	TotalTokens      int `json:"total_tokens"`
}

type ResponsesStreamEvent struct {
	ID         string          `json:"id,omitempty"`
	Model      string          `json:"model,omitempty"`
	Output     []ResponsesItem `json:"output,omitempty"`
	Status     string          `json:"status,omitempty"`
	PreviousID string          `json:"previous_id,omitempty"`
	Usage      *ResponsesUsage `json:"usage,omitempty"`
	Type       string          `json:"type,omitempty"` // delta, done
	Delta      *ResponsesDelta `json:"delta,omitempty"`
}

type ResponsesDelta struct {
	Type    string      `json:"type,omitempty"`
	Content interface{} `json:"content,omitempty"`
}
