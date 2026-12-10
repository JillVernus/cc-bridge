package pricing

import (
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"maps"
	"os"
	"strings"
	"sync"

	"github.com/fsnotify/fsnotify"
)

type ModelPricing struct {
	Priority           *PriorityPricing   `json:"priority,omitempty"`
	Ultrafast          *PriorityPricing   `json:"ultrafast,omitempty"`
	InputPrice         float64            `json:"inputPrice"`
	OutputPrice        float64            `json:"outputPrice"`
	CacheCreationPrice *float64           `json:"cacheCreationPrice"`
	CacheReadPrice     *float64           `json:"cacheReadPrice"`
	Description        string             `json:"description,omitempty"`
	ExportToModels     *bool              `json:"exportToModels,omitempty"`
	LongContextTiers   []ContextPriceTier `json:"longContextTiers,omitempty"`
	BaseRateOnly       bool               `json:"baseRateOnly,omitempty"`
}

type PriorityPricing struct {
	InputPrice         *float64           `json:"inputPrice"`
	OutputPrice        *float64           `json:"outputPrice"`
	CacheCreationPrice *float64           `json:"cacheCreationPrice"`
	CacheReadPrice     *float64           `json:"cacheReadPrice"`
	LongContextTiers   []ContextPriceTier `json:"longContextTiers,omitempty"`
}

type ContextPriceTier struct {
	AboveInputTokens   int      `json:"aboveInputTokens"`
	InputPrice         *float64 `json:"inputPrice,omitempty"`
	OutputPrice        *float64 `json:"outputPrice,omitempty"`
	CacheCreationPrice *float64 `json:"cacheCreationPrice,omitempty"`
	CacheReadPrice     *float64 `json:"cacheReadPrice,omitempty"`
}

type PricingConfig struct {
	PriceByRequestModel bool                    `json:"priceByRequestModel"`
	Models              map[string]ModelPricing `json:"models"`
	Currency            string                  `json:"currency"`
	Source              string                  `json:"source,omitempty"`
	RefreshedAt         string                  `json:"refreshedAt,omitempty"`
}

type PricingManager struct {
	mu         sync.RWMutex
	config     PricingConfig
	configFile string
	watcher    *fsnotify.Watcher
	dbStorage  *DBPricingStorage // Database storage adapter (nil if using JSON-only mode)
}

var (
	globalManager    *PricingManager
	once             sync.Once
	ErrModelNotFound = errors.New("model pricing not found")
)

func GetManager() *PricingManager {
	return globalManager
}

func InitManager(configFile string) (*PricingManager, error) {
	var initErr error
	once.Do(func() {
		pm := &PricingManager{
			configFile: configFile,
		}

		if err := pm.loadConfig(); err != nil {
			log.Printf("⚠️ Failed to load pricing config, using default config: %v", err)
			pm.config = getDefaultPricingConfig()
		}

		if err := pm.startWatcher(); err != nil {
			log.Printf("⚠️ failed to start pricing config watcher: %v", err)
		}

		globalManager = pm
	})
	return globalManager, initErr
}

func (pm *PricingManager) loadConfig() error {
	pm.mu.Lock()
	defer pm.mu.Unlock()

	data, err := os.ReadFile(pm.configFile)
	if err != nil {
		return err
	}

	var config PricingConfig
	if err := json.Unmarshal(data, &config); err != nil {
		return err
	}

	pm.config = config
	log.Printf("✅ pricing config loaded: %d models", len(config.Models))
	return nil
}

func (pm *PricingManager) startWatcher() error {
	watcher, err := fsnotify.NewWatcher()
	if err != nil {
		return err
	}

	pm.watcher = watcher

	go func() {
		for {
			select {
			case event, ok := <-watcher.Events:
				if !ok {
					return
				}
				if event.Op&fsnotify.Write == fsnotify.Write {
					log.Printf("📝 pricing config file changed; reloading...")
					if err := pm.loadConfig(); err != nil {
						log.Printf("⚠️ failed to reload pricing config: %v", err)
					}
				}
			case err, ok := <-watcher.Errors:
				if !ok {
					return
				}
				log.Printf("⚠️ pricing config watcher error: %v", err)
			}
		}
	}()

	return watcher.Add(pm.configFile)
}

type CostBreakdown struct {
	InputCost         float64 `json:"inputCost"`
	OutputCost        float64 `json:"outputCost"`
	CacheCreationCost float64 `json:"cacheCreationCost"`
	CacheReadCost     float64 `json:"cacheReadCost"`
	TotalCost         float64 `json:"totalCost"`
}

type PriceMultipliers struct {
	InputMultiplier         float64
	OutputMultiplier        float64
	CacheCreationMultiplier float64
	CacheReadMultiplier     float64
}

func getEffectiveMultiplier(m float64) float64 {
	if m == 0 {
		return 1.0
	}
	return m
}

