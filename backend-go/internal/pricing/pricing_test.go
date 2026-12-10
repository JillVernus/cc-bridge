package pricing

import "testing"

func TestServiceTierPricingFallbackAndMultipliers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		tier  string
		rates *PriorityPricing
		want  float64
	}{
		{"standard ignores priority", "", &PriorityPricing{InputPrice: floatPtr(99)}, 20},
		{"priority absent uses standard", "priority", nil, 20},
		{"partial priority uses standard cache and output", "priority", &PriorityPricing{InputPrice: floatPtr(3.6)}, 23.2},
		{"explicit zero is free", "priority", &PriorityPricing{InputPrice: floatPtr(0), OutputPrice: floatPtr(0), CacheCreationPrice: floatPtr(0), CacheReadPrice: floatPtr(0)}, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pm := &PricingManager{config: PricingConfig{Models: map[string]ModelPricing{"test": {InputPrice: 2, OutputPrice: 4, CacheCreationPrice: floatPtr(3), CacheReadPrice: floatPtr(1), Priority: tc.rates}}}}
			got := pm.CalculateCostForServiceTier("test", 1000000, 1000000, 1000000, 1000000, &PriceMultipliers{InputMultiplier: 2, OutputMultiplier: 2, CacheCreationMultiplier: 2, CacheReadMultiplier: 2}, tc.tier)
			if got.TotalCost != tc.want {
				t.Fatalf("got %v want %v", got.TotalCost, tc.want)
			}
		})
	}
}
