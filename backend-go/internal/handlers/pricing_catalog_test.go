package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/pricing"
	"github.com/gin-gonic/gin"
)

func floatPtr(v float64) *float64 {
	return &v
}

// TestGetModelCatalog covers what the portal page cannot work out for itself:
// the order of the rows, and the cache prices that billing derives when the
// config leaves them out — the admin pricing table shows those as "-", but they
// are charged all the same.
func TestGetModelCatalog(t *testing.T) {
	gin.SetMode(gin.TestMode)

	exported := true
	notExported := false
	setCatalogTestPricing(t, pricing.PricingConfig{
		Currency: "USD",
		Models: map[string]pricing.ModelPricing{
			"zeta-1": {
				InputPrice:  0.5,
				OutputPrice: 1.5,
				Description: "Sorted last",
			},
			"alpha-1": {
				InputPrice:         3,
				OutputPrice:        15,
				CacheCreationPrice: floatPtr(3.75),
				CacheReadPrice:     floatPtr(0.3),
				Description:        "Fully priced",
				ExportToModels:     &exported,
			},
			"derived-1": {
				// No cache prices: billing falls back to input × 1.25 and input × 0.1.
				InputPrice:  3,
				OutputPrice: 15,
			},
			"hidden-1": {
				InputPrice:     1,
				OutputPrice:    2,
				ExportToModels: &notExported,
			},
		},
	})

	router := gin.New()
	router.GET("/api/models/catalog", GetModelCatalog())

	req := httptest.NewRequest(http.MethodGet, "/api/models/catalog", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}

	var got ModelCatalogResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatalf("unmarshal: %v (body: %s)", err, rec.Body.String())
	}

	t.Run("models are sorted by id", func(t *testing.T) {
		want := []string{"alpha-1", "derived-1", "hidden-1", "zeta-1"}
		if len(got.Models) != len(want) {
			t.Fatalf("got %d models, want %d: %+v", len(got.Models), len(want), got.Models)
		}
		for i, id := range want {
			if got.Models[i].ID != id {
				t.Errorf("models[%d].id = %q, want %q", i, got.Models[i].ID, id)
			}
		}
	})

	byID := make(map[string]ModelCatalogEntry, len(got.Models))
	for _, entry := range got.Models {
		byID[entry.ID] = entry
	}

	tests := []struct {
		name  string
		model string
		want  ModelCatalogEntry
	}{
		{
			name:  "configured cache prices are reported as configured",
			model: "alpha-1",
			want: ModelCatalogEntry{
				ID:                          "alpha-1",
				Description:                 "Fully priced",
				InputPrice:                  3,
				OutputPrice:                 15,
				CacheCreationPrice:          floatPtr(3.75),
				CacheReadPrice:              floatPtr(0.3),
				EffectiveCacheCreationPrice: 3.75,
				EffectiveCacheReadPrice:     0.3,
				ExportedToModelsAPI:         true,
			},
		},
		{
			name:  "absent cache prices resolve to the derived fallbacks",
			model: "derived-1",
			want: ModelCatalogEntry{
				ID:          "derived-1",
				InputPrice:  3,
				OutputPrice: 15,
				// input × 1.25 and input × 0.1, with the float noise of 3 × 0.1 rounded off.
				EffectiveCacheCreationPrice: 3.75,
				EffectiveCacheReadPrice:     0.3,
				CacheCreationDerived:        true,
				CacheReadDerived:            true,
				ExportedToModelsAPI:         true,
			},
		},
		{
			name:  "exportToModels false is passed through",
			model: "hidden-1",
			want: ModelCatalogEntry{
				ID:                          "hidden-1",
				InputPrice:                  1,
				OutputPrice:                 2,
				EffectiveCacheCreationPrice: 1.25,
				EffectiveCacheReadPrice:     0.1,
				CacheCreationDerived:        true,
				CacheReadDerived:            true,
				ExportedToModelsAPI:         false,
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			entry, ok := byID[tt.model]
			if !ok {
				t.Fatalf("model %q missing from the catalog", tt.model)
			}
			if entry.Description != tt.want.Description {
				t.Errorf("description = %q, want %q", entry.Description, tt.want.Description)
			}
			if entry.InputPrice != tt.want.InputPrice || entry.OutputPrice != tt.want.OutputPrice {
				t.Errorf("input/output = %v/%v, want %v/%v",
					entry.InputPrice, entry.OutputPrice, tt.want.InputPrice, tt.want.OutputPrice)
			}
			assertPricePtr(t, "cacheCreationPrice", entry.CacheCreationPrice, tt.want.CacheCreationPrice)
			assertPricePtr(t, "cacheReadPrice", entry.CacheReadPrice, tt.want.CacheReadPrice)
			if entry.EffectiveCacheCreationPrice != tt.want.EffectiveCacheCreationPrice {
				t.Errorf("effectiveCacheCreationPrice = %v, want %v",
					entry.EffectiveCacheCreationPrice, tt.want.EffectiveCacheCreationPrice)
			}
			if entry.EffectiveCacheReadPrice != tt.want.EffectiveCacheReadPrice {
				t.Errorf("effectiveCacheReadPrice = %v, want %v",
					entry.EffectiveCacheReadPrice, tt.want.EffectiveCacheReadPrice)
			}
			if entry.CacheCreationDerived != tt.want.CacheCreationDerived {
				t.Errorf("cacheCreationDerived = %v, want %v", entry.CacheCreationDerived, tt.want.CacheCreationDerived)
			}
			if entry.CacheReadDerived != tt.want.CacheReadDerived {
				t.Errorf("cacheReadDerived = %v, want %v", entry.CacheReadDerived, tt.want.CacheReadDerived)
			}
			if entry.ExportedToModelsAPI != tt.want.ExportedToModelsAPI {
				t.Errorf("exportedToModelsAPI = %v, want %v", entry.ExportedToModelsAPI, tt.want.ExportedToModelsAPI)
			}
		})
	}
}

