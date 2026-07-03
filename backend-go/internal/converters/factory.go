package converters

// serviceType: "openai", "openaiold", "claude", "gemini", "responses"
func NewConverter(serviceType string) ResponsesConverter {
	switch serviceType {
	case "openai":
		return &OpenAIChatConverter{}
	case "openaiold":
		return &OpenAICompletionsConverter{}
	case "claude":
		return &ClaudeConverter{}
	case "gemini":
		return &GeminiConverter{}
	case "responses":
		return &ResponsesPassthroughConverter{}
	default:
		return &OpenAIChatConverter{}
	}
}
