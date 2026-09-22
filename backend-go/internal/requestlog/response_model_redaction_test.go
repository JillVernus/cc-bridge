package requestlog

import (
	"path/filepath"
	"testing"
	"time"
)

// The response model is the model the upstream answered with — which, once a channel's model
// mapping or a composite target override has been applied, is the model cc-bridge routed to
// rather than the one the client asked for. It names an upstream's model lineup to someone who
// is not allowed to see the upstream at all, so a scoped portal user sees only their own
// requested model. Admins keep both, since the pair is how a mapping is diagnosed.
func TestResponseModelIsRedactedForScopedUser(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "request_logs_response_model_scope.db")
	manager, err := NewManager(dbPath)
	if err != nil {
		t.Fatalf("failed to create manager: %v", err)
	}
	t.Cleanup(func() { _ = manager.Close() })

	userKey := int64(411)
	const requestedModel = "claude-sonnet-4-5"
	const routedModel = "claude-opus-4-6-20260901"

	mustAddLog(t, manager, &RequestLog{
		Status:              StatusCompleted,
		InitialTime:         time.Date(2026, 9, 17, 10, 0, 0, 0, time.UTC),
		Type:                "claude",
		ProviderName:        "Upstream A",
		ChannelName:         "Claude Pool",
		ChannelID:           7,
		Model:               requestedModel,
		ResponseModel:       routedModel,
		PricedByTargetModel: true,
		HTTPStatus:          200,
		Endpoint:            "/v1/messages",
		APIKeyID:            &userKey,
	})

	scoped := &RequestLogFilter{APIKeyIDs: []int64{userKey}, RedactChannel: true, Limit: 10}

	list, err := manager.GetRecent(scoped)
	if err != nil {
		t.Fatalf("GetRecent failed: %v", err)
	}
	if len(list.Requests) != 1 {
		t.Fatalf("scoped log count = %d, want 1", len(list.Requests))
	}
	if got := list.Requests[0].ResponseModel; got != "" {
		t.Errorf("GetRecent responseModel = %q, want it redacted", got)
	}
	if got := list.Requests[0].Model; got != requestedModel {
		t.Errorf("GetRecent model = %q, want the requested model %q preserved", got, requestedModel)
	}
	// The flag names no model, but it still says the request was priced by one it was not
	// addressed to — the same disclosure in coarser form.
	if list.Requests[0].PricedByTargetModel {
		t.Error("GetRecent pricedByTargetModel = true, want it redacted")
	}

	detail, err := manager.GetByIDScoped(list.Requests[0].ID, scoped)
	if err != nil {
		t.Fatalf("GetByIDScoped failed: %v", err)
	}
	if detail.ResponseModel != "" {
		t.Errorf("GetByIDScoped responseModel = %q, want it redacted", detail.ResponseModel)
	}
	if detail.Model != requestedModel {
		t.Errorf("GetByIDScoped model = %q, want %q", detail.Model, requestedModel)
	}
	if detail.PricedByTargetModel {
		t.Error("GetByIDScoped pricedByTargetModel = true, want it redacted")
	}

	t.Run("opt in exposes only response model", func(t *testing.T) {
		scoped.ShowResponseModel = true
		defer func() { scoped.ShowResponseModel = false }()
		visible, err := manager.GetRecent(scoped)
		if err != nil {
			t.Fatal(err)
		}
		detail, err := manager.GetByIDScoped(list.Requests[0].ID, scoped)
		if err != nil {
			t.Fatal(err)
		}
		for _, record := range []*RequestLog{&visible.Requests[0], detail} {
			if record.ResponseModel != routedModel || record.Model != requestedModel {
				t.Fatalf("models not preserved: %+v", record)
			}
			if record.ChannelID != 0 || record.ChannelName != "" || record.ProviderName == "Upstream A" || record.PricedByTargetModel {
				t.Fatalf("unrelated private fields exposed: %+v", record)
			}
		}
	})

	t.Run("admin keeps both models", func(t *testing.T) {
		adminList, err := manager.GetRecent(&RequestLogFilter{Limit: 10})
		if err != nil {
			t.Fatalf("admin GetRecent failed: %v", err)
		}
		if len(adminList.Requests) != 1 {
			t.Fatalf("admin log count = %d, want 1", len(adminList.Requests))
		}
		if got := adminList.Requests[0].ResponseModel; got != routedModel {
			t.Fatalf("admin responseModel = %q, want %q — redaction must not reach the admin view", got, routedModel)
		}
	})
}

