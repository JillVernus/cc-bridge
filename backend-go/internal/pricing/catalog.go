package pricing

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

const CatalogueURL = "https://raw.githubusercontent.com/BerriAI/litellm/main/model_prices_and_context_window.json"

// Only first-party model vendors, not router, cloud-hosted or subscription-plan rates.
var officialProviders = map[string]bool{
	"openai": true, "anthropic": true, "gemini": true, "deepseek": true,
	"xai": true, "mistral": true, "codestral": true, "cohere": true, "cohere_chat": true,
	"ai21": true, "moonshot": true, "minimax": true, "zai": true, "bigmodel": true,
	"inception": true, "meta": true, "meta_llama": true, "xiaomi_mimo": true,
	"qwen_ai_platform": true, "qwencloud": true, "dashscope": true,
}

var contextRateKey = regexp.MustCompile(`^(input_cost_per_token|output_cost_per_token|cache_creation_input_token_cost|cache_read_input_token_cost)_above_([0-9]+)k_tokens(_priority|_ultrafast)?$`)

type RefreshResult struct {
	Added   int           `json:"added"`
	Updated int           `json:"updated"`
	Skipped int           `json:"skipped"`
	Config  PricingConfig `json:"config"`
}

type catalogueEntry struct {
	// shortcut: separate reasoning, modality and tool rates need per-kind usage tracking before import.
	Provider               string   `json:"litellm_provider"`
	Mode                   string   `json:"mode"`
	Input                  *float64 `json:"input_cost_per_token"`
	Output                 *float64 `json:"output_cost_per_token"`
	CacheRead              *float64 `json:"cache_read_input_token_cost"`
	CacheCreation          *float64 `json:"cache_creation_input_token_cost"`
	PriorityInput          *float64 `json:"input_cost_per_token_priority"`
	PriorityOutput         *float64 `json:"output_cost_per_token_priority"`
	PriorityCacheRead      *float64 `json:"cache_read_input_token_cost_priority"`
	PriorityCacheCreation  *float64 `json:"cache_creation_input_token_cost_priority"`
	UltrafastInput         *float64 `json:"input_cost_per_token_ultrafast"`
	UltrafastOutput        *float64 `json:"output_cost_per_token_ultrafast"`
	UltrafastCacheRead     *float64 `json:"cache_read_input_token_cost_ultrafast"`
	UltrafastCacheCreation *float64 `json:"cache_creation_input_token_cost_ultrafast"`
}

func catalogueModelID(model string) string {
	// Keep Alibaba's regional APIs qualified; the same model ID has different regional rates.
	if prefix, _, ok := strings.Cut(model, "/"); ok && (prefix == "dashscope" || prefix == "qwencloud" || prefix == "qwen_ai_platform" || prefix == "bigmodel") {
		return model
	}
	if prefix, rest, ok := strings.Cut(model, "/"); ok && officialProviders[prefix] {
		return rest
	}
	return model
}

func perMillion(value *float64) *float64 {
	if value == nil {
		return floatPtr(0)
	}
	return floatPtr(*value * 1_000_000)
}

// Missing tier rates stay absent; zero is a separately configured price.
func optionalPerMillion(value *float64) *float64 {
	if value == nil {
		return nil
	}
	return perMillion(value)
}

func parseCatalogue(reader io.Reader) (map[string]ModelPricing, int, error) {
	var raw map[string]json.RawMessage
	if err := json.NewDecoder(reader).Decode(&raw); err != nil {
		return nil, 0, fmt.Errorf("decode pricing catalogue: %w", err)
	}
	models := make(map[string]ModelPricing)
	skipped := 0
	keys := slices.Sorted(maps.Keys(raw))
	for _, key := range keys {
		var entry catalogueEntry
		if err := json.Unmarshal(raw[key], &entry); err != nil || !officialProviders[entry.Provider] || (entry.Mode != "chat" && entry.Mode != "responses" && entry.Mode != "completion") || entry.Input == nil || entry.Output == nil {
			skipped++
			continue
		}
		price := ModelPricing{InputPrice: *perMillion(entry.Input), OutputPrice: *perMillion(entry.Output), CacheCreationPrice: perMillion(entry.CacheCreation), CacheReadPrice: perMillion(entry.CacheRead)}
		if entry.PriorityInput != nil || entry.PriorityOutput != nil || entry.PriorityCacheRead != nil || entry.PriorityCacheCreation != nil {
			price.Priority = &PriorityPricing{InputPrice: optionalPerMillion(entry.PriorityInput), OutputPrice: optionalPerMillion(entry.PriorityOutput), CacheReadPrice: optionalPerMillion(entry.PriorityCacheRead), CacheCreationPrice: optionalPerMillion(entry.PriorityCacheCreation)}
		}
		if entry.UltrafastInput != nil || entry.UltrafastOutput != nil || entry.UltrafastCacheRead != nil || entry.UltrafastCacheCreation != nil {
			price.Ultrafast = &PriorityPricing{InputPrice: optionalPerMillion(entry.UltrafastInput), OutputPrice: optionalPerMillion(entry.UltrafastOutput), CacheReadPrice: optionalPerMillion(entry.UltrafastCacheRead), CacheCreationPrice: optionalPerMillion(entry.UltrafastCacheCreation)}
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw[key], &fields); err != nil {
			return nil, skipped, err
		}
		tiers := make(map[int]*ContextPriceTier)
		priorityTiers := make(map[int]*ContextPriceTier)
		ultrafastTiers := make(map[int]*ContextPriceTier)
		for field, value := range fields {
			match := contextRateKey.FindStringSubmatch(field)
			if match == nil {
				continue
			}
			threshold, err := strconv.Atoi(match[2])
			if err != nil {
				return nil, skipped, fmt.Errorf("invalid context threshold for %s: %w", key, err)
			}
			var rate float64
			if err := json.Unmarshal(value, &rate); err != nil {
				return nil, skipped, fmt.Errorf("invalid context price for %s: %w", key, err)
			}
			targetTiers := tiers
			switch match[3] {
			case "_ultrafast":
				targetTiers = ultrafastTiers
			case "_priority":
				targetTiers = priorityTiers
			}
			threshold *= 1000
			if targetTiers[threshold] == nil {
				targetTiers[threshold] = &ContextPriceTier{AboveInputTokens: threshold}
			}
			switch match[1] {
			case "input_cost_per_token":
				targetTiers[threshold].InputPrice = perMillion(&rate)
			case "output_cost_per_token":
				targetTiers[threshold].OutputPrice = perMillion(&rate)
			case "cache_creation_input_token_cost":
				targetTiers[threshold].CacheCreationPrice = perMillion(&rate)
			case "cache_read_input_token_cost":
				targetTiers[threshold].CacheReadPrice = perMillion(&rate)
			}
		}
		for _, threshold := range slices.Sorted(maps.Keys(tiers)) {
			price.LongContextTiers = append(price.LongContextTiers, *tiers[threshold])
		}
		for _, group := range []struct {
			tiers map[int]*ContextPriceTier
			rates **PriorityPricing
		}{{priorityTiers, &price.Priority}, {ultrafastTiers, &price.Ultrafast}} {
			if len(group.tiers) == 0 {
				continue
			}
			if *group.rates == nil {
				*group.rates = &PriorityPricing{}
			}
			rates := *group.rates
			for _, threshold := range slices.Sorted(maps.Keys(group.tiers)) {
				rates.LongContextTiers = append(rates.LongContextTiers, *group.tiers[threshold])
			}
		}
		if err := validateModelPricing(price); err != nil {
			return nil, skipped, fmt.Errorf("invalid catalogue model %s: %w", key, err)
		}
		model := catalogueModelID(key)
		if _, exists := models[model]; exists && key != model {
			skipped++
			continue
		}
		models[model] = price
	}
	if len(models) == 0 {
		return nil, skipped, fmt.Errorf("catalogue contains no supported token prices")
	}
	return models, skipped, nil
}

