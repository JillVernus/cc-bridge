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

// TestGetModelsServesBothShapes covers the one thing about this endpoint that is
// easy to break by accident: it answers two different consumers over one URL.
// OpenAI-compatible clients read `data`; Codex CLI's model manager reads `models`
// and its Rust decode fails outright — `missing field 'models'` on every refresh
// — if the key is absent, or is null rather than an empty array.
func TestGetModelsServesBothShapes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	ensureModelsTestPricingManager(t)

	router := gin.New()
	router.GET("/v1/models", GetModels())

	req := httptest.NewRequest(http.MethodGet, "/v1/models", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body: %s)", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()

	t.Run("models is an empty array, never null", func(t *testing.T) {
		// Asserted on the raw body on purpose: serde's Vec<T> rejects null, and
		// unmarshalling into a Go slice would accept both and hide the difference.
		if !strings.Contains(body, `"models":[]`) {
			t.Errorf("body lacks `\"models\":[]`: %s", body)
		}
		if strings.Contains(body, `"models":null`) {
			t.Errorf("models serialised as null, which Codex cannot decode: %s", body)
		}
	})

	t.Run("the OpenAI shape still carries the catalogue", func(t *testing.T) {
		var got struct {
			Object string `json:"object"`
			Data   []struct {
				ID      string `json:"id"`
				Object  string `json:"object"`
				OwnedBy string `json:"owned_by"`
			} `json:"data"`
			Models *[]struct{} `json:"models"`
		}
		if err := json.Unmarshal([]byte(body), &got); err != nil {
			t.Fatalf("unmarshal: %v", err)
		}
		if got.Object != "list" {
			t.Errorf("object = %q, want \"list\"", got.Object)
		}
		if len(got.Data) == 0 {
			t.Fatal("data is empty, so the catalogue regressed")
		}
		if got.Models == nil {
			t.Error("models key missing entirely — Codex refreshes would fail")
		}
		for _, m := range got.Data {
			if m.ID == "" || m.Object != "model" || m.OwnedBy != "cc-bridge" {
				t.Errorf("malformed entry: %+v", m)
			}
		}
	})
}

func ensureModelsTestPricingManager(t *testing.T) {
	t.Helper()

	cfg := pricing.PricingConfig{
		Currency: "USD",
		Models: map[string]pricing.ModelPricing{
			"gpt-6-astra":    {InputPrice: 1, OutputPrice: 2},
			"claude-opus-5":  {InputPrice: 15, OutputPrice: 75},
			"gemini-3.1-pro": {InputPrice: 2, OutputPrice: 4},
		},
	}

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