// The live path matters more than the REST one here: a log is created while still pending, before
// the upstream has answered with any model, so the response model almost always arrives on the
// *updated* event. A redactor that covered only the created payload would have leaked it in
// practice while passing a test that only checked creation.
func TestResponseModelIsRedactedOnEveryLiveEventShape(t *testing.T) {
	scoped := &RequestLogFilter{APIKeyIDs: []int64{411}, RedactChannel: true}
	const routedModel = "claude-opus-4-6-20260901"

	created := LogCreatedPayload{
		ID: "log-1", Type: "claude", Endpoint: "/v1/messages",
		Model: "claude-sonnet-4-5", ResponseModel: routedModel, PricedByTargetModel: true,
		ProviderName: "Upstream A", ChannelName: "Claude Pool", ChannelID: 7,
	}
	updated := LogUpdatedPayload{
		ID: "log-1", Type: "claude", Endpoint: "/v1/messages",
		ResponseModel: routedModel, PricedByTargetModel: true,
		ProviderName: "Upstream A", ChannelName: "Claude Pool", ChannelID: 7,
	}

	type reading struct {
		responseModel       string
		pricedByTargetModel bool
		channelName         string
		ok                  bool
	}

	// Both payloads reach the broadcaster as a value and as a pointer depending on the producer,
	// and the redactor has a separate branch for each.
	cases := []struct {
		name  string
		event *LogEvent
		read  func(data any) reading
	}{
		{
			name:  "created value",
			event: &LogEvent{Type: EventLogCreated, Data: created},
			read: func(data any) reading {
				payload, ok := data.(LogCreatedPayload)
				return reading{payload.ResponseModel, payload.PricedByTargetModel, payload.ChannelName, ok}
			},
		},
		{
			name:  "created pointer",
			event: &LogEvent{Type: EventLogCreated, Data: &created},
			read: func(data any) reading {
				payload, ok := data.(*LogCreatedPayload)
				if !ok {
					return reading{}
				}
				return reading{payload.ResponseModel, payload.PricedByTargetModel, payload.ChannelName, true}
			},
		},
		{
			name:  "updated value",
			event: &LogEvent{Type: EventLogUpdated, Data: updated},
			read: func(data any) reading {
				payload, ok := data.(LogUpdatedPayload)
				return reading{payload.ResponseModel, payload.PricedByTargetModel, payload.ChannelName, ok}
			},
		},
		{
			name:  "updated pointer",
			event: &LogEvent{Type: EventLogUpdated, Data: &updated},
			read: func(data any) reading {
				payload, ok := data.(*LogUpdatedPayload)
				if !ok {
					return reading{}
				}
				return reading{payload.ResponseModel, payload.PricedByTargetModel, payload.ChannelName, true}
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			scoped.ShowResponseModel = true
			shown := tc.read(RedactEventForScope(tc.event, scoped).Data)
			if !shown.ok || shown.responseModel != routedModel || shown.channelName != "" || shown.pricedByTargetModel {
				t.Fatalf("invalid opt-in payload: %+v", shown)
			}
			scoped.ShowResponseModel = false
			got := tc.read(RedactEventForScope(tc.event, scoped).Data)
			if !got.ok {
				t.Fatalf("redacted payload changed type")
			}
			if got.responseModel != "" {
				t.Errorf("responseModel = %q, want it redacted", got.responseModel)
			}
			if got.pricedByTargetModel {
				t.Error("pricedByTargetModel = true, want it redacted")
			}
			// Pinned alongside them: the channel redaction this shares a code path with must not
			// have been dropped by folding the branches into one function.
			if got.channelName != "" {
				t.Errorf("channelName = %q, want it redacted", got.channelName)
			}
		})
	}

	t.Run("the caller's payload is not mutated", func(t *testing.T) {
		// The value branches redact a copy, but the pointer branches are handed a live payload
		// that the broadcaster also fans out to admin subscribers.
		if created.ResponseModel != routedModel || updated.ResponseModel != routedModel {
			t.Fatal("redaction mutated the source payload, which other subscribers still read")
		}
		if !created.PricedByTargetModel || !updated.PricedByTargetModel {
			t.Fatal("redaction cleared the source payload's pricing flag")
		}
	})

	t.Run("an admin scope is untouched", func(t *testing.T) {
		event := &LogEvent{Type: EventLogUpdated, Data: updated}
		payload, ok := RedactEventForScope(event, &RequestLogFilter{}).Data.(LogUpdatedPayload)
		if !ok {
			t.Fatalf("admin payload changed type")
		}
		if payload.ResponseModel != routedModel {
			t.Fatalf("admin responseModel = %q, want %q", payload.ResponseModel, routedModel)
		}
		if !payload.PricedByTargetModel {
			t.Fatal("admin pricedByTargetModel = false, want the flag kept")
		}
	})
}
