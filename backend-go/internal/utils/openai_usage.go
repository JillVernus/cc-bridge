package utils

import "strings"

type OpenAIInputTokenBreakdown struct {
	InputTokens              int
	CacheCreationInputTokens int
	CacheReadInputTokens     int
}

func NormalizeOpenAIInputTokens(inputTokens, cachedTokens, cacheWriteTokens int, responseModel, requestModel string) OpenAIInputTokenBreakdown {
	inputTokens = max(inputTokens, 0)
	cachedTokens = max(cachedTokens, 0)
	cacheWriteTokens = max(cacheWriteTokens, 0)

	effectiveModel := strings.TrimSpace(responseModel)
	if effectiveModel == "" {
		effectiveModel = strings.TrimSpace(requestModel)
	}
	if !strings.HasPrefix(strings.ToLower(effectiveModel), "gpt-5.6") {
		cacheWriteTokens = 0
	}

	return OpenAIInputTokenBreakdown{
		InputTokens:              max(0, inputTokens-cachedTokens-cacheWriteTokens),
		CacheCreationInputTokens: cacheWriteTokens,
		CacheReadInputTokens:     cachedTokens,
	}
}
