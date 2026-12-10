package pricing

import (
	"context"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/JillVernus/cc-bridge/internal/database"
)

const testCatalogue = `{
 "gpt-test":{"litellm_provider":"openai","mode":"chat","input_cost_per_token":0.000002,"output_cost_per_token":0.000010,"cache_read_input_token_cost":0.0000002,"input_cost_per_token_above_200k_tokens":0.000004,"output_cost_per_token_above_200k_tokens":0.000015,"cache_read_input_token_cost_above_200k_tokens":0.0000004,"input_cost_per_token_above_512k_tokens":0.000006,"input_cost_per_token_ultrafast":0.000006,"output_cost_per_token_ultrafast":0.00003,"cache_read_input_token_cost_ultrafast":0,"input_cost_per_token_above_272k_tokens_ultrafast":0.000012,"input_cost_per_token_priority":0.0000036,"output_cost_per_token_priority":0.000018,"cache_read_input_token_cost_priority":0.00000036,"input_cost_per_token_above_200k_tokens_priority":0.0000072},
 "openai/gpt-test":{"litellm_provider":"openai","mode":"chat","input_cost_per_token":0.999,"output_cost_per_token":0.999},
 "gemini/gemini-test":{"litellm_provider":"gemini","mode":"chat","input_cost_per_token":0.000001,"output_cost_per_token":0.000005},
 "router/gpt-test":{"litellm_provider":"vercel_ai_gateway","mode":"chat","input_cost_per_token":0.111,"output_cost_per_token":0.111},
 "embedding":{"litellm_provider":"openai","mode":"embedding","input_cost_per_token":0.111},
 "unknown-price":{"litellm_provider":"openai","mode":"chat"}
}`

type catalogueTransport func(*http.Request) (*http.Response, error)

func (f catalogueTransport) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func catalogueClient(body string, status int) *http.Client {
	return &http.Client{Transport: catalogueTransport(func(req *http.Request) (*http.Response, error) {
		return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
	})}
}

func TestParseCatalogue(t *testing.T) {
	models, skipped, err := parseCatalogue(strings.NewReader(testCatalogue))
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || skipped != 4 {
		t.Fatalf("models=%d skipped=%d", len(models), skipped)
	}
	p := models["gpt-test"]
	if p.InputPrice != 2 || p.OutputPrice != 10 || math.Abs(*p.CacheReadPrice-0.2) > 1e-12 {
		t.Fatalf("USD/1M conversion: %+v", p)
	}
	if u := p.Ultrafast; u == nil || *u.InputPrice != 6 || *u.OutputPrice != 30 || *u.CacheReadPrice != 0 || u.CacheCreationPrice != nil || len(u.LongContextTiers) != 1 || u.LongContextTiers[0].AboveInputTokens != 272000 || *u.LongContextTiers[0].InputPrice != 12 {
		t.Fatalf("ultrafast import: %+v", u)
	}
	if p.Priority == nil || math.Abs(*p.Priority.InputPrice-3.6) > 1e-12 || *p.Priority.OutputPrice != 18 || p.Priority.CacheCreationPrice != nil || len(p.Priority.LongContextTiers) != 1 || math.Abs(*p.Priority.LongContextTiers[0].InputPrice-7.2) > 1e-12 {
		t.Fatalf("priority import: %+v", p.Priority)
	}
	if len(p.LongContextTiers) != 2 || p.LongContextTiers[0].AboveInputTokens != 200000 || p.LongContextTiers[1].AboveInputTokens != 512000 || *p.LongContextTiers[1].InputPrice != 6 {
		t.Fatalf("tiers: %+v", p.LongContextTiers)
	}
	if *models["gemini-test"].CacheCreationPrice != 0 || *models["gemini-test"].CacheReadPrice != 0 {
		t.Fatal("absent cache prices must not acquire Claude's derived cache multipliers")
	}
	for _, body := range []string{`{`, `{}`, `{"bad":{"litellm_provider":"openai","mode":"chat","input_cost_per_token":-1,"output_cost_per_token":1}}`} {
		if _, _, err := parseCatalogue(strings.NewReader(body)); err == nil {
			t.Fatalf("accepted invalid catalogue %s", body)
		}
	}
}