// TestGetModelCatalogReportsNoCurrency pins the deliberate omission: prices are
// credits, so the endpoint must not republish the pricing config's currency and
// imply the catalog is denominated in it.
func TestGetModelCatalogReportsNoCurrency(t *testing.T) {
	gin.SetMode(gin.TestMode)

	setCatalogTestPricing(t, pricing.PricingConfig{
		Currency: "EUR",
		Models:   map[string]pricing.ModelPricing{"alpha-1": {InputPrice: 1, OutputPrice: 2}},
	})

	router := gin.New()
	router.GET("/api/models/catalog", GetModelCatalog())

	req := httptest.NewRequest(http.MethodGet, "/api/models/catalog", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	if body := rec.Body.String(); strings.Contains(body, "currency") || strings.Contains(body, "EUR") {
		t.Errorf("response names a currency: %s", body)
	}
}

func TestGetModelCatalogShowsBaseCacheRatesAndContextTiers(t *testing.T) {
	setCatalogTestPricing(t, pricing.PricingConfig{Currency: "USD", Models: map[string]pricing.ModelPricing{
		"tiered-model": {InputPrice: 2, OutputPrice: 10, CacheReadPrice: floatPtr(0.2), LongContextTiers: []pricing.ContextPriceTier{{AboveInputTokens: 200000, InputPrice: floatPtr(4), CacheReadPrice: floatPtr(0.4)}}},
	}})
	router := gin.New()
	router.GET("/catalog", GetModelCatalog())
	router.PUT("/base-rate", SetBaseRateOnly())
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/catalog", nil))
	var got ModelCatalogResponse
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if len(got.Models) != 1 || got.Models[0].EffectiveCacheReadPrice != 0.2 || len(got.Models[0].LongContextTiers) != 1 {
		t.Fatalf("base/tier catalogue = %+v", got)
	}
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`{"model":"tiered-model"}`, 400},
		{`{"baseRateOnly":false}`, 400},
		{`{"model":"missing-model","baseRateOnly":false}`, 404},
	} {
		req := httptest.NewRequest(http.MethodPut, "/base-rate", strings.NewReader(tc.body))
		req.Header.Set("Content-Type", "application/json")
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, req)
		if rec.Code != tc.status {
			t.Errorf("status %d want %d for %s", rec.Code, tc.status, tc.body)
		}
	}
}

