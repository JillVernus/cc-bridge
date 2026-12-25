package handlers

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/JillVernus/cc-bridge/internal/apikey"
	"github.com/JillVernus/cc-bridge/internal/credit"
	"github.com/JillVernus/cc-bridge/internal/middleware"
	"github.com/JillVernus/cc-bridge/internal/ratelimit"
	"github.com/JillVernus/cc-bridge/internal/webauth"
)

// stubCreditChecker stands in for credit.Service. spendErr is settable per call count so a test
// can allow the connection to be established and then deny what follows — which is the whole
// point of re-checking: a WebSocket outlives the decision made at its upgrade.
type stubCreditChecker struct {
	user      *webauth.User
	resolveEr error
	spendErrs []error
	spendCall int
}

func (s *stubCreditChecker) ResolveUser(_ context.Context, _ string) (*webauth.User, error) {
	if s.resolveEr != nil {
		return nil, s.resolveEr
	}
	return s.user, nil
}

func (s *stubCreditChecker) CheckUserCanSpend(_ context.Context, _, _ string) error {
	err := error(nil)
	if s.spendCall < len(s.spendErrs) {
		err = s.spendErrs[s.spendCall]
	} else if len(s.spendErrs) > 0 {
		err = s.spendErrs[len(s.spendErrs)-1]
	}
	s.spendCall++
	return err
}

func newAuthzTestContext(validatedKey *apikey.ValidatedKey, customRPM int) *gin.Context {
	gin.SetMode(gin.TestMode)
	c, _ := gin.CreateTestContext(httptest.NewRecorder())
	c.Request = httptest.NewRequest("GET", "/v1/responses", nil)
	if validatedKey != nil {
		c.Set(middleware.ContextKeyValidatedKey, validatedKey)
		c.Set(middleware.ContextKeyAPIKeyName, "test-key")
	}
	if customRPM > 0 {
		c.Set(middleware.ContextKeyRateLimitRPM, customRPM)
	}
	return c
}