func TestCalculateCostContextTiers(t *testing.T) {
	models, _, err := parseCatalogue(strings.NewReader(testCatalogue))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name                             string
		input, output, cached, created   int
		baseOnly                         bool
		inputRate, outputRate, cacheRate float64
	}{
		{"at threshold uses base", 200000, 100, 0, 0, false, 2, 10, 0.2},
		{"over threshold", 200001, 100, 0, 0, false, 4, 15, 0.4},
		{"cached prompt crosses threshold", 100001, 100, 100000, 0, false, 4, 15, 0.4},
		{"cache writes cross threshold", 100001, 100, 0, 100000, false, 4, 15, 0.4},
		{"output does not cross prompt threshold", 100, 300000, 0, 0, false, 2, 10, 0.2},
		{"highest tier inherits omitted rates", 512001, 100, 0, 0, false, 6, 15, 0.4},
		{"off always uses base", 600000, 100, 100000, 0, true, 2, 10, 0.2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := models["gpt-test"]
			p.BaseRateOnly = tc.baseOnly
			pm := &PricingManager{config: PricingConfig{Models: map[string]ModelPricing{"gpt-test": p}}}
			got := pm.CalculateCostWithBreakdown("gpt-test", tc.input, tc.output, tc.created, tc.cached, &PriceMultipliers{InputMultiplier: 2, OutputMultiplier: 3, CacheReadMultiplier: 4})
			want := CostBreakdown{InputCost: float64(tc.input) * tc.inputRate * 2 / 1e6, OutputCost: float64(tc.output) * tc.outputRate * 3 / 1e6, CacheReadCost: float64(tc.cached) * tc.cacheRate * 4 / 1e6}
			want.TotalCost = want.InputCost + want.OutputCost + want.CacheReadCost
			if math.Abs(got.TotalCost-want.TotalCost) > 1e-10 || math.Abs(got.InputCost-want.InputCost) > 1e-10 || math.Abs(got.OutputCost-want.OutputCost) > 1e-10 || math.Abs(got.CacheReadCost-want.CacheReadCost) > 1e-10 {
				t.Fatalf("cost=%+v want=%+v", got, want)
			}
			if pm.config.Models["gpt-test"].InputPrice != 2 {
				t.Fatal("tier calculation mutated stored base price")
			}
		})
	}
}

func TestPricingLongestPrefix(t *testing.T) {
	pm := &PricingManager{config: PricingConfig{Models: map[string]ModelPricing{"gpt": {InputPrice: 1}, "gpt-test": {InputPrice: 2}}}}
	for _, model := range []string{"gpt-test-high", "GPT-TEST-HIGH"} {
		if got := pm.CalculateCost(model, 1000000, 0, 0, 0); got != 2 {
			t.Fatalf("%s cost=%v want longest-prefix price 2", model, got)
		}
	}
}

func TestRefreshCatalogueReplacesRatesAndKeepsSwitches(t *testing.T) {
	visible := true
	pm := &PricingManager{configFile: filepath.Join(t.TempDir(), "pricing.json"), config: PricingConfig{PriceByRequestModel: true, Currency: "USD", Models: map[string]ModelPricing{
		"gpt-test":        {InputPrice: 99, OutputPrice: 199, BaseRateOnly: true, ExportToModels: &visible, Description: "custom label"},
		"openai/gpt-test": {InputPrice: 88},
		"private-model":   {InputPrice: 7},
	}}}
	result, err := pm.RefreshCatalogue(context.Background(), catalogueClient(testCatalogue, 200))
	if err != nil {
		t.Fatal(err)
	}
	if !result.Config.PriceByRequestModel {
		t.Fatal("refresh changed billing model policy")
	}
	if result.Added != 1 || result.Updated != 2 || result.Skipped != 4 {
		t.Fatalf("counts: %+v", result)
	}
	p := pm.config.Models["gpt-test"]
	if p.InputPrice != 2 || !p.BaseRateOnly || p.ExportToModels == nil || !*p.ExportToModels || p.Description != "custom label" {
		t.Fatalf("existing model: %+v", p)
	}
	if pm.config.Models["openai/gpt-test"].InputPrice != 2 || pm.config.Models["private-model"].InputPrice != 7 {
		t.Fatal("prefixed or unmatched model mishandled")
	}
	if v := pm.config.Models["gemini-test"].ExportToModels; v == nil || *v {
		t.Fatal("new prices must not advertise unsupported models")
	}
	if pm.config.Source != CatalogueURL || pm.config.RefreshedAt == "" {
		t.Fatal("missing refresh provenance")
	}
	if err := pm.SetBaseRateOnly("gpt-test", false); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(pm.configFile)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "longContextTiers") {
		t.Fatal("tiers were not persisted")
	}
	before := pm.GetConfig()
	for _, client := range []*http.Client{catalogueClient("upstream failure", 503), catalogueClient("{", 200), catalogueClient("{}", 200)} {
		if _, err := pm.RefreshCatalogue(context.Background(), client); err == nil {
			t.Fatal("expected refresh failure")
		}
		if !reflect.DeepEqual(before, pm.GetConfig()) {
			t.Fatal("failed refresh changed prices")
		}
	}
}