func (pm *PricingManager) CalculateCost(model string, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int) float64 {
	breakdown := pm.CalculateCostWithBreakdown(model, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens, nil)
	return breakdown.TotalCost
}

func (pm *PricingManager) CalculateCostWithBreakdown(model string, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int, multipliers *PriceMultipliers) CostBreakdown {
	return pm.CalculateCostForServiceTier(model, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens, multipliers, "")
}

// Missing priority rates use the corresponding standard rates, including context tiers.
func (pm *PricingManager) CalculateCostForServiceTier(model string, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int, multipliers *PriceMultipliers, serviceTier string) CostBreakdown {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	result := CostBreakdown{}

	pricing := pm.findPricing(model)
	if pricing == nil {
		return result
	}
	return calculateCost(*pricing, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens, multipliers, serviceTier)
}

func calculateCost(price ModelPricing, inputTokens, outputTokens, cacheCreationTokens, cacheReadTokens int, multipliers *PriceMultipliers, serviceTier string) CostBreakdown {
	result := CostBreakdown{}
	pricing := &price
	effective := *pricing
	if !pricing.BaseRateOnly {
		promptTokens := inputTokens + cacheCreationTokens + cacheReadTokens
		for _, tier := range pricing.LongContextTiers {
			if promptTokens <= tier.AboveInputTokens {
				break
			}
			if tier.InputPrice != nil {
				effective.InputPrice = *tier.InputPrice
			}
			if tier.OutputPrice != nil {
				effective.OutputPrice = *tier.OutputPrice
			}
			if tier.CacheCreationPrice != nil {
				effective.CacheCreationPrice = tier.CacheCreationPrice
			}
			if tier.CacheReadPrice != nil {
				effective.CacheReadPrice = tier.CacheReadPrice
			}
		}
	}
	// Resolve standard cache defaults before priority overrides so absent priority cache rates stay standard.
	if effective.CacheCreationPrice == nil {
		effective.CacheCreationPrice = floatPtr(effective.InputPrice * 1.25)
	}
	if effective.CacheReadPrice == nil {
		effective.CacheReadPrice = floatPtr(effective.InputPrice * 0.1)
	}
	var p *PriorityPricing
	switch serviceTier {
	case "fast", "priority":
		p = price.Priority
	case "ultrafast":
		p = price.Ultrafast
	}
	if p != nil {
		rates := []ContextPriceTier{{InputPrice: p.InputPrice, OutputPrice: p.OutputPrice, CacheCreationPrice: p.CacheCreationPrice, CacheReadPrice: p.CacheReadPrice}}
		if !price.BaseRateOnly {
			rates = append(rates, p.LongContextTiers...)
		}
		for _, tier := range rates {
			if tier.AboveInputTokens > 0 && inputTokens+cacheCreationTokens+cacheReadTokens <= tier.AboveInputTokens {
				break
			}
			if tier.InputPrice != nil {
				effective.InputPrice = *tier.InputPrice
			}
			if tier.OutputPrice != nil {
				effective.OutputPrice = *tier.OutputPrice
			}
			if tier.CacheCreationPrice != nil {
				effective.CacheCreationPrice = tier.CacheCreationPrice
			}
			if tier.CacheReadPrice != nil {
				effective.CacheReadPrice = tier.CacheReadPrice
			}
		}
	}
	pricing = &effective

	inputMult := 1.0
	outputMult := 1.0
	cacheCreationMult := 1.0
	cacheReadMult := 1.0
	if multipliers != nil {
		inputMult = getEffectiveMultiplier(multipliers.InputMultiplier)
		outputMult = getEffectiveMultiplier(multipliers.OutputMultiplier)
		cacheCreationMult = getEffectiveMultiplier(multipliers.CacheCreationMultiplier)
		cacheReadMult = getEffectiveMultiplier(multipliers.CacheReadMultiplier)
	}

	result.InputCost = float64(inputTokens) * pricing.InputPrice * inputMult / 1_000_000
	result.OutputCost = float64(outputTokens) * pricing.OutputPrice * outputMult / 1_000_000

	result.CacheCreationCost = float64(cacheCreationTokens) * *pricing.CacheCreationPrice * cacheCreationMult / 1_000_000
	result.CacheReadCost = float64(cacheReadTokens) * *pricing.CacheReadPrice * cacheReadMult / 1_000_000

	result.TotalCost = result.InputCost + result.OutputCost + result.CacheCreationCost + result.CacheReadCost

	return result
}

// SelectModel keeps billing policy consistent across HTTP, WebSocket and continuation rounds.
func (pm *PricingManager) SelectModel(requestModel, responseModel string) string {
	if pm == nil {
		if responseModel != "" {
			return responseModel
		}
		return requestModel
	}
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	if pm.config.PriceByRequestModel || responseModel == "" || (pm.findPricing(responseModel) == nil && requestModel != "") {
		return requestModel
	}
	return responseModel
}

func (pm *PricingManager) SetPriceByRequestModel(enabled bool) error {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	config := pm.config
	config.PriceByRequestModel = enabled
	return pm.updateConfigLocked(config)
}

