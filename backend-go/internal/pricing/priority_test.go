package pricing

import (
	"math"
	"testing"
)

func TestPriorityCost(t *testing.T) {
	for _, tc := range []struct {
		name           string
		tokens, cached int
		baseOnly       bool
		want           float64
	}{
		{"base is 1.8x", 1000000, 0, true, 1.8 * 3.6},
		{"context threshold", 200000, 0, false, 0.2 * 1.8 * 3.6},
		{"above threshold", 200001, 0, false, 0.200001 * 7.2 * 3.6},
		{"cache crosses threshold", 100001, 100000, false, 0.100001*7.2*3.6 + 0.1*0.18},
		{"missing cache rate uses standard", 100001, 100000, true, 0.100001*1.8*3.6 + 0.1*0.1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := ModelPricing{InputPrice: 1, BaseRateOnly: tc.baseOnly, Priority: &PriorityPricing{InputPrice: floatPtr(1.8), OutputPrice: floatPtr(3.6), LongContextTiers: []ContextPriceTier{{AboveInputTokens: 200000, InputPrice: floatPtr(7.2), CacheReadPrice: floatPtr(0.18)}}}}
			pm := &PricingManager{config: PricingConfig{Models: map[string]ModelPricing{"test": p}}}
			got := pm.CalculateCostForServiceTier("test", tc.tokens, 0, 0, tc.cached, &PriceMultipliers{InputMultiplier: 3.6}, "priority")
			if math.Abs(got.TotalCost-tc.want) > 1e-10 {
				t.Fatalf("cost = %v want %v", got.TotalCost, tc.want)
			}
			if pm.config.Models["test"].Priority.CacheReadPrice != nil {
				t.Fatal("mutated priority base rate")
			}
		})
	}
	pm := &PricingManager{config: PricingConfig{Models: map[string]ModelPricing{"free": {Priority: &PriorityPricing{InputPrice: floatPtr(0)}}}}}
	if got := pm.CalculateCostForServiceTier("free", 100, 0, 0, 0, nil, "priority"); got.TotalCost != 0 {
		t.Fatal(got)
	}
	if got := pm.CalculateCostForServiceTier("missing", 100, 0, 0, 0, nil, "priority"); got.TotalCost != 0 {
		t.Fatal(got)
	}
}

func TestMissingPriorityInheritsStandardContextRates(t *testing.T) {
	pm := &PricingManager{config: PricingConfig{Models: map[string]ModelPricing{"test": {
		InputPrice: 2, OutputPrice: 10, CacheReadPrice: floatPtr(0.2),
		LongContextTiers: []ContextPriceTier{{AboveInputTokens: 200000, InputPrice: floatPtr(4), CacheReadPrice: floatPtr(0.4)}},
		Priority:         &PriorityPricing{OutputPrice: floatPtr(18)},
	}}}}
	got := pm.CalculateCostForServiceTier("test", 100001, 1000000, 0, 100000, nil, "priority")
	want := 0.100001*4 + 18 + 0.1*0.4
	if math.Abs(got.TotalCost-want) > 1e-10 {
		t.Fatalf("cost=%v want=%v", got.TotalCost, want)
	}
}
