package handlers

import (
	"sort"
	"time"

	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/gin-gonic/gin"
)

// OpenAI-compatible model object
type Model struct {
	ID      string `json:"id"`
	Object  string `json:"object"`
	Created int64  `json:"created"`
	OwnedBy string `json:"owned_by"`
}

// OpenAI-compatible model list response.
//
// Models is not part of the OpenAI shape. Codex CLI's model manager polls this
// same URL expecting ChatGPT's capability endpoint instead — a single `models`
// field whose entries are keyed by `slug` and carry ~38 capability fields
// (context_window, supported_reasoning_levels, tool_mode …), nothing like
// OpenAI's {id, object, created, owned_by}. Without the field its decode fails
// with `missing field 'models'` on every refresh, twice per session, logging the
// entire list as the error body.
//
// An empty list is deliberate: it decodes, so the error stops, and Codex falls
// back to whichever model the client already configured. Populating it would
// mean this bridge asserting a context window, reasoning levels and tool mode
// per model — values Codex then obeys — which it has no source for.
//
// It must serialise as `[]`, never `null`: the consumer is Rust serde, whose
// Vec<T> rejects null. Hence no `omitempty`, and always an initialised slice.
type ModelListResponse struct {
	Object string     `json:"object"`
	Data   []Model    `json:"data"`
	Models []struct{} `json:"models"`
}

// GetModels returns OpenAI-compatible model list from pricing config
func GetModels() gin.HandlerFunc {
	created := time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC).Unix()

	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}

		exportableModels := pm.GetExportableModels()

		// Extract model IDs and sort them
		modelIDs := make([]string, 0, len(exportableModels))
		for modelID := range exportableModels {
			modelIDs = append(modelIDs, modelID)
		}
		sort.Strings(modelIDs)

		// Build response
		models := make([]Model, 0, len(modelIDs))
		for _, id := range modelIDs {
			models = append(models, Model{
				ID:      id,
				Object:  "model",
				Created: created,
				OwnedBy: "cc-bridge",
			})
		}

		c.JSON(200, ModelListResponse{
			Object: "list",
			Data:   models,
			Models: make([]struct{}, 0),
		})
	}
}
