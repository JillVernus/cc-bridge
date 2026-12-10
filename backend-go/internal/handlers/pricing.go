package handlers

import (
	"errors"
	"maps"
	"math"
	"net/http"
	"sort"
	"time"

	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/gin-gonic/gin"
)

// ModelCatalogEntry is one row of the read-only model catalog.
//
// CacheCreationPrice/CacheReadPrice stay nullable so the page can tell a
// configured price from an absent one, while the Effective* fields carry the
// price that billing actually applies — for an absent price that is the
// derived fallback, which the admin pricing table renders as "-".
type ModelCatalogEntry struct {
	Priority                    *pricing.PriorityPricing   `json:"priority,omitempty"`
	Ultrafast                   *pricing.PriorityPricing   `json:"ultrafast,omitempty"`
	ID                          string                     `json:"id"`
	Description                 string                     `json:"description,omitempty"`
	InputPrice                  float64                    `json:"inputPrice"`
	OutputPrice                 float64                    `json:"outputPrice"`
	CacheCreationPrice          *float64                   `json:"cacheCreationPrice"`
	CacheReadPrice              *float64                   `json:"cacheReadPrice"`
	EffectiveCacheCreationPrice float64                    `json:"effectiveCacheCreationPrice"`
	EffectiveCacheReadPrice     float64                    `json:"effectiveCacheReadPrice"`
	CacheCreationDerived        bool                       `json:"cacheCreationDerived"`
	CacheReadDerived            bool                       `json:"cacheReadDerived"`
	ExportedToModelsAPI         bool                       `json:"exportedToModelsAPI"`
	LongContextTiers            []pricing.ContextPriceTier `json:"longContextTiers,omitempty"`
	BaseRateOnly                bool                       `json:"baseRateOnly,omitempty"`
}

// No currency field: the system bills in credits, not in the currency named by
// the pricing config, so reporting that field here would denominate the catalog
// in something nothing is charged in. One credit is worth one dollar.
type ModelCatalogResponse struct {
	Models []ModelCatalogEntry `json:"models"`
}

// GetModelCatalog returns every priced model with its list prices. It is
// read-only and registered for any authenticated portal session, unlike the
// admin-only /api/pricing routes below, so a normal user can see which models
// are priced and what they cost.
func GetModelCatalog() gin.HandlerFunc {
	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}

		config := pm.GetConfig()

		modelIDs := make([]string, 0, len(config.Models))
		for modelID := range config.Models {
			modelIDs = append(modelIDs, modelID)
		}
		sort.Strings(modelIDs)

		models := make([]ModelCatalogEntry, 0, len(modelIDs))
		for _, modelID := range modelIDs {
			modelPricing := config.Models[modelID]
			cacheCreation, cacheRead := effectiveCachePrices(pm, modelID)
			models = append(models, ModelCatalogEntry{
				ID:                          modelID,
				Priority:                    modelPricing.Priority,
				Ultrafast:                   modelPricing.Ultrafast,
				Description:                 modelPricing.Description,
				InputPrice:                  modelPricing.InputPrice,
				OutputPrice:                 modelPricing.OutputPrice,
				CacheCreationPrice:          modelPricing.CacheCreationPrice,
				CacheReadPrice:              modelPricing.CacheReadPrice,
				EffectiveCacheCreationPrice: cacheCreation,
				EffectiveCacheReadPrice:     cacheRead,
				CacheCreationDerived:        modelPricing.CacheCreationPrice == nil,
				CacheReadDerived:            modelPricing.CacheReadPrice == nil,
				ExportedToModelsAPI:         modelPricing.ExportToModels == nil || *modelPricing.ExportToModels,
				LongContextTiers:            modelPricing.LongContextTiers,
				BaseRateOnly:                modelPricing.BaseRateOnly,
			})
		}

		c.JSON(200, ModelCatalogResponse{Models: models})
	}
}

func RefreshPricing() gin.HandlerFunc {
	client := &http.Client{Timeout: 30 * time.Second}
	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}
		result, err := pm.RefreshCatalogue(c.Request.Context(), client)
		if err != nil {
			c.JSON(502, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, result)
	}
}