// TestModelPricingMutationsDoNotTouchTheSharedMap pins the invariant that makes
// every lockless reader of the pricing config safe — GetModelCatalog and the
// /v1/models handler included. GetConfig hands back the manager's live map, so a
// handler that mutated it in place would race with those readers, and a
// concurrent map read/write is a fatal runtime throw that takes the process down.
//
// The HTTP status is deliberately not asserted: UpdateConfig writes to the
// singleton manager's config file, which belongs to whichever test initialised it
// first, so a save can legitimately fail here with the whole package running. The
// in-place mutation this guards against happened before that write either way,
// which is exactly what the snapshot assertions detect.
func TestModelPricingMutationsDoNotTouchTheSharedMap(t *testing.T) {
	gin.SetMode(gin.TestMode)

	const existing = "alpha-1"
	setCatalogTestPricing(t, pricing.PricingConfig{
		Currency: "USD",
		Models:   map[string]pricing.ModelPricing{existing: {InputPrice: 3, OutputPrice: 15}},
	})

	// The live map, as a reader such as GetModelCatalog would be holding it.
	snapshot := pricing.GetManager().GetConfig()

	router := gin.New()
	router.PUT("/api/pricing/models", AddModelPricing())
	router.DELETE("/api/pricing/models", DeleteModelPricing())
	router.PUT("/api/pricing/models/:model", AddModelPricingLegacy())
	router.DELETE("/api/pricing/models/:model", DeleteModelPricingLegacy())

	call := func(method, path, body string) {
		t.Helper()
		req := httptest.NewRequest(method, path, strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), req)
	}

	tests := []struct {
		name   string
		mutate func()
		added  string
	}{
		{
			name: "add",
			mutate: func() {
				call(http.MethodPut, "/api/pricing/models", `{"model":"added-1","inputPrice":1,"outputPrice":2}`)
			},
			added: "added-1",
		},
		{
			name:   "delete",
			mutate: func() { call(http.MethodDelete, "/api/pricing/models", `{"model":"`+existing+`"}`) },
		},
		{
			name:   "add via the legacy path route",
			mutate: func() { call(http.MethodPut, "/api/pricing/models/added-2", `{"inputPrice":1,"outputPrice":2}`) },
			added:  "added-2",
		},
		{
			name:   "delete via the legacy path route",
			mutate: func() { call(http.MethodDelete, "/api/pricing/models/"+existing, "") },
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.mutate()

			if tt.added != "" {
				if _, leaked := snapshot.Models[tt.added]; leaked {
					t.Errorf("%q was written into the shared map a reader still holds", tt.added)
				}
			}
			if _, stillThere := snapshot.Models[existing]; !stillThere {
				t.Errorf("%q was removed from the shared map a reader still holds", existing)
			}
		})
	}
}

func assertPricePtr(t *testing.T, field string, got, want *float64) {
	t.Helper()
	switch {
	case got == nil && want == nil:
	case got == nil || want == nil:
		t.Errorf("%s = %v, want %v", field, formatPricePtr(got), formatPricePtr(want))
	case *got != *want:
		t.Errorf("%s = %v, want %v", field, *got, *want)
	}
}

func formatPricePtr(price *float64) string {
	if price == nil {
		return "null"
	}
	return string(mustMarshal(*price))
}

func mustMarshal(v any) []byte {
	data, err := json.Marshal(v)
	if err != nil {
		return []byte("?")
	}
	return data
}

// setCatalogTestPricing points the package-global pricing manager at cfg. The
// manager is a sync.Once singleton, so it is initialised from a temp file the
// first time and updated in place afterwards.
func setCatalogTestPricing(t *testing.T, cfg pricing.PricingConfig) {
	t.Helper()

	if pm := pricing.GetManager(); pm != nil {
		pm.UpdateConfigFromDB(cfg)
		return
	}

	data, err := json.Marshal(cfg)
	if err != nil {
		t.Fatalf("failed to marshal pricing config: %v", err)
	}
	path := filepath.Join(t.TempDir(), "pricing.json")
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatalf("failed to write pricing config: %v", err)
	}
	if _, err := pricing.InitManager(path); err != nil {
		t.Fatalf("failed to init pricing manager: %v", err)
	}
}
