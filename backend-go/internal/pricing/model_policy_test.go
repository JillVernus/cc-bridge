package pricing

import "testing"

func TestSelectBillingModel(t *testing.T) {
	for _, tc := range []struct {
		name                    string
		requestPricing          bool
		request, response, want string
		cost                    float64
	}{
		{"default uses B", false, "A", "B", "B", 5},
		{"request uses A", true, "A", "B", "A", 2},
		{"missing B price", false, "A", "unknown", "A", 2},
		{"no returned model", false, "A", "", "A", 2},
		{"returned prefix price", false, "A", "B-version", "B-version", 5},
		{"request mode never substitutes B", true, "unknown", "B", "unknown", 0},
		{"same model", true, "A", "A", "A", 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			pm := &PricingManager{config: PricingConfig{PriceByRequestModel: tc.requestPricing, Models: map[string]ModelPricing{
				"A": {InputPrice: 2}, "B": {InputPrice: 5},
			}}}
			model := pm.SelectModel(tc.request, tc.response)
			if model != tc.want {
				t.Fatalf("model = %q, want %q", model, tc.want)
			}
			if got := pm.CalculateCost(model, 1000000, 0, 0, 0); got != tc.cost {
				t.Fatalf("cost = %v, want %v", got, tc.cost)
			}
		})
	}
}