func SetPricingModelPolicy() gin.HandlerFunc {
	return func(c *gin.Context) {
		var req struct {
			PriceByRequestModel *bool `json:"priceByRequestModel" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(http.StatusBadRequest, gin.H{"error": err.Error()})
			return
		}
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Pricing manager not initialized"})
			return
		}
		if err := pm.SetPriceByRequestModel(*req.PriceByRequestModel); err != nil {
			c.JSON(http.StatusInternalServerError, gin.H{"error": "Failed to save pricing policy: " + err.Error()})
			return
		}
		c.JSON(http.StatusOK, gin.H{"message": "Pricing policy updated"})
	}
}

func SetBaseRateOnly() gin.HandlerFunc {
	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}
		var req struct {
			Model        string `json:"model" binding:"required"`
			BaseRateOnly *bool  `json:"baseRateOnly" binding:"required"`
		}
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Model and baseRateOnly are required"})
			return
		}
		if err := pm.SetBaseRateOnly(req.Model, *req.BaseRateOnly); err != nil {
			if errors.Is(err, pricing.ErrModelNotFound) {
				c.JSON(404, gin.H{"error": err.Error()})
				return
			}
			c.JSON(500, gin.H{"error": err.Error()})
			return
		}
		c.JSON(200, gin.H{"message": "Long-context pricing updated"})
	}
}

// effectiveCachePrices scales a one-token quote to show base cache rates without
// accidentally crossing a long-context threshold. Reading the prices
// back out of the cost calculation keeps the derived fallbacks (input × 1.25
// and input × 0.1) in one place instead of restating those factors here.
//
// Rounding drops the float noise those multiplications leave behind (a $3.00
// input price derives 0.30000000000000004 for cache reads); 6 decimals of a
// $/1M-token price is far finer than any billed amount.
func effectiveCachePrices(pm *pricing.PricingManager, modelID string) (cacheCreation, cacheRead float64) {
	breakdown := pm.CalculateCostWithBreakdown(modelID, 0, 0, 1, 1, nil)
	return roundPrice(breakdown.CacheCreationCost * 1_000_000), roundPrice(breakdown.CacheReadCost * 1_000_000)
}

func roundPrice(price float64) float64 {
	return math.Round(price*1e6) / 1e6
}

func GetPricing() gin.HandlerFunc {
	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}

		config := pm.GetConfig()
		c.JSON(200, config)
	}
}

func UpdatePricing() gin.HandlerFunc {
	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}

		var config pricing.PricingConfig
		if err := c.ShouldBindJSON(&config); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body: " + err.Error()})
			return
		}

		if config.Models == nil {
			config.Models = make(map[string]pricing.ModelPricing)
		}
		if config.Currency == "" {
			config.Currency = "USD"
		}

		if err := pm.UpdateConfig(config); err != nil {
			c.JSON(500, gin.H{"error": "Failed to save pricing config: " + err.Error()})
			return
		}

		c.JSON(200, gin.H{
			"message": "Pricing config updated",
			"config":  config,
		})
	}
}

// modelPricingRequest is the request body for adding/updating/deleting model pricing.
// Model name is in the body (not URL path) to support names containing "/".
type modelPricingRequest struct {
	Model string `json:"model" binding:"required"`
	pricing.ModelPricing
}

// cloneModels copies the pricing map before a mutation.
//
// GetConfig copies the config struct but hands back the manager's live map, and
// it returns with the lock released. Mutating that map in place therefore races
// with every reader that does not hold the lock — GetPricing serialising the
// config, GetModelCatalog iterating it, and GetExportableModels serving
// /v1/models to proxy clients. A concurrent map read and write is a fatal
// runtime throw, not a recoverable panic: it takes the whole process down,
// dropping every in-flight stream. Mutating a copy and swapping it in through
// UpdateConfig (which holds the write lock) keeps the shared map immutable, so
// readers stay safe.
func cloneModels(models map[string]pricing.ModelPricing) map[string]pricing.ModelPricing {
	// Not maps.Clone: it returns nil for a nil map, and the add path needs a
	// writable map even when no pricing has ever been configured.
	clone := make(map[string]pricing.ModelPricing, len(models)+1)
	maps.Copy(clone, models)
	return clone
}

func AddModelPricing() gin.HandlerFunc {
	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}

		var req modelPricingRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body: " + err.Error()})
			return
		}

		config := pm.GetConfig()
		config.Models = cloneModels(config.Models)
		config.Models[req.Model] = req.ModelPricing

		if err := pm.UpdateConfig(config); err != nil {
			c.JSON(500, gin.H{"error": "Failed to save pricing config: " + err.Error()})
			return
		}

		c.JSON(200, gin.H{
			"message": "Model pricing updated",
			"model":   req.Model,
			"pricing": req.ModelPricing,
		})
	}
}

func DeleteModelPricing() gin.HandlerFunc {
	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}

		var req modelPricingRequest
		if err := c.ShouldBindJSON(&req); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body: " + err.Error()})
			return
		}

		config := pm.GetConfig()
		if _, exists := config.Models[req.Model]; !exists {
			c.JSON(404, gin.H{"error": "Model not found"})
			return
		}

		config.Models = cloneModels(config.Models)
		delete(config.Models, req.Model)

		if err := pm.UpdateConfig(config); err != nil {
			c.JSON(500, gin.H{"error": "Failed to save pricing config: " + err.Error()})
			return
		}

		c.JSON(200, gin.H{
			"message": "Model pricing deleted",
			"model":   req.Model,
		})
	}
}

// AddModelPricingLegacy is a backward-compatible handler for PUT /pricing/models/:model.
// It reads the model name from the URL path param and the pricing fields from the body,
// then applies the same logic as AddModelPricing.
func AddModelPricingLegacy() gin.HandlerFunc {
	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}

		modelName := c.Param("model")
		if modelName == "" {
			c.JSON(400, gin.H{"error": "Model name is required"})
			return
		}

		var modelPricing pricing.ModelPricing
		if err := c.ShouldBindJSON(&modelPricing); err != nil {
			c.JSON(400, gin.H{"error": "Invalid request body: " + err.Error()})
			return
		}

		config := pm.GetConfig()
		config.Models = cloneModels(config.Models)
		config.Models[modelName] = modelPricing

		if err := pm.UpdateConfig(config); err != nil {
			c.JSON(500, gin.H{"error": "Failed to save pricing config: " + err.Error()})
			return
		}

		c.JSON(200, gin.H{
			"message": "Model pricing updated",
			"model":   modelName,
			"pricing": modelPricing,
		})
	}
}

// DeleteModelPricingLegacy is a backward-compatible handler for DELETE /pricing/models/:model.
// It reads the model name from the URL path param, then applies the same logic as DeleteModelPricing.
func DeleteModelPricingLegacy() gin.HandlerFunc {
	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}

		modelName := c.Param("model")
		if modelName == "" {
			c.JSON(400, gin.H{"error": "Model name is required"})
			return
		}

		config := pm.GetConfig()
		if _, exists := config.Models[modelName]; !exists {
			c.JSON(404, gin.H{"error": "Model not found"})
			return
		}

		config.Models = cloneModels(config.Models)
		delete(config.Models, modelName)

		if err := pm.UpdateConfig(config); err != nil {
			c.JSON(500, gin.H{"error": "Failed to save pricing config: " + err.Error()})
			return
		}

		c.JSON(200, gin.H{
			"message": "Model pricing deleted",
			"model":   modelName,
		})
	}
}

func ResetPricingToDefault() gin.HandlerFunc {
	return func(c *gin.Context) {
		pm := pricing.GetManager()
		if pm == nil {
			c.JSON(500, gin.H{"error": "Pricing manager not initialized"})
			return
		}

		defaultConfig := pricing.GetDefaultPricingConfig()
		defaultConfig.PriceByRequestModel = pm.GetConfig().PriceByRequestModel
		if err := pm.UpdateConfig(defaultConfig); err != nil {
			c.JSON(500, gin.H{"error": "Failed to reset pricing config: " + err.Error()})
			return
		}

		c.JSON(200, gin.H{
			"message": "Pricing config reset to defaults",
			"config":  defaultConfig,
		})
	}
}