func decodeErrorFrame(t *testing.T, frame []byte) (status float64, code string) {
	t.Helper()

	var decoded struct {
		Type   string  `json:"type"`
		Status float64 `json:"status"`
		Error  struct {
			Code string `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(frame, &decoded); err != nil {
		t.Fatalf("error frame is not JSON: %v (%s)", err, frame)
	}
	if decoded.Type != "error" {
		t.Fatalf("frame type = %q, want error (%s)", decoded.Type, frame)
	}
	return decoded.Status, decoded.Error.Code
}

// A key restricted to one model could reach any model its upstream serves over WebSocket:
// CheckModelPermission had no WebSocket call site at all, only HTTP ones.
func TestResponsesWebSocketAuthorizerEnforcesModelPermission(t *testing.T) {
	validatedKey := &apikey.ValidatedKey{AllowedModels: []string{"gpt-5-codex"}}
	authorizer := newResponsesWebSocketRequestAuthorizer(newAuthzTestContext(validatedKey, 0), nil, nil, nil)
	if authorizer == nil {
		t.Fatal("expected an authorizer for a key carrying restrictions")
	}

	t.Run("denies a model outside the key's allowance", func(t *testing.T) {
		frame, ok := authorizer.authorize([]byte(`{"type":"response.create","model":"gpt-5-pro"}`))
		if ok {
			t.Fatal("forbidden model was allowed through")
		}
		status, code := decodeErrorFrame(t, frame)
		if status != 403 || code != "MODEL_NOT_ALLOWED" {
			t.Fatalf("status/code = %v/%q, want 403/MODEL_NOT_ALLOWED", status, code)
		}
	})

	t.Run("allows the permitted model", func(t *testing.T) {
		if _, ok := authorizer.authorize([]byte(`{"type":"response.create","model":"gpt-5-codex"}`)); !ok {
			t.Fatal("permitted model was rejected")
		}
	})

	t.Run("the owner's allowance applies too", func(t *testing.T) {
		owned := &apikey.ValidatedKey{OwnerAllowedModels: []string{"gpt-5-codex"}}
		ownerAuthorizer := newResponsesWebSocketRequestAuthorizer(newAuthzTestContext(owned, 0), nil, nil, nil)
		if _, ok := ownerAuthorizer.authorize([]byte(`{"type":"response.create","model":"gpt-5-pro"}`)); ok {
			t.Fatal("a model outside the owner's allowance was allowed through")
		}
	})

	t.Run("only response.create is a request", func(t *testing.T) {
		// Cancellations and protocol chatter are relayed untouched; rejecting them would break
		// the transport rather than secure it.
		for _, payload := range []string{
			`{"type":"response.cancel","model":"gpt-5-pro"}`,
			`{"type":"session.update"}`,
			`not json at all`,
		} {
			if _, ok := authorizer.authorize([]byte(payload)); !ok {
				t.Fatalf("non-request frame was rejected: %s", payload)
			}
		}
	})

	t.Run("a frame with no model leaves the choice upstream", func(t *testing.T) {
		// The HTTP path treats an empty model the same way: there is nothing to match against.
		if _, ok := authorizer.authorize([]byte(`{"type":"response.create"}`)); !ok {
			t.Fatal("a model-less frame was rejected")
		}
	})
}

// Credit was checked at the upgrade only, so one connection could keep spending after the
// balance ran out. Every request frame now re-checks.
func TestResponsesWebSocketAuthorizerRechecksCreditPerRequest(t *testing.T) {
	checker := &stubCreditChecker{
		user:      &webauth.User{ID: "user-1", Role: webauth.RoleUser},
		spendErrs: []error{nil, credit.ErrInsufficientCredit},
	}
	validatedKey := &apikey.ValidatedKey{OwnerUserID: "user-1"}
	authorizer := newResponsesWebSocketRequestAuthorizer(newAuthzTestContext(validatedKey, 0), checker, nil, nil)

	request := []byte(`{"type":"response.create","model":"gpt-5-codex"}`)

	if _, ok := authorizer.authorize(request); !ok {
		t.Fatal("the first request was rejected while credit was still available")
	}

	frame, ok := authorizer.authorize(request)
	if ok {
		t.Fatal("a request was forwarded after credit ran out")
	}
	status, code := decodeErrorFrame(t, frame)
	if status != 402 || code != "INSUFFICIENT_CREDIT" {
		t.Fatalf("status/code = %v/%q, want 402/INSUFFICIENT_CREDIT", status, code)
	}

	t.Run("an owner that can no longer be resolved is refused", func(t *testing.T) {
		gone := &stubCreditChecker{resolveEr: errors.New("user deleted")}
		goneAuthorizer := newResponsesWebSocketRequestAuthorizer(newAuthzTestContext(validatedKey, 0), gone, nil, nil)
		frame, ok := goneAuthorizer.authorize(request)
		if ok {
			t.Fatal("a request was billed to an unresolvable owner")
		}
		if status, _ := decodeErrorFrame(t, frame); status != 401 {
			t.Fatalf("status = %v, want 401", status)
		}
	})
}

func TestResponsesWebSocketAuthorizerRechecksRateLimit(t *testing.T) {
	// One request per minute, so the second frame on the same connection is over the limit.
	limiter := middleware.NewRateLimiterWithConfig(ratelimit.EndpointRateLimit{Enabled: true, RequestsPerMinute: 1})
	validatedKey := &apikey.ValidatedKey{}
	authorizer := newResponsesWebSocketRequestAuthorizer(newAuthzTestContext(validatedKey, 0), nil, limiter, nil)

	request := []byte(`{"type":"response.create","model":"gpt-5-codex"}`)
	if _, ok := authorizer.authorize(request); !ok {
		t.Fatal("the first request was rate limited")
	}

	frame, ok := authorizer.authorize(request)
	if ok {
		t.Fatal("the rate limit was not applied to the second request on the connection")
	}
	status, code := decodeErrorFrame(t, frame)
	if status != 429 || code != "rate_limited" {
		t.Fatalf("status/code = %v/%q, want 429/rate_limited", status, code)
	}
}

// The relay's fast path: a deployment authenticating with PROXY_ACCESS_KEY has no validated key,
// so nothing is enforceable per request and the authorizer must not exist at all rather than run
// checks that cannot fail on every frame.
func TestResponsesWebSocketAuthorizerIsAbsentWhenNothingIsEnforceable(t *testing.T) {
	if got := newResponsesWebSocketRequestAuthorizer(newAuthzTestContext(nil, 0), nil, nil, nil); got != nil {
		t.Fatalf("expected no authorizer for master-key traffic, got %+v", got)
	}
	if got := newResponsesWebSocketRequestAuthorizer(nil, nil, nil, nil); got != nil {
		t.Fatal("expected no authorizer without a request context")
	}

	// A nil authorizer still answers, so neither relay path needs its own nil check.
	var absent *responsesWebSocketRequestAuthorizer
	if _, ok := absent.authorize([]byte(`{"type":"response.create","model":"anything"}`)); !ok {
		t.Fatal("a nil authorizer must allow every frame")
	}
}

// A typed-nil *credit.Service in the interface is not the same as a nil interface; the middleware
// already had to handle that, and the authorizer must agree or it will dereference it per frame.
func TestResponsesWebSocketAuthorizerIgnoresTypedNilCreditChecker(t *testing.T) {
	var service *credit.Service
	var checker middleware.CreditChecker = service

	validatedKey := &apikey.ValidatedKey{OwnerUserID: "user-1"}
	authorizer := newResponsesWebSocketRequestAuthorizer(newAuthzTestContext(validatedKey, 0), checker, nil, nil)
	if authorizer == nil {
		t.Fatal("expected an authorizer for a key with an owner")
	}
	if authorizer.creditChecker != nil {
		t.Fatal("a typed-nil credit checker must not be treated as enforcement")
	}
	if _, ok := authorizer.authorize([]byte(`{"type":"response.create","model":"gpt-5-codex"}`)); !ok {
		t.Fatal("the request was rejected with no enforcement configured")
	}
}