func (pm *PricingManager) HasPricing(model string) bool {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return pm.findPricing(model) != nil
}

func (pm *PricingManager) findPricing(model string) *ModelPricing {
	if pricing, ok := pm.config.Models[model]; ok {
		return &pricing
	}

	var best *ModelPricing
	longest := -1
	for _, caseSensitive := range []bool{true, false} {
		for pattern, price := range pm.config.Models {
			candidate, prefix := model, pattern
			if !caseSensitive {
				candidate, prefix = strings.ToLower(model), strings.ToLower(pattern)
			}
			if len(pattern) > longest && strings.HasPrefix(candidate, prefix) {
				p := price
				best, longest = &p, len(pattern)
			}
		}
		if best != nil {
			return best
		}
	}
	return best
}

func (pm *PricingManager) GetConfig() PricingConfig {
	pm.mu.RLock()
	defer pm.mu.RUnlock()
	return pm.config
}

func (pm *PricingManager) GetExportableModels() map[string]ModelPricing {
	pm.mu.RLock()
	defer pm.mu.RUnlock()

	result := make(map[string]ModelPricing)
	for modelID, pricing := range pm.config.Models {
		if pricing.ExportToModels == nil || *pricing.ExportToModels {
			result[modelID] = pricing
		}
	}
	return result
}

// SetDBStorage sets the database storage adapter for write-through caching
func (pm *PricingManager) SetDBStorage(dbStorage *DBPricingStorage) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.dbStorage = dbStorage
	// Disable file watcher when using database storage (polling handles sync)
	if pm.watcher != nil {
		pm.watcher.Close()
		pm.watcher = nil
	}
}

// UpdateConfigFromDB replaces the in-memory config with data loaded from the database.
// This is called during startup to ensure the manager has the latest DB state.
func (pm *PricingManager) UpdateConfigFromDB(config PricingConfig) {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	pm.config = config
}

func (pm *PricingManager) UpdateConfig(config PricingConfig) error {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	return pm.updateConfigLocked(config)
}

func (pm *PricingManager) updateConfigLocked(config PricingConfig) error {
	for model, price := range config.Models {
		if err := validateModelPricing(price); err != nil {
			return fmt.Errorf("model %s: %w", model, err)
		}
	}
	// When using database storage, write to DB instead of JSON file
	if pm.dbStorage != nil {
		if err := pm.dbStorage.SaveConfigToDB(config); err != nil {
			return err
		}
		pm.config = config
		return nil
	}

	// JSON-only mode: write to file
	data, err := json.MarshalIndent(config, "", "  ")
	if err != nil {
		return err
	}

	if err := os.WriteFile(pm.configFile, data, 0644); err != nil {
		return err
	}

	pm.config = config
	return nil
}

// SetBaseRateOnly changes the switch without sending stale prices back over a concurrent refresh.
func (pm *PricingManager) SetBaseRateOnly(model string, baseRateOnly bool) error {
	pm.mu.Lock()
	defer pm.mu.Unlock()
	price, ok := pm.config.Models[model]
	if !ok {
		return fmt.Errorf("%w: %s", ErrModelNotFound, model)
	}
	price.BaseRateOnly = baseRateOnly
	config := pm.config
	config.Models = maps.Clone(config.Models)
	config.Models[model] = price
	return pm.updateConfigLocked(config)
}

func (pm *PricingManager) Close() error {
	if pm.watcher != nil {
		return pm.watcher.Close()
	}
	return nil
}

func GetDefaultPricingConfig() PricingConfig {
	return getDefaultPricingConfig()
}

func floatPtr(v float64) *float64 {
	return &v
}

func getDefaultPricingConfig() PricingConfig {
	return PricingConfig{
		Currency: "USD",
		Models: map[string]ModelPricing{
			"claude-opus-4-5": {
				InputPrice:         5.0,
				OutputPrice:        25.0,
				CacheCreationPrice: floatPtr(6.25),
				CacheReadPrice:     floatPtr(0.50),
				Description:        "Claude Opus 4.5",
			},
			"claude-sonnet-4-5": {
				InputPrice:         3.0,
				OutputPrice:        15.0,
				CacheCreationPrice: floatPtr(3.75),
				CacheReadPrice:     floatPtr(0.30),
				Description:        "Claude Sonnet 4.5",
			},
			"claude-haiku-4-5": {
				InputPrice:         1.0,
				OutputPrice:        5.0,
				CacheCreationPrice: floatPtr(1.25),
				CacheReadPrice:     floatPtr(0.10),
				Description:        "Claude Haiku 4.5",
			},
			"gpt-5.1": {
				InputPrice:  1.25,
				OutputPrice: 10.0,
				Description: "GPT-5.1",
			},
			"gpt-5.1-codex": {
				InputPrice:  1.25,
				OutputPrice: 10.0,
				Description: "GPT-5.1 Codex",
			},
		},
	}
}
