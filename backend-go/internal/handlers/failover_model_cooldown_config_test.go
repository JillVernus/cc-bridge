package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/JillVernus/cc-bridge/internal/config"
	"github.com/gin-gonic/gin"
)

// Both ends of this endpoint are field whitelists rather than the whole struct, so a new
// setting is silently dropped unless every path names it. Saving it but not returning it is
// the worse half: the editor would reopen showing nothing and save that back, resetting the
// value the admin had just chosen.
func TestFailoverConfig_ModelMismatchCooldownRoundTrips(t *testing.T) {
	gin.SetMode(gin.TestMode)

	cfgManager := newTestConfigManagerWithConfig(t, config.Config{
		Failover: config.FailoverConfig{Enabled: true, Rules: config.GetDefaultFailoverRules()},
	})

	decode := func(t *testing.T, body *bytes.Buffer) map[string]any {
		t.Helper()
		var payload map[string]any
		if err := json.Unmarshal(body.Bytes(), &payload); err != nil {
			t.Fatalf("decode response: %v", err)
		}
		return payload
	}

	update := func(t *testing.T, raw string) *httptest.ResponseRecorder {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodPut, "/api/failover", bytes.NewBufferString(raw))
		c.Request.Header.Set("Content-Type", "application/json")
		UpdateFailoverConfig(cfgManager)(c)
		return rec
	}

	get := func(t *testing.T) map[string]any {
		t.Helper()
		rec := httptest.NewRecorder()
		c, _ := gin.CreateTestContext(rec)
		c.Request = httptest.NewRequest(http.MethodGet, "/api/failover", nil)
		GetFailoverConfig(cfgManager)(c)
		return decode(t, rec.Body)
	}

	t.Run("a saved cooldown is stored and read back", func(t *testing.T) {
		if rec := update(t, `{"enabled":true,"modelMismatchCooldownSeconds":300}`); rec.Code != http.StatusOK {
			t.Fatalf("update status = %d, want 200 (%s)", rec.Code, rec.Body.String())
		}
		if got := cfgManager.GetFailoverConfig().ModelMismatchCooldownSeconds; got != 300 {
			t.Fatalf("stored cooldown = %d, want 300", got)
		}
		if got := get(t)["modelMismatchCooldownSeconds"]; got != float64(300) {
			t.Fatalf("returned cooldown = %v, want 300", got)
		}
	})

	t.Run("omitting the field leaves it alone", func(t *testing.T) {
		if rec := update(t, `{"enabled":false}`); rec.Code != http.StatusOK {
			t.Fatalf("update status = %d, want 200 (%s)", rec.Code, rec.Body.String())
		}
		if got := cfgManager.GetFailoverConfig().ModelMismatchCooldownSeconds; got != 300 {
			t.Fatalf("cooldown = %d, want an omitted field to leave 300 in place", got)
		}
	})

	t.Run("zero is a real value that turns the cooldown off", func(t *testing.T) {
		if rec := update(t, `{"modelMismatchCooldownSeconds":0}`); rec.Code != http.StatusOK {
			t.Fatalf("update status = %d, want 200 (%s)", rec.Code, rec.Body.String())
		}
		if got := cfgManager.GetFailoverConfig().ModelMismatchCooldownSeconds; got != 0 {
			t.Fatalf("cooldown = %d, want 0", got)
		}
	})

	t.Run("a negative cooldown is rejected", func(t *testing.T) {
		rec := update(t, `{"modelMismatchCooldownSeconds":-5}`)
		if rec.Code != http.StatusBadRequest {
			t.Fatalf("update status = %d, want 400", rec.Code)
		}
	})
}

func TestClearModelCooldownRequiresChannelForModel(t *testing.T) {
	gin.SetMode(gin.TestMode)

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	// A model without a channel would clear that model across every channel — more than the
	// caller can see they are asking for.
	c.Request = httptest.NewRequest(http.MethodDelete, "/api/channels/scheduler/model-cooldowns?model=gpt-5.1", nil)

	ClearModelCooldown(nil)(c)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (%s)", rec.Code, rec.Body.String())
	}
}
