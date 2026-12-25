package middleware

import (
	"testing"

	"github.com/JillVernus/cc-bridge/internal/ratelimit"
)

func TestAuthFailureLimiterKeepsOtherCredentialsFailures(t *testing.T) {
	const ip = "192.0.2.10"
	victim := PortalLoginCredential("Admin")
	for name, own := range map[string]string{
		"own portal account": PortalLoginCredential("attacker"),
		"own API key":        apiKeyCredential,
	} {
		t.Run(name, func(t *testing.T) {
			limiter := NewAuthFailureRateLimiterWithConfig(ratelimit.AuthFailureConfig{
				Enabled:    true,
				Thresholds: []ratelimit.AuthFailureThreshold{{Failures: 3, BlockMinutes: 1}},
			})
			defer limiter.Stop()

			for i := 0; i < 3; i++ {
				if limiter.IsBlocked(ip) {
					t.Fatalf("blocked after %d failures", i)
				}
				limiter.RecordFailure(ip, victim)
				limiter.ClearFailures(ip, own) // succeeding elsewhere must not reset the guesses
			}
			if !limiter.IsBlocked(ip) {
				t.Fatal("guesses against another account were forgotten")
			}
		})
	}

	t.Run("own success clears own failures", func(t *testing.T) {
		limiter := NewAuthFailureRateLimiterWithConfig(ratelimit.AuthFailureConfig{
			Enabled:    true,
			Thresholds: []ratelimit.AuthFailureThreshold{{Failures: 3, BlockMinutes: 1}},
		})
		defer limiter.Stop()
		for i := 0; i < 5; i++ {
			limiter.RecordFailure(ip, victim)
			limiter.RecordFailure(ip, victim)
			limiter.ClearFailures(ip, PortalLoginCredential(" ADMIN "))
		}
		if limiter.IsBlocked(ip) {
			t.Fatal("a user who signs in successfully was blocked by earlier typos")
		}
	})

	t.Run("different credentials add up", func(t *testing.T) {
		limiter := NewAuthFailureRateLimiterWithConfig(ratelimit.AuthFailureConfig{
			Enabled:    true,
			Thresholds: []ratelimit.AuthFailureThreshold{{Failures: 3, BlockMinutes: 1}},
		})
		defer limiter.Stop()
		for _, name := range []string{"a", "b", "c"} {
			limiter.RecordFailure(ip, PortalLoginCredential(name))
		}
		if !limiter.IsBlocked(ip) {
			t.Fatal("spraying usernames avoided the per-IP threshold")
		}
	})
}