func validateModelPricing(price ModelPricing) error {
	valid := func(rate float64) bool { return rate >= 0 && !math.IsNaN(rate) && !math.IsInf(rate, 0) }
	if !valid(price.InputPrice) || !valid(price.OutputPrice) {
		return fmt.Errorf("prices must be finite and nonnegative")
	}
	previous := 0
	for _, rate := range []*float64{price.CacheCreationPrice, price.CacheReadPrice} {
		if rate != nil && !valid(*rate) {
			return fmt.Errorf("cache prices must be finite and nonnegative")
		}
	}
	for _, tier := range price.LongContextTiers {
		if tier.AboveInputTokens <= previous {
			return fmt.Errorf("context thresholds must be positive and increasing")
		}
		previous = tier.AboveInputTokens
		for _, rate := range []*float64{tier.InputPrice, tier.OutputPrice, tier.CacheCreationPrice, tier.CacheReadPrice} {
			if rate != nil && !valid(*rate) {
				return fmt.Errorf("context prices must be finite and nonnegative")
			}
		}
	}
	for name, p := range map[string]*PriorityPricing{"priority": price.Priority, "ultrafast": price.Ultrafast} {
		if p == nil {
			continue
		}
		for _, rate := range []*float64{p.InputPrice, p.OutputPrice, p.CacheCreationPrice, p.CacheReadPrice} {
			if rate != nil && !valid(*rate) {
				return fmt.Errorf("%s prices must be finite and nonnegative", name)
			}
		}
		if err := validateModelPricing(ModelPricing{LongContextTiers: p.LongContextTiers}); err != nil {
			return fmt.Errorf("%s: %w", name, err)
		}
	}
	return nil
}

func (pm *PricingManager) RefreshCatalogue(ctx context.Context, client *http.Client) (*RefreshResult, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, CatalogueURL, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("fetch pricing catalogue: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("pricing catalogue returned HTTP %d", resp.StatusCode)
	}
	models, skipped, err := parseCatalogue(io.LimitReader(resp.Body, 16*1024*1024))
	if err != nil {
		return nil, err
	}
	pm.mu.Lock()
	defer pm.mu.Unlock()
	config := pm.config
	config.Models = maps.Clone(config.Models)
	if config.Models == nil {
		config.Models = make(map[string]ModelPricing)
	}
	result := &RefreshResult{Skipped: skipped}
	for model, price := range models {
		if old, ok := config.Models[model]; ok {
			price.BaseRateOnly, price.ExportToModels, price.Description = old.BaseRateOnly, old.ExportToModels, old.Description
			result.Updated++
		} else {
			hidden := false
			price.ExportToModels = &hidden
			result.Added++
		}
		config.Models[model] = price
	}
	// Existing provider-prefixed IDs must refresh too, without adding duplicate catalogue rows.
	for model, old := range pm.config.Models {
		if canonical := catalogueModelID(model); canonical != model {
			if price, ok := models[canonical]; ok {
				price.BaseRateOnly, price.ExportToModels, price.Description = old.BaseRateOnly, old.ExportToModels, old.Description
				config.Models[model] = price
				result.Updated++
			}
		}
	}
	config.Currency, config.Source, config.RefreshedAt = "USD", CatalogueURL, time.Now().UTC().Format(time.RFC3339)
	if err := pm.updateConfigLocked(config); err != nil {
		return nil, fmt.Errorf("save refreshed pricing: %w", err)
	}
	result.Config = config
	return result, nil
}