func TestDBPricingMetadataRoundTripAndRollback(t *testing.T) {
	db, err := database.New(database.Config{Type: database.DialectSQLite, URL: filepath.Join(t.TempDir(), "pricing.db")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := db.Close(); err != nil {
			t.Error(err)
		}
	})
	if err := database.RunMigrations(db); err != nil {
		t.Fatal(err)
	}
	store := NewDBPricingStorage(db, time.Second)
	models, _, err := parseCatalogue(strings.NewReader(testCatalogue))
	if err != nil {
		t.Fatal(err)
	}
	config := PricingConfig{Currency: "USD", Models: models, Source: CatalogueURL, RefreshedAt: "2026-11-14T00:00:00Z"}
	pm := &PricingManager{dbStorage: store}
	if err := pm.UpdateConfig(config); err != nil {
		t.Fatal(err)
	}
	if err := pm.SetBaseRateOnly("gpt-test", true); err != nil {
		t.Fatal(err)
	}
	if err := pm.SetPriceByRequestModel(true); err != nil {
		t.Fatal(err)
	}
	loaded, err := store.LoadConfigFromDB()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded.Models["gpt-test"].Ultrafast, models["gpt-test"].Ultrafast) {
		t.Fatal("ultrafast metadata lost")
	}
	if !reflect.DeepEqual(loaded.Models["gpt-test"].Priority, models["gpt-test"].Priority) {
		t.Fatal("priority metadata lost")
	}
	if !loaded.PriceByRequestModel || !loaded.Models["gpt-test"].BaseRateOnly || len(loaded.Models["gpt-test"].LongContextTiers) != 2 || loaded.RefreshedAt != config.RefreshedAt || loaded.Source != config.Source {
		t.Fatalf("metadata round-trip: %+v", loaded)
	}
	other := &PricingManager{}
	store.SetPricingManager(other)
	store.checkForChanges()
	if !other.config.PriceByRequestModel || !other.config.Models["gpt-test"].BaseRateOnly {
		t.Fatal("poll did not load saved switch")
	}
	if err := pm.SetBaseRateOnly("gpt-test", false); err != nil {
		t.Fatal(err)
	}
	store.checkForChanges()
	if other.config.Models["gpt-test"].BaseRateOnly {
		t.Fatal("rapid switch change was missed by polling")
	}
	if err := pm.SetBaseRateOnly("gpt-test", true); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`CREATE TRIGGER fail_pricing_metadata BEFORE UPDATE ON settings WHEN NEW.key='pricing_metadata' BEGIN SELECT RAISE(ABORT,'injected pricing metadata failure'); END`); err != nil {
		t.Fatal(err)
	}
	if err := pm.SetBaseRateOnly("gpt-test", false); err == nil || !strings.Contains(err.Error(), "injected pricing metadata failure") {
		t.Fatalf("expected injected save failure, got %v", err)
	}
	if err := pm.SetPriceByRequestModel(false); err == nil {
		t.Fatal("expected policy save failure")
	}
	if !pm.config.PriceByRequestModel {
		t.Fatal("failed save changed billing policy")
	}
	if !pm.config.Models["gpt-test"].BaseRateOnly {
		t.Fatal("failed save changed live switch")
	}
	after, err := store.LoadConfigFromDB()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(loaded, after) {
		t.Fatal("failed save did not roll back prices and metadata together")
	}
}
